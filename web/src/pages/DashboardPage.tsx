import React, { useState } from 'react';
import { api, DashboardData, formatCapabilityLabel, isLanguageClassification, RouteItem } from '../api/client';
import { Icon } from '../components/Icons';
import { formatDuration, formatTimeAgo, Modal, RawResponseModal } from '../components/Modal';

function truncateError(msg: string, max = 180): string {
  if (!msg || msg.length <= max) return msg;
  return msg.slice(0, max).trimEnd() + '…';
}

export function DashboardPage({
  data,
  onRefresh,
  onNavigate,
  onToast,
}: {
  data: DashboardData;
  onRefresh: () => Promise<void>;
  onNavigate: (tab: string) => void;
  onToast: (msg: string) => void;
}) {
  const [rawModal, setRawModal] = useState<{ title: string; subtitle: string; raw: string } | null>(null);
  const [ignoreModalRoute, setIgnoreModalRoute] = useState<RouteItem | null>(null);
  const [ignoreVal, setIgnoreVal] = useState<string>('1');
  const [ignoreUnit, setIgnoreUnit] = useState<'min' | 'hr' | 'day'>('hr');
  const [savingIgnore, setSavingIgnore] = useState(false);
  const [probingId, setProbingId] = useState<number | null>(null);
  const [probingAll, setProbingAll] = useState(false);
  const [checkingSpeed, setCheckingSpeed] = useState(false);
  const [togglingAuto, setTogglingAuto] = useState(false);
  const [switchingId, setSwitchingId] = useState<number | null>(null);

  const { stats, settings, active_route } = data;
  const routes = data.routes || [];
  const alerts = data.alerts || [];
  const health_events = data.health_events || [];
  const enabledRoutes = routes.filter((r) => r.enabled && r.provider_enabled);
  const isAutoRouting = settings.auto_routing_enabled && settings.routing_mode !== 'pinned';
  const isFailoverActive =
    !isAutoRouting &&
    settings.routing_mode === 'priority' &&
    enabledRoutes.length > 0 &&
    active_route !== null &&
    enabledRoutes[0].id !== active_route.id;

  async function handleMove(idx: number, dir: -1 | 1) {
    const targetIdx = idx + dir;
    if (targetIdx < 0 || targetIdx >= routes.length) return;
    const copy = [...routes];
    const [item] = copy.splice(idx, 1);
    copy.splice(targetIdx, 0, item);
    try {
      await api.reorderRoutes(copy.map((r) => r.id));
      await onRefresh();
      onToast(`Updated fallback priority for ${item.model_name}`);
    } catch (e: any) {
      onToast(e.message || 'Failed to reorder');
    }
  }

  async function handlePin(route: RouteItem) {
    setSwitchingId(route.id);
    try {
      const isCurrentlyPinned = settings.routing_mode === 'pinned' && settings.pinned_route_id === route.id;
      await api.pinRoute(route.id, isCurrentlyPinned ? 'priority' : 'pinned');
      await onRefresh();
      onToast(
        isCurrentlyPinned
          ? 'Switched back to strict Priority Fallback mode'
          : `Switched active primary model to ${route.model_name}`
      );
    } catch (e: any) {
      onToast(e.message || 'Failed to switch model');
    } finally {
      setSwitchingId(null);
    }
  }

  async function handleToggleRoute(route: RouteItem) {
    try {
      await api.updateRoute(route.id, {
        provider_id: route.provider_id,
        model_name: route.model_name,
        display_name: route.display_name,
        priority: route.priority,
        timeout_sec: route.timeout_sec,
        capabilities: route.capabilities || [],
        enabled: !route.enabled,
      });
      await onRefresh();
      onToast(`${route.model_name} ${!route.enabled ? 'enabled' : 'disabled'}`);
    } catch (e: any) {
      onToast(e.message || 'Failed to update route');
    }
  }

  async function handleProbe(route: RouteItem) {
    setProbingId(route.id);
    try {
      const res = await api.probeRoute(route.id);
      await onRefresh();
      if (res.healthy) {
        onToast(`${route.model_name} is back online and marked healthy!`);
      } else {
        onToast(`Probe failed for ${route.model_name}: ${res.error}`);
      }
    } catch (e: any) {
      onToast(e.message || 'Probe request failed');
    } finally {
      setProbingId(null);
    }
  }

  async function handleDismissAlert(route: RouteItem) {
    try {
      await api.dismissAlert(route.id);
      await onRefresh();
      onToast(`Alert dismissed for ${route.model_name}`);
    } catch (e: any) {
      onToast(e.message || 'Failed to dismiss alert');
    }
  }

  async function applyIgnore(route: RouteItem, durationSec: number) {
    setSavingIgnore(true);
    try {
      await api.ignoreRoute(route.id, durationSec);
      setIgnoreModalRoute(null);
      await onRefresh();
      onToast(
        durationSec > 0
          ? `Paused health checks & alerts for ${route.model_name} for ${formatDuration(durationSec)}`
          : `Resumed health checks for ${route.model_name}`
      );
    } catch (e: any) {
      onToast(e.message || 'Failed to update ignore state');
    } finally {
      setSavingIgnore(false);
    }
  }

  async function handleProbeAllFailed() {
    setProbingAll(true);
    try {
      const res = await api.probeFailed();
      await onRefresh();
      onToast(res.probed > 0 ? `Probed ${res.probed} failed route(s)` : 'No failed routes to probe');
    } catch (e: any) {
      onToast(e.message || 'Failed to run probes');
    } finally {
      setProbingAll(false);
    }
  }

  async function handleRunSpeedCheck() {
    setCheckingSpeed(true);
    try {
      const res = await api.runSpeedCheck();
      await onRefresh();
      onToast(
        res.checked > 0
          ? `Speed check complete for ${res.checked} model(s) — rankings updated`
          : 'No enabled models to benchmark'
      );
    } catch (e: any) {
      onToast(e.message || 'Speed check failed');
    } finally {
      setCheckingSpeed(false);
    }
  }

  async function handleToggleAutoRouting() {
    setTogglingAuto(true);
    try {
      const nextEnabled = !settings.auto_routing_enabled;
      await api.updateSettings({
        ...settings,
        auto_routing_enabled: nextEnabled,
        routing_mode: nextEnabled && settings.routing_mode === 'pinned' ? 'priority' : settings.routing_mode,
        pinned_route_id: nextEnabled && settings.routing_mode === 'pinned' ? null : settings.pinned_route_id,
      });
      await onRefresh();
      onToast(
        nextEnabled
          ? 'Auto-routing enabled — benchmarking all models by response speed'
          : 'Auto-routing disabled — reverted to priority order'
      );
    } catch (e: any) {
      onToast(e.message || 'Failed to update auto-routing');
    } finally {
      setTogglingAuto(false);
    }
  }

  const successPct = Math.round(stats.success_rate);

  return (
    <div className="gr-stack" style={{ gap: 22 }}>
      {/* Outage Alerts for models down >= alert_threshold_sec */}
      {alerts && alerts.length > 0 && (
        <div className="gr-stack" style={{ gap: 10 }}>
          {alerts.map((al) => (
            <div key={al.id} className="gr-alert gr-alert--danger" style={{ alignItems: 'center', flexWrap: 'wrap' }}>
              <Icon name="alert" />
              <div style={{ flex: 1, minWidth: 220 }}>
                <b>
                  Model Unavailable Alert: {al.provider_name} / {al.model_name} (Priority #{al.priority})
                </b>
                <span style={{ fontSize: 13 }}>
                  Unavailable for {formatDuration(al.down_seconds)} (threshold {formatDuration(settings.alert_threshold_sec)}) ·{' '}
                  {truncateError(al.last_error || 'Unknown error')}
                </span>
              </div>
              <div className="gr-row" style={{ gap: 8 }}>
                <button
                  type="button"
                  className="gr-btn gr-btn--secondary gr-btn--sm"
                  onClick={() =>
                    setRawModal({
                      title: `Raw Error Response · ${al.model_name}`,
                      subtitle: `${al.provider_name} (${al.provider_type}) · Down ${formatDuration(al.down_seconds)}`,
                      raw: al.last_raw_response || al.last_error,
                    })
                  }
                >
                  <Icon name="code" /> View Raw
                </button>
                <button
                  type="button"
                  className="gr-btn gr-btn--secondary gr-btn--sm"
                  onClick={() => {
                    setIgnoreVal('1');
                    setIgnoreUnit('hr');
                    setIgnoreModalRoute(al);
                  }}
                >
                  <Icon name="clock" /> Ignore for...
                </button>
                <button
                  type="button"
                  className="gr-btn gr-btn--primary gr-btn--sm"
                  disabled={probingId === al.id}
                  onClick={() => handleProbe(al)}
                >
                  {probingId === al.id ? <span className="gr-spin" /> : <Icon name="refresh" />} Re-test
                </button>
                <button
                  type="button"
                  className="gr-iconbtn gr-iconbtn--outline gr-iconbtn--sm"
                  title="Close alert"
                  aria-label="Close alert"
                  onClick={() => handleDismissAlert(al)}
                >
                  <Icon name="x" />
                </button>
              </div>
            </div>
          ))}
        </div>
      )}

      {/* Hero + Active Routing Summary */}
      <section className="gr-card" style={{ display: 'flex', flexWrap: 'wrap', alignItems: 'center', gap: 24 }}>
        <div style={{ flex: '1 1 320px' }} className="gr-stack">
          <div className="gr-row" style={{ gap: 8 }}>
            <span className="gr-overline">Live Routing Status</span>
            {settings.routing_mode === 'pinned' ? (
              <span className="gr-badge gr-badge--ink">Pinned Model Mode</span>
            ) : isAutoRouting ? (
              <span className="gr-badge gr-badge--success">
                <span className="gr-dot" /> Auto-Routing · Fastest Model
              </span>
            ) : settings.routing_mode === 'cheapest' ? (
              <span className="gr-badge gr-badge--success">
                <span className="gr-dot" /> Cheapest Model Mode
              </span>
            ) : isFailoverActive ? (
              <span className="gr-badge gr-badge--red">
                <span className="gr-dot" /> Failover Active
              </span>
            ) : (
              <span className="gr-badge gr-badge--success">
                <span className="gr-dot" /> Priority Order Active
              </span>
            )}
          </div>
          <h1 className="gr-h1" style={{ fontSize: 30, lineHeight: '36px' }}>
            {active_route ? (
              <>
                Routing via <span className="gr-grad-text">{active_route.display_name || active_route.model_name}</span>
              </>
            ) : (
              <>
                Configure your <span className="gr-grad-text">AI fallback chain</span>
              </>
            )}
          </h1>
          <p className="gr-muted">
            {active_route
              ? isAutoRouting
                ? `Provider: ${active_route.provider_name} (${active_route.provider_type}) · ${active_route.speed_rank > 0 ? `Speed Rank #${active_route.speed_rank} (${active_route.speed_latency_ms} ms)` : `Priority #${active_route.priority}`} · Speed check every ${formatDuration(settings.speed_check_interval_sec || 60)}.`
                : `Provider: ${active_route.provider_name} (${active_route.provider_type}) · Priority #${active_route.priority} · Background health check every ${formatDuration(settings.health_check_interval_sec)}.`
              : 'Add at least one AI provider and model to activate the OpenAI-compatible /v1/chat/completions endpoint.'}
          </p>
        </div>
        <div className="gr-row" style={{ gap: 10 }}>
          {stats.failing_routes > 0 && (
            <button
              type="button"
              className="gr-btn gr-btn--soft gr-btn--pill"
              disabled={probingAll}
              onClick={handleProbeAllFailed}
            >
              {probingAll ? <span className="gr-spin" /> : <Icon name="refresh" />} Probe Failed ({stats.failing_routes})
            </button>
          )}
          <button
            type="button"
            className="gr-btn gr-btn--secondary gr-btn--pill"
            onClick={() => onNavigate('providers')}
          >
            <Icon name="plus" /> Add Provider / Model
          </button>
          <button
            type="button"
            className="gr-btn gr-btn--primary gr-btn--pill"
            onClick={() => onNavigate('playground')}
          >
            <Icon name="zap" /> Test Router
          </button>
        </div>
      </section>

      {/* KPI Stat Cards */}
      <section className="gr-grid gr-cols-4">
        <div className="gr-card gr-stat">
          <div className="gr-stat__top">
            <span className="gr-ring gr-ring--success" style={{ '--p': successPct } as React.CSSProperties}>
              <b>{successPct}%</b>
            </span>
            <div>
              <div className="gr-overline" style={{ color: 'var(--success)' }}>Reliability</div>
              <div className="gr-stat__value">{stats.total_requests}</div>
            </div>
          </div>
          <p className="gr-caption">
            Total routed requests ({stats.successful_requests} ok · {stats.failed_requests} failed)
          </p>
        </div>

        <div className="gr-card gr-stat">
          <div className="gr-stat__top">
            <span className="gr-well gr-well--brand">
              <Icon name="workflow" />
            </span>
            <div>
              <div className="gr-overline">Spend & Budget</div>
              <div className="gr-stat__value">${(stats.period_cost_usd || 0).toFixed(4)}</div>
            </div>
          </div>
          <p className="gr-caption">
            {settings.global_budget_limit_usd > 0
              ? `${settings.global_budget_period} cap $${settings.global_budget_limit_usd.toFixed(2)}`
              : `$${(stats.total_cost_usd || 0).toFixed(4)} total`}
            {stats.saved_cost_usd > 0 ? ` · $${stats.saved_cost_usd.toFixed(4)} cache saved` : ''} · {stats.failovers_triggered} failover(s)
          </p>
        </div>

        <div className="gr-card gr-stat">
          <div className="gr-stat__top">
            <span className="gr-well">
              <Icon name="zap" />
            </span>
            <div>
              <div className="gr-overline">Avg Latency</div>
              <div className="gr-stat__value">{stats.avg_latency_ms} ms</div>
            </div>
          </div>
          <p className="gr-caption">Mean successful completion turnaround</p>
        </div>

        <div className="gr-card gr-stat">
          <div className="gr-stat__top">
            <span className="gr-well" style={stats.failing_routes > 0 ? { background: 'var(--danger-tint)', color: 'var(--danger)' } : undefined}>
              <Icon name={stats.failing_routes > 0 ? 'alert' : 'layers'} />
            </span>
            <div>
              <div className="gr-overline">Model Pool</div>
              <div className="gr-stat__value">
                {stats.healthy_routes}/{stats.healthy_routes + stats.failing_routes}
              </div>
            </div>
          </div>
          <p className="gr-caption">
            {stats.failing_routes > 0
              ? `${stats.failing_routes} failing · ${stats.active_alerts} alert(s)`
              : 'All enabled models healthy'}
          </p>
        </div>
      </section>

      {/* Orderly Fallback Queue & Live Model Switcher */}
      <section className="gr-card">
        <div className="gr-card__head">
          <div>
            <h2 className="gr-h3">Orderly Fallback List & Model Switcher</h2>
            <p className="gr-caption">
              {isAutoRouting
                ? 'Auto-routing is enabled: requests route automatically to the fastest ranked healthy model regardless of priority order.'
                : 'Requests start at the active primary model and skip failed routes until the background worker confirms recovery.'}
            </p>
          </div>
          <div className="gr-row" style={{ gap: 8 }}>
            {routes.length > 0 && (
              <>
                <button
                  type="button"
                  className={`gr-btn gr-btn--sm gr-btn--pill ${settings.auto_routing_enabled ? 'gr-btn--primary' : 'gr-btn--secondary'}`}
                  disabled={togglingAuto}
                  onClick={handleToggleAutoRouting}
                >
                  {togglingAuto ? <span className="gr-spin" /> : <Icon name="zap" />}
                  {settings.auto_routing_enabled ? 'Auto-Routing: ON' : 'Auto-Routing: OFF'}
                </button>
                <button
                  type="button"
                  className="gr-btn gr-btn--soft gr-btn--sm gr-btn--pill"
                  disabled={checkingSpeed}
                  onClick={handleRunSpeedCheck}
                >
                  {checkingSpeed ? <span className="gr-spin" /> : <Icon name="refresh" />} Check Speed Now
                </button>
              </>
            )}
            {settings.routing_mode === 'pinned' && (
              <button
                type="button"
                className="gr-btn gr-btn--soft gr-btn--sm gr-btn--pill"
                onClick={() => handlePin({ id: settings.pinned_route_id || 0 } as RouteItem)}
              >
                Reset to Priority Order
              </button>
            )}
          </div>
        </div>

        {routes.length === 0 ? (
          <div className="gr-empty">
            <span className="gr-well gr-well--lg">
              <Icon name="workflow" />
            </span>
            <h3 className="gr-h3">No models in fallback queue</h3>
            <p className="gr-muted" style={{ maxWidth: 420 }}>
              Add your first provider (ChatGPT, Gemini, Anthropic, OpenRouter, Ollama, NVIDIA) and stack models in priority order.
            </p>
            <button type="button" className="gr-btn gr-btn--primary gr-btn--pill" onClick={() => onNavigate('providers')}>
              <Icon name="plus" /> Configure Providers & Models
            </button>
          </div>
        ) : (
          <div className="gr-stack" style={{ gap: 10 }}>
            {routes.map((rt, idx) => {
              const isActive = active_route?.id === rt.id;
              const isPinned = settings.routing_mode === 'pinned' && settings.pinned_route_id === rt.id;
              const isOff = !rt.enabled || !rt.provider_enabled;
              const rowClass = [
                'gr-route-row',
                isActive ? 'is-active-route' : '',
                rt.status === 'failed' && !isOff ? 'is-failing' : '',
                isOff ? 'is-disabled' : '',
              ]
                .filter(Boolean)
                .join(' ');

              return (
                <div key={rt.id} className={rowClass}>
                  <div className="gr-priority-pill" title={`Priority #${rt.priority}`}>
                    #{idx + 1}
                  </div>

                  <div style={{ minWidth: 0 }}>
                    <div className="gr-row" style={{ gap: 8 }}>
                      <span className="gr-label" style={{ fontWeight: 700 }}>
                        {rt.display_name || rt.model_name}
                      </span>
                      <span className="gr-code">{rt.model_name}</span>
                      {isActive && (
                        <span className="gr-badge gr-badge--solid">Active Route</span>
                      )}
                      {isPinned && (
                        <span className="gr-badge gr-badge--ink">Pinned</span>
                      )}
                      {rt.speed_rank > 0 && !isOff && (
                        <span
                          className={`gr-badge ${rt.speed_rank === 1 ? 'gr-badge--success' : 'gr-badge--neutral'}`}
                          title={
                            rt.speed_checked_at
                              ? `Speed checked ${formatTimeAgo(rt.speed_checked_at)} (${rt.speed_latency_ms} ms)`
                              : `Speed rank #${rt.speed_rank}`
                          }
                        >
                          {rt.speed_rank === 1 ? `Fastest #1 · ${rt.speed_latency_ms} ms` : `Speed #${rt.speed_rank} · ${rt.speed_latency_ms} ms`}
                        </span>
                      )}
                      {rt.capabilities && rt.capabilities.length > 0 && (
                        <>
                          {rt.capabilities.map((cap) => (
                            <span
                              key={cap}
                              className={`gr-badge ${
                                cap === 'multilingual'
                                  ? 'gr-badge--ink'
                                  : isLanguageClassification(cap)
                                    ? 'gr-badge--outline'
                                    : 'gr-badge--neutral'
                              }`}
                              style={{ fontSize: 11 }}
                            >
                              {formatCapabilityLabel(cap)}
                            </span>
                          ))}
                        </>
                      )}
                    </div>
                    <div className="gr-caption" style={{ marginTop: 3 }}>
                      {rt.provider_name} ({rt.provider_type}) · {rt.total_requests} reqs · {rt.total_failures} fails
                      {(rt.input_cost_per_1m > 0 || rt.output_cost_per_1m > 0)
                        ? ` · $${rt.input_cost_per_1m}/$${rt.output_cost_per_1m} per 1M`
                        : ''}
                      {rt.timeout_sec > 0 ? ` · Timeout ${rt.timeout_sec}s` : ''}
                      {rt.status === 'failed' && rt.last_error ? ` · Error: ${truncateError(rt.last_error, 120)}` : ''}
                    </div>
                  </div>

                  <div>
                    {isOff ? (
                      <span className="gr-badge gr-badge--neutral">Disabled</span>
                    ) : rt.is_ignored ? (
                      <span className="gr-badge gr-badge--ink" title="Health checks paused until period ends">
                        Ignored ({formatDuration(rt.ignore_remaining_sec)})
                      </span>
                    ) : rt.is_cooling_down ? (
                      <span className="gr-badge gr-badge--ink" title="Temporary rate-limit cooldown (Retry-After)">
                        Cooldown ({formatDuration(rt.cooldown_remaining_sec || 1)})
                      </span>
                    ) : rt.status === 'failed' ? (
                      <span className="gr-badge gr-badge--red">
                        <span className="gr-dot" /> Failed {rt.down_seconds > 0 ? `(${formatDuration(rt.down_seconds)})` : ''}
                      </span>
                    ) : (
                      <span className="gr-badge gr-badge--success">
                        <span className="gr-dot" /> Healthy
                      </span>
                    )}
                  </div>

                  <div className="gr-caption">
                    <div style={{ color: 'var(--heading)', fontWeight: 500 }}>
                      {rt.avg_latency_ms > 0 ? `${rt.avg_latency_ms} ms` : '—'}
                    </div>
                    <div>{rt.last_success_at ? formatTimeAgo(rt.last_success_at) : 'No calls yet'}</div>
                  </div>

                  <div className="gr-row" style={{ gap: 6, justifyContent: 'flex-end' }}>
                    <button
                      type="button"
                      className="gr-iconbtn gr-iconbtn--outline gr-iconbtn--sm"
                      disabled={idx === 0}
                      onClick={() => handleMove(idx, -1)}
                      title="Move up in priority"
                    >
                      <Icon name="chevron-up" />
                    </button>
                    <button
                      type="button"
                      className="gr-iconbtn gr-iconbtn--outline gr-iconbtn--sm"
                      disabled={idx === routes.length - 1}
                      onClick={() => handleMove(idx, 1)}
                      title="Move down in priority"
                    >
                      <Icon name="chevron-down" />
                    </button>
                    <button
                      type="button"
                      className={`gr-btn gr-btn--sm ${isPinned ? 'gr-btn--ink' : 'gr-btn--secondary'}`}
                      disabled={isOff || switchingId === rt.id}
                      onClick={() => handlePin(rt)}
                      title="Switch primary model directly from dashboard"
                    >
                      {isPinned ? 'Unpin' : 'Switch Here'}
                    </button>
                    <button
                      type="button"
                      className="gr-iconbtn gr-iconbtn--outline gr-iconbtn--sm"
                      disabled={probingId === rt.id}
                      onClick={() => handleProbe(rt)}
                      title="Probe model health now"
                    >
                      {probingId === rt.id ? <span className="gr-spin" /> : <Icon name="refresh" />}
                    </button>
                    {rt.is_ignored ? (
                      <button
                        type="button"
                        className="gr-btn gr-btn--soft gr-btn--sm"
                        disabled={savingIgnore}
                        onClick={() => applyIgnore(rt, 0)}
                        title="Resume health checks and routing for this model"
                      >
                        Unignore
                      </button>
                    ) : rt.status === 'failed' ? (
                      <button
                        type="button"
                        className="gr-btn gr-btn--secondary gr-btn--sm"
                        onClick={() => {
                          setIgnoreVal('1');
                          setIgnoreUnit('hr');
                          setIgnoreModalRoute(rt);
                        }}
                        title="Ignore model and pause health checks for a period"
                      >
                        Ignore
                      </button>
                    ) : null}
                    {rt.last_raw_response && (
                      <button
                        type="button"
                        className="gr-btn gr-btn--soft gr-btn--sm"
                        onClick={() =>
                          setRawModal({
                            title: `Raw Response · ${rt.model_name}`,
                            subtitle: `${rt.provider_name} · Last checked ${formatTimeAgo(rt.last_checked_at)}`,
                            raw: rt.last_raw_response,
                          })
                        }
                      >
                        Raw
                      </button>
                    )}
                    <label className="gr-switch" title="Enable / disable route">
                      <input type="checkbox" checked={rt.enabled} onChange={() => handleToggleRoute(rt)} />
                    </label>
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </section>

      {/* Background Worker Health Events */}
      <section className="gr-card">
        <div className="gr-card__head">
          <h2 className="gr-h3">Background Health & Recovery Feed</h2>
          <button type="button" className="gr-card__action" onClick={() => onNavigate('logs')}>
            View all logs <Icon name="arrow-right" />
          </button>
        </div>
        {health_events.length === 0 ? (
          <p className="gr-muted">No health state transitions recorded yet. Failed models and background recoveries appear here.</p>
        ) : (
          <div className="gr-stack" style={{ gap: 10 }}>
            {health_events.slice(0, 6).map((ev) => (
              <div key={ev.id} className="gr-notif">
                <span className={`gr-well gr-well--sm`} style={ev.event_type === 'recovered' ? { background: 'var(--success-tint)', color: 'var(--success)' } : undefined}>
                  <Icon name={ev.event_type === 'recovered' ? 'check' : 'alert'} />
                </span>
                <div className="gr-notif__body">
                  <div className="gr-notif__title">
                    <span>
                      {ev.provider_name} / {ev.model_name}
                    </span>
                    <span className={`gr-badge ${ev.event_type === 'recovered' ? 'gr-badge--success' : 'gr-badge--red'}`}>
                      {ev.event_type === 'recovered' ? 'Recovered' : ev.event_type === 'probe_failed' ? 'Probe Failed' : 'Circuit Open'}
                    </span>
                    <span className="gr-spacer" />
                    <span className="gr-caption">{formatTimeAgo(ev.created_at)}</span>
                  </div>
                  <div className="gr-caption">{ev.message}</div>
                </div>
                {ev.raw_response && (
                  <button
                    type="button"
                    className="gr-btn gr-btn--secondary gr-btn--sm"
                    onClick={() =>
                      setRawModal({
                        title: `Raw Event Payload · ${ev.model_name}`,
                        subtitle: `${ev.provider_name} · ${new Date(ev.created_at).toLocaleString()}`,
                        raw: ev.raw_response,
                      })
                    }
                  >
                    View Raw
                  </button>
                )}
              </div>
            ))}
          </div>
        )}
      </section>

      <RawResponseModal
        open={rawModal !== null}
        onClose={() => setRawModal(null)}
        title={rawModal?.title || ''}
        subtitle={rawModal?.subtitle}
        raw={rawModal?.raw || ''}
        onCopy={() => onToast('Raw response copied to clipboard')}
      />

      <Modal
        open={ignoreModalRoute !== null}
        onClose={() => setIgnoreModalRoute(null)}
        title={`Ignore Model · ${ignoreModalRoute?.model_name || ''}`}
        subtitle="The model will be skipped from routing, outage alerts, and background health checks until this period ends."
        footer={
          <>
            <button type="button" className="gr-btn gr-btn--secondary" onClick={() => setIgnoreModalRoute(null)}>
              Cancel
            </button>
            <button
              type="button"
              className="gr-btn gr-btn--primary"
              disabled={savingIgnore || !ignoreModalRoute}
              onClick={() => {
                if (!ignoreModalRoute) return;
                const mult = ignoreUnit === 'day' ? 86400 : ignoreUnit === 'hr' ? 3600 : 60;
                const sec = Math.max(60, Math.round(Number(ignoreVal || 1) * mult));
                applyIgnore(ignoreModalRoute, sec);
              }}
            >
              {savingIgnore ? <span className="gr-spin" /> : 'Ignore Model'}
            </button>
          </>
        }
      >
        <div className="gr-stack" style={{ gap: 14 }}>
          <div>
            <div className="gr-caption" style={{ marginBottom: 8 }}>Quick presets</div>
            <div className="gr-row" style={{ gap: 8 }}>
              {[
                { label: '15 min', sec: 900 },
                { label: '1 hour', sec: 3600 },
                { label: '6 hours', sec: 21600 },
                { label: '12 hours', sec: 43200 },
                { label: '24 hours', sec: 86400 },
              ].map((p) => (
                <button
                  key={p.sec}
                  type="button"
                  className="gr-btn gr-btn--soft gr-btn--sm gr-btn--pill"
                  disabled={savingIgnore}
                  onClick={() => ignoreModalRoute && applyIgnore(ignoreModalRoute, p.sec)}
                >
                  {p.label}
                </button>
              ))}
            </div>
          </div>

          <div className="gr-field">
            <label>Or custom duration</label>
            <div className="gr-row" style={{ gap: 8, flexWrap: 'nowrap' }}>
              <input
                className="gr-input"
                type="number"
                min={1}
                step="any"
                style={{ flex: 1 }}
                value={ignoreVal}
                onChange={(e) => setIgnoreVal(e.target.value)}
              />
              <select
                className="gr-select"
                style={{ width: 128, flex: 'none' }}
                value={ignoreUnit}
                onChange={(e) => setIgnoreUnit(e.target.value as 'min' | 'hr' | 'day')}
              >
                <option value="min">Minutes</option>
                <option value="hr">Hours</option>
                <option value="day">Days</option>
              </select>
            </div>
          </div>
        </div>
      </Modal>
    </div>
  );
}
