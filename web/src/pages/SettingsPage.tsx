import React, { useEffect, useState } from 'react';
import { api, RouteItem, RouterSettings, RuntimeConfig } from '../api/client';
import { Icon } from '../components/Icons';
import { formatDuration } from '../components/Modal';

type DurationUnit = 'sec' | 'min' | 'hr' | 'day';

const UNIT_MULT: Record<DurationUnit, number> = {
  sec: 1,
  min: 60,
  hr: 3600,
  day: 86400,
};

function bestUnitForSeconds(totalSec: number): { value: number; unit: DurationUnit } {
  if (totalSec === 0) return { value: 0, unit: 'hr' };
  if (totalSec >= 86400 && totalSec % 86400 === 0) {
    return { value: totalSec / 86400, unit: 'day' };
  }
  if (totalSec >= 3600 && totalSec % 3600 === 0) {
    return { value: totalSec / 3600, unit: 'hr' };
  }
  if (totalSec >= 60 && totalSec % 60 === 0) {
    return { value: totalSec / 60, unit: 'min' };
  }
  return { value: totalSec, unit: 'sec' };
}

function DurationField({
  label,
  help,
  seconds,
  minSeconds = 5,
  allowZero = false,
  includeDays = false,
  onChangeSeconds,
}: {
  label: string;
  help: string;
  seconds: number;
  minSeconds?: number;
  allowZero?: boolean;
  includeDays?: boolean;
  onChangeSeconds: (sec: number) => void;
}) {
  const [unit, setUnit] = useState<DurationUnit>(() => bestUnitForSeconds(seconds).unit);
  const [displayVal, setDisplayVal] = useState<string>(() => String(bestUnitForSeconds(seconds).value));

  useEffect(() => {
    const currentComputed = Math.round(Number(displayVal || 0) * UNIT_MULT[unit]);
    if (currentComputed !== seconds) {
      const next = bestUnitForSeconds(seconds);
      setUnit(next.unit);
      setDisplayVal(String(next.value));
    }
  }, [seconds]);

  function handleNumChange(raw: string) {
    setDisplayVal(raw);
    const num = Number(raw);
    if (!Number.isFinite(num)) return;
    if (allowZero && num === 0) {
      onChangeSeconds(0);
      return;
    }
    if (num <= 0) return;
    const total = Math.max(minSeconds, Math.round(num * UNIT_MULT[unit]));
    onChangeSeconds(total);
  }

  function handleUnitChange(nextUnit: DurationUnit) {
    setUnit(nextUnit);
    const num = Number(displayVal);
    if (allowZero && num === 0) {
      onChangeSeconds(0);
      return;
    }
    if (Number.isFinite(num) && num > 0) {
      const total = Math.max(minSeconds, Math.round(num * UNIT_MULT[nextUnit]));
      onChangeSeconds(total);
    }
  }

  return (
    <div className="gr-field">
      <label>{label}</label>
      <div className="gr-row" style={{ gap: 8, flexWrap: 'nowrap' }}>
        <input
          className="gr-input"
          type="number"
          min={allowZero ? 0 : unit === 'sec' ? minSeconds : 0.1}
          step={unit === 'sec' ? 1 : 'any'}
          style={{ flex: 1 }}
          value={displayVal}
          onChange={(e) => handleNumChange(e.target.value)}
        />
        <select
          className="gr-select"
          style={{ width: 128, flex: 'none' }}
          value={unit}
          onChange={(e) => handleUnitChange(e.target.value as DurationUnit)}
          aria-label={`${label} unit`}
        >
          <option value="sec">Seconds</option>
          <option value="min">Minutes</option>
          <option value="hr">Hours</option>
          {includeDays && <option value="day">Days</option>}
        </select>
      </div>
      <span className="gr-field__help">
        {seconds === 0 && allowZero
          ? `${help} (Disabled — logs kept indefinitely)`
          : `${help} (${formatDuration(seconds)} = ${seconds.toLocaleString()}s)`}
      </span>
    </div>
  );
}

