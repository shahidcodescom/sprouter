import React, { useEffect, useState } from 'react';
import { api, CostSummary, formatCapabilityLabel, isLanguageClassification, HealthEvent, RequestLog } from '../api/client';
import { Icon } from '../components/Icons';
import { formatDuration, formatTimeAgo, RawResponseModal } from '../components/Modal';

export function LogsPage({
  logRetentionSec,
  onCleared,
  onToast,
}: {
  logRetentionSec?: number;
  onCleared?: () => Promise<void>;
  onToast: (msg: string) => void;
}) {
  const [logs, setLogs] = useState<RequestLog[]>([]);
  const [events, setEvents] = useState<HealthEvent[]>([]);
  const [costs, setCosts] = useState<CostSummary | null>(null);
  const [tab, setTab] = useState<'requests' | 'health' | 'costs'>('requests');
  const [rawModal, setRawModal] = useState<{ title: string; subtitle: string; raw: string } | null>(null);
  const [loading, setLoading] = useState(true);

  async function load() {
    setLoading(true);
    try {
      const [lRes, hRes, cRes] = await Promise.all([api.listLogs(100), api.listHealthEvents(), api.getCosts(14)]);
      setLogs(lRes.logs || []);
      setEvents(hRes.events || []);
      setCosts(cRes.summary || null);
    } catch (err: any) {
      onToast(err.message || 'Failed to load logs');
    } finally {
      setLoading(false);
    }
  }

  useEffect(() => {
    load();
  }, []);

  return (
    <div className="gr-stack" style={{ gap: 22 }}>
      <section className="gr-card">
        <div className="gr-card__head">
          <div className="gr-tabs gr-tabs--pill">
            <button
              type="button"
              className={`gr-tab ${tab === 'requests' ? 'is-active' : ''}`}
              onClick={() => setTab('requests')}
            >
              Request Logs ({logs.length})
            </button>
            <button
              type="button"
              className={`gr-tab ${tab === 'health' ? 'is-active' : ''}`}
              onClick={() => setTab('health')}
            >
              Health & Failover Events ({events.length})
            </button>
            <button
              type="button"
              className={`gr-tab ${tab === 'costs' ? 'is-active' : ''}`}
              onClick={() => setTab('costs')}
            >
              Costs & Budgets ({costs ? `$${costs.total_cost_usd.toFixed(4)}` : '$0'})
            </button>
          </div>
          <div className="gr-row" style={{ gap: 8 }}>
            {typeof logRetentionSec === 'number' && (
              <span className="gr-badge gr-badge--neutral">
                {logRetentionSec > 0 ? `Auto-clear: > ${formatDuration(logRetentionSec)}` : 'Auto-clear: Off'}
              </span>
            )}
            <button type="button" className="gr-btn gr-btn--secondary gr-btn--sm" onClick={load}>
              <Icon name="refresh" /> Refresh
            </button>
            <button
              type="button"
              className="gr-btn gr-btn--soft gr-btn--sm"
              onClick={async () => {
                if (!confirm('Clear all failover events and request logs now?')) return;
                try {
                  const res = await api.clearLogs();
                  await load();
                  await onCleared?.();
                  onToast(`Cleared ${res.deleted_events} event(s) and ${res.deleted_logs} log(s)`);
                } catch (err: any) {
                  onToast(err.message || 'Failed to clear logs');
                }
              }}
            >
              <Icon name="trash" /> Clear Now
            </button>
          </div>
        </div>

        {loading ? (
          <div className="gr-stack" style={{ gap: 10 }}>
            <div className="gr-skel" style={{ height: 42 }} />
            <div className="gr-skel" style={{ height: 42 }} />
            <div className="gr-skel" style={{ height: 42 }} />
          </div>
        ) : tab === 'requests' ? (
          logs.length === 0 ? (
            <p className="gr-muted">No requests routed yet.</p>
          ) : (
            <div className="gr-tablewrap">
              <table className="gr-table">
                <thead>
                  <tr>
                    <th>Time</th>
                    <th>Routed To</th>
                    <th>Status</th>
                    <th>Attempts / Hops</th>
                    <th>Latency</th>
                    <th>Tokens</th>
                    <th>Cost</th>
                    <th style={{ textAlign: 'right' }}>Details</th>
                  </tr>
                </thead>
                <tbody>
                  {logs.map((l) => (
                    <tr key={l.id}>
                      <td className="gr-caption">{formatTimeAgo(l.created_at)}</td>
                      <td>
                        <div className="gr-row" style={{ gap: 6, flexWrap: 'wrap' }}>
                          <span className="is-strong">{l.actual_model || l.requested_model || '—'}</span>
                          {l.requested_capabilities && l.requested_capabilities.length > 0 && (
                            <>
                              {l.requested_capabilities.map((cap) => (
                                <span
                                  key={cap}
                                  className={`gr-badge ${
                                    cap === 'multilingual'
                                      ? 'gr-badge--ink'
                                      : isLanguageClassification(cap)
                                        ? 'gr-badge--outline'
                                        : 'gr-badge--red'
                                  }`}
                                  style={{ fontSize: 11 }}
                                >
                                  {formatCapabilityLabel(cap)}
                                </span>
                              ))}
                            </>
                          )}
                        </div>
                        <div className="gr-caption">{l.provider_name || 'No healthy provider'}</div>
                      </td>
                      <td>
                        <span className={`gr-badge ${l.success ? 'gr-badge--success' : 'gr-badge--red'}`}>
                          HTTP {l.status_code}
                        </span>
                      </td>
                      <td>
                        <span className={`gr-badge ${l.attempts > 1 ? 'gr-badge--ink' : 'gr-badge--neutral'}`}>
                          {l.attempts} hop{l.attempts === 1 ? '' : 's'}
                        </span>
                      </td>
                      <td>{l.latency_ms} ms</td>
                      <td className="gr-caption">
                        {l.prompt_tokens + l.completion_tokens > 0
                          ? `${l.prompt_tokens} in / ${l.completion_tokens} out`
                          : '—'}
                      </td>
                      <td className="gr-caption">
                        {l.cache_hit ? (
                          <span className="gr-badge gr-badge--success" title="Served from response cache">
                            Cached{l.saved_cost_usd > 0 ? ` · saved $${l.saved_cost_usd.toFixed(5)}` : ''}
                          </span>
                        ) : l.cost_usd > 0 ? (
                          <span className="gr-mono">${l.cost_usd.toFixed(5)}</span>
                        ) : (
                          '—'
                        )}
                      </td>
                      <td style={{ textAlign: 'right' }}>
                        <button
                          type="button"
                          className="gr-btn gr-btn--secondary gr-btn--sm"
                          onClick={() => {
                            const formatted = JSON.stringify(
                              {
                                requested_model: l.requested_model,
                                requested_capabilities: l.requested_capabilities || [],
                                routed_provider: l.provider_name,
                                actual_model: l.actual_model,
                                cost_usd: l.cost_usd,
                                saved_cost_usd: l.saved_cost_usd,
                                cache_hit: l.cache_hit,
                                error_message: l.error_message,
                                fallback_chain: l.fallback_chain,
                                raw_response: l.raw_response,
                              },
                              null,
                              2
                            );
                            setRawModal({
                              title: `Request #${l.id} Trace`,
                              subtitle: `${new Date(l.created_at).toLocaleString()} · ${l.attempts} attempt(s)`,
                              raw: l.raw_response ? `${l.raw_response}\n\n--- Fallback Chain ---\n${formatted}` : formatted,
                            });
                          }}
                        >
                          <Icon name="code" /> Inspect
                        </button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )
        ) : tab === 'costs' ? (
          !costs ? (
            <p className="gr-muted">No cost telemetry recorded yet.</p>
          ) : (
            <div className="gr-stack" style={{ gap: 22 }}>
              <div className="gr-grid gr-cols-4">
                <div className="gr-card gr-stat" style={{ padding: 16 }}>
                  <div className="gr-overline">Period Spend ({costs.period})</div>
                  <div className="gr-stat__value" style={{ fontSize: 22, marginTop: 4 }}>
                    ${costs.period_cost_usd.toFixed(4)}
                  </div>
                  <p className="gr-caption">
                    {costs.global_budget_limit_usd > 0
                      ? `of $${costs.global_budget_limit_usd.toFixed(2)} global budget`
                      : 'No global spend cap'}
                  </p>
                </div>
                <div className="gr-card gr-stat" style={{ padding: 16 }}>
                  <div className="gr-overline">Today Spend</div>
                  <div className="gr-stat__value" style={{ fontSize: 22, marginTop: 4 }}>
                    ${costs.today_cost_usd.toFixed(4)}
                  </div>
                  <p className="gr-caption">UTC day cumulative spend</p>
                </div>
                <div className="gr-card gr-stat" style={{ padding: 16 }}>
                  <div className="gr-overline">All-Time Spend</div>
                  <div className="gr-stat__value" style={{ fontSize: 22, marginTop: 4 }}>
                    ${costs.total_cost_usd.toFixed(4)}
                  </div>
                  <p className="gr-caption">
                    {costs.total_prompt_tokens.toLocaleString()} in / {costs.total_completion_tokens.toLocaleString()} out
                  </p>
                </div>
                <div className="gr-card gr-stat" style={{ padding: 16 }}>
                  <div className="gr-overline" style={{ color: 'var(--success)' }}>Cache Savings</div>
                  <div className="gr-stat__value" style={{ fontSize: 22, marginTop: 4 }}>
                    ${costs.saved_cost_usd.toFixed(4)}
                  </div>
                  <p className="gr-caption">Avoided upstream spend via cache hits</p>
                </div>
              </div>

              {costs.daily.length > 0 && (
                <div>
                  <h3 className="gr-h3" style={{ marginBottom: 10 }}>Daily Spend (Last 14 Days)</h3>
                  <div
                    style={{
                      display: 'flex',
                      alignItems: 'flex-end',
                      gap: 8,
                      height: 120,
                      padding: '12px 8px 4px',
                      border: '1px solid var(--border)',
                      borderRadius: 12,
                    }}
                  >
                    {(() => {
                      const maxCost = Math.max(...costs.daily.map((d) => d.cost_usd), 0.00001);
                      return costs.daily.map((d) => {
                        const pct = Math.max(6, Math.round((d.cost_usd / maxCost) * 100));
                        return (
                          <div
                            key={d.date}
                            style={{ flex: 1, display: 'flex', flexDirection: 'column', alignItems: 'center', gap: 4, height: '100%', justifyContent: 'flex-end' }}
                            title={`${d.date}: $${d.cost_usd.toFixed(4)} (${d.requests} reqs)`}
                          >
                            <div
                              style={{
                                width: '100%',
                                maxWidth: 34,
                                height: `${pct}%`,
                                background: 'var(--primary)',
                                borderRadius: '6px 6px 2px 2px',
                                opacity: d.cost_usd > 0 ? 0.9 : 0.25,
                              }}
                            />
                            <span className="gr-caption" style={{ fontSize: 10 }}>
                              {d.date.slice(5)}
                            </span>
                          </div>
                        );
                      });
                    })()}
                  </div>
                </div>
              )}

              <div>
                <h3 className="gr-h3" style={{ marginBottom: 10 }}>Spend by Model</h3>
                {costs.by_model.length === 0 ? (
                  <p className="gr-muted">No model spend recorded yet.</p>
                ) : (
                  <div className="gr-tablewrap">
                    <table className="gr-table">
                      <thead>
                        <tr>
                          <th>Provider / Model</th>
                          <th>Requests</th>
                          <th>Tokens (In / Out)</th>
                          <th>Spend</th>
                          <th>Cache Saved</th>
                        </tr>
                      </thead>
                      <tbody>
                        {costs.by_model.map((m, idx) => (
                          <tr key={`${m.provider_name}-${m.model_name}-${idx}`}>
                            <td>
                              <div className="is-strong">{m.model_name}</div>
                              <div className="gr-caption">{m.provider_name}</div>
                            </td>
                            <td>{m.requests.toLocaleString()}</td>
                            <td className="gr-caption">
                              {m.prompt_tokens.toLocaleString()} / {m.completion_tokens.toLocaleString()}
                            </td>
                            <td className="gr-mono is-strong">${m.cost_usd.toFixed(5)}</td>
                            <td className="gr-mono gr-caption">${m.saved_cost_usd.toFixed(5)}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
              </div>

              <div>
                <h3 className="gr-h3" style={{ marginBottom: 10 }}>API Key Usage & Budgets</h3>
                {costs.by_key.length === 0 ? (
                  <p className="gr-muted">No router API keys created yet.</p>
                ) : (
                  <div className="gr-tablewrap">
                    <table className="gr-table">
                      <thead>
                        <tr>
                          <th>API Key</th>
                          <th>Requests</th>
                          <th>Tokens</th>
                          <th>Limits (RPM / TPM)</th>
                          <th>Period Spend / Budget</th>
                          <th>All-Time Spend</th>
                        </tr>
                      </thead>
                      <tbody>
                        {costs.by_key.map((k) => (
                          <tr key={k.key_id}>
                            <td>
                              <div className="is-strong">{k.name}</div>
                              <div className="gr-code">{k.key_prefix}</div>
                            </td>
                            <td>{k.request_count.toLocaleString()}</td>
                            <td className="gr-caption">
                              {(k.total_prompt_tokens + k.total_completion_tokens).toLocaleString()}
                            </td>
                            <td className="gr-caption">
                              {k.rpm_limit > 0 ? k.rpm_limit : '∞'} / {k.tpm_limit > 0 ? k.tpm_limit.toLocaleString() : '∞'}
                            </td>
                            <td className="gr-mono">
                              ${k.spent_usd.toFixed(4)} /{' '}
                              {k.budget_limit_usd > 0 ? `$${k.budget_limit_usd.toFixed(2)} (${k.budget_period})` : '∞'}
                            </td>
                            <td className="gr-mono is-strong">${k.total_spent_usd.toFixed(4)}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
              </div>
            </div>
          )
        ) : events.length === 0 ? (
          <p className="gr-muted">No health events recorded yet.</p>
        ) : (
          <div className="gr-tablewrap">
            <table className="gr-table">
              <thead>
                <tr>
                  <th>Time</th>
                  <th>Provider / Model</th>
                  <th>Event</th>
                  <th>Message</th>
                  <th style={{ textAlign: 'right' }}>Raw</th>
                </tr>
              </thead>
              <tbody>
                {events.map((ev) => (
                  <tr key={ev.id}>
                    <td className="gr-caption">{formatTimeAgo(ev.created_at)}</td>
                    <td>
                      <div className="is-strong">{ev.model_name}</div>
                      <div className="gr-caption">{ev.provider_name}</div>
                    </td>
                    <td>
                      <span
                        className={`gr-badge ${
                          ev.event_type === 'recovered'
                            ? 'gr-badge--success'
                            : ev.event_type === 'rate_limited'
                              ? 'gr-badge--ink'
                              : 'gr-badge--red'
                        }`}
                      >
                        {ev.event_type}
                      </span>
                    </td>
                    <td style={{ maxWidth: 360 }}>{ev.message}</td>
                    <td style={{ textAlign: 'right' }}>
                      {ev.raw_response ? (
                        <button
                          type="button"
                          className="gr-btn gr-btn--soft gr-btn--sm"
                          onClick={() =>
                            setRawModal({
                              title: `Health Event · ${ev.model_name}`,
                              subtitle: `${ev.provider_name} · ${new Date(ev.created_at).toLocaleString()}`,
                              raw: ev.raw_response,
                            })
                          }
                        >
                          View Raw
                        </button>
                      ) : (
                        <span className="gr-caption">—</span>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

      <RawResponseModal
        open={rawModal !== null}
        onClose={() => setRawModal(null)}
        title={rawModal?.title || ''}
        subtitle={rawModal?.subtitle}
        raw={rawModal?.raw || ''}
        onCopy={() => onToast('Copied to clipboard')}
      />
    </div>
  );
}