export function SettingsPage({
  settings,
  runtimeConfig,
  routes,
  theme,
  onThemeChange,
  onRefresh,
  onToast,
}: {
  settings: RouterSettings;
  runtimeConfig?: RuntimeConfig;
  routes: RouteItem[];
  theme: 'light' | 'dark';
  onThemeChange: (t: 'light' | 'dark') => void;
  onRefresh: () => Promise<void>;
  onToast: (msg: string) => void;
}) {
  const [form, setForm] = useState<RouterSettings>(settings);
  const [saving, setSaving] = useState(false);
  const [testingWebhook, setTestingWebhook] = useState(false);

  useEffect(() => {
    setForm(settings);
  }, [settings]);

  async function save(e: React.FormEvent) {
    e.preventDefault();
    setSaving(true);
    try {
      await api.updateSettings(form);
      await onRefresh();
      onToast('Router & rate-limit settings saved');
    } catch (err: any) {
      onToast(err.message || 'Failed to save settings');
    } finally {
      setSaving(false);
    }
  }

  return (
    <div className="gr-grid gr-settings">
      <form className="gr-card gr-stack" style={{ gap: 18 }} onSubmit={save}>
        <div className="gr-card__head" style={{ marginBottom: 4 }}>
          <div>
            <h2 className="gr-h3">Routing, Health Cron & Rate-Limit Settings</h2>
            <p className="gr-caption">Configure circuit-breaker recovery polling, outage alert period, and auth rate limits.</p>
          </div>
        </div>

        <div className="gr-grid gr-form2">
          <div className="gr-field">
            <label>Routing Mode</label>
            <select
              className="gr-select"
              value={form.routing_mode}
              onChange={(e) =>
                setForm({
                  ...form,
                  routing_mode: e.target.value as 'priority' | 'pinned' | 'cheapest',
                  pinned_route_id: e.target.value === 'pinned' ? form.pinned_route_id : null,
                })
              }
            >
              <option value="priority">Strict Priority Fallback (auto-restore higher priority)</option>
              <option value="pinned">Manual Model Pin (dashboard override + fallback)</option>
              <option value="cheapest">Cheapest Model First (lowest token cost + fallback)</option>
            </select>
          </div>

          <div className="gr-field">
            <label>Pinned Primary Model</label>
            <select
              className="gr-select"
              disabled={form.routing_mode !== 'pinned'}
              value={form.pinned_route_id || ''}
              onChange={(e) =>
                setForm({ ...form, pinned_route_id: e.target.value ? Number(e.target.value) : null })
              }
            >
              <option value="">Select model...</option>
              {routes.map((r) => (
                <option key={r.id} value={r.id}>
                  #{r.priority} · {r.provider_name} / {r.model_name}
                </option>
              ))}
            </select>
          </div>

          <div className="gr-field">
            <label>Auto-Routing (Fastest Model)</label>
            <label className="gr-switch" style={{ marginTop: 8 }}>
              <input
                type="checkbox"
                checked={!!form.auto_routing_enabled}
                onChange={(e) => {
                  const enabled = e.target.checked;
                  setForm({
                    ...form,
                    auto_routing_enabled: enabled,
                    routing_mode: enabled && form.routing_mode === 'pinned' ? 'priority' : form.routing_mode,
                    pinned_route_id: enabled && form.routing_mode === 'pinned' ? null : form.pinned_route_id,
                  });
                }}
              />
              <span>
                {form.auto_routing_enabled
                  ? 'Enabled — auto-route to fastest model'
                  : 'Disabled — use configured priority order'}
              </span>
            </label>
            <span className="gr-field__help">
              Periodically benchmarks all enabled models, ranks them by response time in DB, and routes requests to the fastest model regardless of priority.
            </span>
          </div>

          <DurationField
            label="Speed Check Interval"
            help="How often auto-routing benchmarks all configured models"
            seconds={form.speed_check_interval_sec || 60}
            minSeconds={5}
            onChangeSeconds={(sec) => setForm({ ...form, speed_check_interval_sec: sec })}
          />

          <DurationField
            label="Background Health Check Interval"
            help="How often background worker probes failed priority models"
            seconds={form.health_check_interval_sec}
            minSeconds={5}
            onChangeSeconds={(sec) => setForm({ ...form, health_check_interval_sec: sec })}
          />

          <DurationField
            label="Outage Alert Threshold Period"
            help="Show dashboard outage alert after this downtime"
            seconds={form.alert_threshold_sec}
            minSeconds={5}
            onChangeSeconds={(sec) => setForm({ ...form, alert_threshold_sec: sec })}
          />

          <DurationField
            label="Failover & Log Auto-Clear Period"
            help="Cron purges failover events & logs older than this (0 = never)"
            seconds={form.log_retention_sec}
            minSeconds={10}
            allowZero
            includeDays
            onChangeSeconds={(sec) => setForm({ ...form, log_retention_sec: sec })}
          />

          <div className="gr-field">
            <label>Fallback Response Timeout (seconds)</label>
            <input
              className="gr-input"
              type="number"
              min={1}
              value={form.request_timeout_sec}
              onChange={(e) => setForm({ ...form, request_timeout_sec: Number(e.target.value) })}
            />
            <span className="gr-field__help">
              If a model does not respond within this time, mark it failed and fall back to the next model.
            </span>
          </div>

          <div className="gr-field">
            <label>Streaming Mode (SSE)</label>
            <label className="gr-switch" style={{ marginTop: 8 }}>
              <input
                type="checkbox"
                checked={form.streaming_enabled}
                onChange={(e) => setForm({ ...form, streaming_enabled: e.target.checked })}
              />
              <span>{form.streaming_enabled ? 'Upstream streaming enabled' : 'Force non-streaming upstream'}</span>
            </label>
            <span className="gr-field__help">
              Clients can still pass <span className="gr-code">stream: true/false</span> or <span className="gr-code">?stream=true/false</span>.
            </span>
          </div>

          <div className="gr-field">
            <label>Auth Rate Limit (max attempts / window)</label>
            <div className="gr-row" style={{ gap: 8 }}>
              <input
                className="gr-input"
                type="number"
                min={1}
                style={{ flex: 1 }}
                value={form.auth_rate_limit_max}
                onChange={(e) => setForm({ ...form, auth_rate_limit_max: Number(e.target.value) })}
                title="Max attempts"
              />
              <span className="gr-caption">per</span>
              <input
                className="gr-input"
                type="number"
                min={10}
                style={{ flex: 1 }}
                value={form.auth_rate_limit_window_sec}
                onChange={(e) => setForm({ ...form, auth_rate_limit_window_sec: Number(e.target.value) })}
                title="Window seconds"
              />
              <span className="gr-caption">sec</span>
            </div>
          </div>

          <div className="gr-field">
            <label>Global Gateway Spend Budget (USD)</label>
            <div className="gr-row" style={{ gap: 8 }}>
              <input
                className="gr-input"
                type="number"
                min={0}
                step="0.01"
                style={{ flex: 1 }}
                value={form.global_budget_limit_usd || 0}
                onChange={(e) =>
                  setForm({ ...form, global_budget_limit_usd: Math.max(0, Number(e.target.value) || 0) })
                }
                placeholder="0 = unlimited"
              />
              <select
                className="gr-select"
                style={{ width: 132, flex: 'none' }}
                value={form.global_budget_period || 'monthly'}
                onChange={(e) =>
                  setForm({ ...form, global_budget_period: e.target.value as 'daily' | 'monthly' | 'total' })
                }
                aria-label="Global budget period"
              >
                <option value="daily">Daily</option>
                <option value="monthly">Monthly</option>
                <option value="total">Lifetime</option>
              </select>
            </div>
            <span className="gr-field__help">
              {form.global_budget_limit_usd > 0
                ? `Rejects API key calls with HTTP 429 once ${form.global_budget_period} spend reaches $${form.global_budget_limit_usd.toFixed(2)}.`
                : '0 disables the global spend cap (per-key budgets still apply).'}
            </span>
          </div>

          <div className="gr-field">
            <label>Strict Requested Model Matching</label>
            <label className="gr-switch" style={{ marginTop: 8 }}>
              <input
                type="checkbox"
                checked={!!form.strict_model_routing}
                onChange={(e) => setForm({ ...form, strict_model_routing: e.target.checked })}
              />
              <span>
                {form.strict_model_routing
                  ? 'Strict — only route to matching model name (400 if unavailable)'
                  : 'Resilient — prefer matching model, fall back to other capable routes'}
              </span>
            </label>
            <span className="gr-field__help">
              Applies when clients request a specific <span className="gr-code">model</span> (not{' '}
              <span className="gr-code">router-auto</span>, <span className="gr-code">router-fastest</span>,{' '}
              <span className="gr-code">router-cheapest</span>, or a custom profile).
            </span>
          </div>

          <div className="gr-field" style={{ gridColumn: '1 / -1' }}>
            <label>Alert Webhook URL (Slack, Discord, or Generic JSON)</label>
            <div className="gr-row" style={{ gap: 8 }}>
              <input
                className="gr-input"
                type="url"
                style={{ flex: 1 }}
                placeholder="https://hooks.slack.com/services/... or https://discord.com/api/webhooks/..."
                value={form.webhook_url || ''}
                onChange={(e) => setForm({ ...form, webhook_url: e.target.value })}
              />
              <button
                type="button"
                className="gr-btn gr-btn--secondary"
                disabled={testingWebhook || !(form.webhook_url || '').trim()}
                onClick={async () => {
                  setTestingWebhook(true);
                  try {
                    await api.testWebhook(form.webhook_url);
                    onToast('Test webhook delivered');
                  } catch (err: any) {
                    onToast(err.message || 'Webhook test failed');
                  } finally {
                    setTestingWebhook(false);
                  }
                }}
              >
                {testingWebhook ? <span className="gr-spin" /> : <Icon name="bell" />} Test Webhook
              </button>
            </div>
            <div className="gr-row" style={{ gap: 14, marginTop: 8 }}>
              {(['outage', 'recovered', 'budget'] as const).map((ev) => {
                const active = (form.webhook_events || []).includes(ev);
                return (
                  <label key={ev} className="gr-switch">
                    <input
                      type="checkbox"
                      checked={active}
                      onChange={() => {
                        const cur = form.webhook_events || [];
                        setForm({
                          ...form,
                          webhook_events: active ? cur.filter((x) => x !== ev) : [...cur, ev],
                        });
                      }}
                    />
                    <span>
                      {ev === 'outage' ? 'Outage alerts' : ev === 'recovered' ? 'Recovery alerts' : 'Budget exceeded'}
                    </span>
                  </label>
                );
              })}
            </div>
            <span className="gr-field__help">
              Prometheus metrics endpoint: <span className="gr-code">{(runtimeConfig?.effective_base_url || window.location.origin)}/metrics</span>
            </span>
          </div>
        </div>

        <div className="gr-row" style={{ justifyContent: 'flex-end', marginTop: 8 }}>
          <button type="submit" className="gr-btn gr-btn--primary gr-btn--pill" disabled={saving}>
            {saving ? <span className="gr-spin" /> : <Icon name="check" />} Save Settings
          </button>
        </div>
      </form>

      <div className="gr-stack" style={{ gap: 20 }}>
        {/* Appearance Card */}
        <div className="gr-card gr-stack" style={{ gap: 16 }}>
          <div>
            <h3 className="gr-h3">Appearance</h3>
            <p className="gr-caption">Sprouter light and dark surfaces.</p>
          </div>

          <div className="gr-themecards" style={{ gridTemplateColumns: 'repeat(2, minmax(0, 1fr))' }}>
            <label className="gr-themecard">
              <input
                type="radio"
                name="gr_theme"
                checked={theme === 'light'}
                onChange={() => onThemeChange('light')}
              />
              <span className="gr-themecard__preview tp-light">
                <span className="tp-rail" />
                <span className="tp-main">
                  <i />
                  <i />
                  <i />
                </span>
              </span>
              <span className="gr-themecard__label">
                <Icon name="sun" /> Light
              </span>
            </label>

            <label className="gr-themecard">
              <input
                type="radio"
                name="gr_theme"
                checked={theme === 'dark'}
                onChange={() => onThemeChange('dark')}
              />
              <span className="gr-themecard__preview tp-dark">
                <span className="tp-rail" />
                <span className="tp-main">
                  <i />
                  <i />
                  <i />
                </span>
              </span>
              <span className="gr-themecard__label">
                <Icon name="moon" /> Dark
              </span>
            </label>
          </div>
        </div>

        {runtimeConfig && (
          <div className="gr-card gr-stack" style={{ gap: 14 }}>
            <div>
              <h3 className="gr-h3">Server Environment</h3>
              <p className="gr-caption">Active values loaded from environment / .env on startup.</p>
            </div>
            <div className="gr-stack" style={{ gap: 10 }}>
              <div className="gr-row" style={{ justifyContent: 'space-between', gap: 12 }}>
                <span className="gr-caption">Server Port</span>
                <span className="gr-code">{runtimeConfig.port}</span>
              </div>
              <div className="gr-row" style={{ justifyContent: 'space-between', gap: 12 }}>
                <span className="gr-caption">Bind Host</span>
                <span className="gr-code">{runtimeConfig.host || '0.0.0.0 (all)'}</span>
              </div>
              <div className="gr-row" style={{ justifyContent: 'space-between', gap: 12 }}>
                <span className="gr-caption">Site Base URL</span>
                <span className="gr-code" style={{ wordBreak: 'break-all', textAlign: 'right' }}>
                  {runtimeConfig.site_base_url || `${runtimeConfig.effective_base_url} (auto)`}
                </span>
              </div>
              <div className="gr-row" style={{ justifyContent: 'space-between', gap: 12 }}>
                <span className="gr-caption">Secure Cookie</span>
                <span className="gr-code">{runtimeConfig.secure_cookie ? 'true' : 'false'}</span>
              </div>
              <div className="gr-row" style={{ justifyContent: 'space-between', gap: 12 }}>
                <span className="gr-caption">Trust Proxy Headers</span>
                <span className="gr-code">{runtimeConfig.trust_proxy ? 'true' : 'false'}</span>
              </div>
            </div>
          </div>
        )}
      </div>
    </div>
  );
}
