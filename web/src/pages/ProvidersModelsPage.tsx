import React, { useCallback, useEffect, useState } from 'react';
import {
  api,
  CapabilityPreset,
  DEFAULT_CAPABILITY_PRESETS,
  formatCapabilityLabel,
  isLanguageClassification,
  normalizeCapabilityTag,
  Provider,
  ProviderModelInfo,
  ProviderPreset,
  ModelPricingPreset,
  RouteItem,
  RoutingProfile,
} from '../api/client';
import { Icon } from '../components/Icons';
import { Modal } from '../components/Modal';

export function ProvidersModelsPage({
  providers,
  routes,
  profiles = [],
  onRefresh,
  onToast,
}: {
  providers: Provider[];
  routes: RouteItem[];
  profiles?: RoutingProfile[];
  onRefresh: () => Promise<void>;
  onToast: (msg: string) => void;
}) {
  const [presets, setPresets] = useState<ProviderPreset[]>([]);
  const [capabilityPresets, setCapabilityPresets] = useState<CapabilityPreset[]>(DEFAULT_CAPABILITY_PRESETS);
  const [provModalOpen, setProvModalOpen] = useState(false);
  const [editingProv, setEditingProv] = useState<Provider | null>(null);

  const [pName, setPName] = useState('');
  const [pType, setPType] = useState('openai');
  const [pBaseURL, setPBaseURL] = useState('https://api.openai.com/v1');
  const [pApiKey, setPApiKey] = useState('');
  const [pHeadersText, setPHeadersText] = useState('');
  const [pEnabled, setPEnabled] = useState(true);
  const [savingProv, setSavingProv] = useState(false);

  const [routeModalOpen, setRouteModalOpen] = useState(false);
  const [editingRoute, setEditingRoute] = useState<RouteItem | null>(null);
  const [rProviderId, setRProviderId] = useState<number>(0);
  const [rModelName, setRModelName] = useState('');
  const [rDisplayName, setRDisplayName] = useState('');
  const [rPriority, setRPriority] = useState<number>(1);
  const [rTimeoutSec, setRTimeoutSec] = useState<number>(0);
  const [rInputCost, setRInputCost] = useState<string>('0');
  const [rOutputCost, setROutputCost] = useState<string>('0');
  const [pricingPresets, setPricingPresets] = useState<ModelPricingPreset[]>([]);
  const [rCapabilities, setRCapabilities] = useState<string[]>([]);
  const [customCapInput, setCustomCapInput] = useState('');
  const [rEnabled, setREnabled] = useState(true);
  const [savingRoute, setSavingRoute] = useState(false);
  const [capFilter, setCapFilter] = useState<string>('all');

  const [apiModels, setApiModels] = useState<ProviderModelInfo[]>([]);
  const [loadingModels, setLoadingModels] = useState(false);
  const [modelsErr, setModelsErr] = useState('');
  const [modelFilter, setModelFilter] = useState('');

  const [profModalOpen, setProfModalOpen] = useState(false);
  const [editingProf, setEditingProf] = useState<RoutingProfile | null>(null);
  const [profName, setProfName] = useState('');
  const [profDesc, setProfDesc] = useState('');
  const [profStrategy, setProfStrategy] = useState<'priority' | 'fastest' | 'cheapest'>('priority');
  const [profRouteIds, setProfRouteIds] = useState<number[]>([]);
  const [profCaps, setProfCaps] = useState<string[]>([]);
  const [profLangs, setProfLangs] = useState<string[]>([]);
  const [profStrict, setProfStrict] = useState(false);
  const [profEnabled, setProfEnabled] = useState(true);
  const [savingProf, setSavingProf] = useState(false);

  const fetchModelsForProvider = useCallback(async (providerId: number, autoSelectFirst = false) => {
    if (!providerId) {
      setApiModels([]);
      return;
    }
    setLoadingModels(true);
    setModelsErr('');
    try {
      const res = await api.listProviderModels(providerId);
      const list = res.models || [];
      setApiModels(list);
      if (autoSelectFirst && list.length > 0) {
        setRModelName((prev) => prev || list[0].id);
        setRDisplayName((prev) => prev || list[0].display_name || list[0].id);
      }
    } catch (err: any) {
      setApiModels([]);
      setModelsErr(err.message || 'Could not fetch models from provider API');
    } finally {
      setLoadingModels(false);
    }
  }, []);

  useEffect(() => {
    api.presets().then((res) => setPresets(res.presets)).catch(() => {});
    api
      .capabilities()
      .then((res) => {
        if (res.capabilities && res.capabilities.length > 0) {
          setCapabilityPresets(res.capabilities);
        }
      })
      .catch(() => {});
    api
      .pricingPresets()
      .then((res) => setPricingPresets(res.presets || []))
      .catch(() => {});
  }, []);

  function openNewProvider(preset?: ProviderPreset) {
    setEditingProv(null);
    if (preset) {
      setPName(preset.label);
      setPType(preset.type);
      setPBaseURL(preset.default_base_url);
    } else {
      setPName('');
      setPType('openai');
      setPBaseURL('https://api.openai.com/v1');
    }
    setPApiKey('');
    setPHeadersText('');
    setPEnabled(true);
    setProvModalOpen(true);
  }

  function openEditProvider(p: Provider) {
    setEditingProv(p);
    setPName(p.name);
    setPType(p.type);
    setPBaseURL(p.base_url);
    setPApiKey('');
    setPHeadersText(
      Object.keys(p.extra_headers || {}).length > 0 ? JSON.stringify(p.extra_headers, null, 2) : ''
    );
    setPEnabled(p.enabled);
    setProvModalOpen(true);
  }

  async function saveProvider(e: React.FormEvent) {
    e.preventDefault();
    setSavingProv(true);
    try {
      let extraHeaders: Record<string, string> = {};
      if (pHeadersText.trim()) {
        extraHeaders = JSON.parse(pHeadersText);
      }
      if (editingProv) {
        await api.updateProvider(editingProv.id, {
          name: pName,
          type: pType,
          base_url: pBaseURL,
          api_key: pApiKey ? pApiKey : undefined,
          extra_headers: extraHeaders,
          enabled: pEnabled,
        });
        onToast(`Updated provider "${pName}"`);
      } else {
        await api.createProvider({
          name: pName,
          type: pType,
          base_url: pBaseURL,
          api_key: pApiKey,
          extra_headers: extraHeaders,
          enabled: pEnabled,
        });
        onToast(`Added provider "${pName}"`);
      }
      setProvModalOpen(false);
      await onRefresh();
    } catch (err: any) {
      onToast(err.message || 'Failed to save provider');
    } finally {
      setSavingProv(false);
    }
  }

  async function deleteProvider(p: Provider) {
    if (!confirm(`Delete provider "${p.name}" and all its fallback models?`)) return;
    try {
      await api.deleteProvider(p.id);
      await onRefresh();
      onToast(`Deleted provider "${p.name}"`);
    } catch (err: any) {
      onToast(err.message || 'Failed to delete provider');
    }
  }

  function openNewRoute(preselectProviderId?: number) {
    setEditingRoute(null);
    const pid = preselectProviderId || providers[0]?.id || 0;
    setRProviderId(pid);
    setRModelName('');
    setRDisplayName('');
    setModelFilter('');
    setRPriority(routes.length + 1);
    setRTimeoutSec(0);
    setRInputCost('0');
    setROutputCost('0');
    setRCapabilities([]);
    setCustomCapInput('');
    setREnabled(true);
    setRouteModalOpen(true);
    if (pid) {
      fetchModelsForProvider(pid, true);
    }
  }

  function openEditRoute(rt: RouteItem) {
    setEditingRoute(rt);
    setRProviderId(rt.provider_id);
    setRModelName(rt.model_name);
    setRDisplayName(rt.display_name);
    setModelFilter('');
    setRPriority(rt.priority);
    setRTimeoutSec(rt.timeout_sec || 0);
    setRInputCost(String(rt.input_cost_per_1m ?? 0));
    setROutputCost(String(rt.output_cost_per_1m ?? 0));
    setRCapabilities(rt.capabilities || []);
    setCustomCapInput('');
    setREnabled(rt.enabled);
    setRouteModalOpen(true);
    fetchModelsForProvider(rt.provider_id, false);
  }

  function toggleCapability(capId: string) {
    setRCapabilities((prev) => (prev.includes(capId) ? prev.filter((c) => c !== capId) : [...prev, capId]));
  }

  function addCustomCapability() {
    const norm = normalizeCapabilityTag(customCapInput);
    if (!norm) return;
    setRCapabilities((prev) => (prev.includes(norm) ? prev : [...prev, norm]));
    setCustomCapInput('');
  }

  function applyPricingPresetForModel(model: string, provType?: string) {
    if (provType === 'ollama') {
      setRInputCost('0');
      setROutputCost('0');
      return true;
    }
    const clean = (model || '').toLowerCase().split('/').pop() || '';
    const match = pricingPresets.find((p) => clean.includes(p.pattern));
    if (match) {
      setRInputCost(String(match.input_cost_per_1m));
      setROutputCost(String(match.output_cost_per_1m));
      return true;
    }
    return false;
  }

  async function saveRoute(e: React.FormEvent) {
    e.preventDefault();
    setSavingRoute(true);
    const inCost = Math.max(0, Number(rInputCost) || 0);
    const outCost = Math.max(0, Number(rOutputCost) || 0);
    try {
      if (editingRoute) {
        await api.updateRoute(editingRoute.id, {
          provider_id: rProviderId,
          model_name: rModelName,
          display_name: rDisplayName || rModelName,
          priority: rPriority,
          timeout_sec: rTimeoutSec,
          capabilities: rCapabilities,
          input_cost_per_1m: inCost,
          output_cost_per_1m: outCost,
          enabled: rEnabled,
        });
        onToast(`Updated model "${rModelName}"`);
      } else {
        await api.createRoute({
          provider_id: rProviderId,
          model_name: rModelName,
          display_name: rDisplayName || rModelName,
          priority: rPriority,
          timeout_sec: rTimeoutSec,
          capabilities: rCapabilities,
          input_cost_per_1m: inCost,
          output_cost_per_1m: outCost,
          enabled: rEnabled,
        });
        onToast(`Added model "${rModelName}" to fallback list`);
      }
      setRouteModalOpen(false);
      await onRefresh();
    } catch (err: any) {
      onToast(err.message || 'Failed to save model route');
    } finally {
      setSavingRoute(false);
    }
  }

  async function deleteRoute(rt: RouteItem) {
    if (!confirm(`Remove "${rt.model_name}" from fallback queue?`)) return;
    try {
      await api.deleteRoute(rt.id);
      await onRefresh();
      onToast(`Removed "${rt.model_name}"`);
    } catch (err: any) {
      onToast(err.message || 'Failed to remove model');
    }
  }

  function openNewProfile() {
    setEditingProf(null);
    setProfName('');
    setProfDesc('');
    setProfStrategy('priority');
    setProfRouteIds([]);
    setProfCaps([]);
    setProfLangs([]);
    setProfStrict(false);
    setProfEnabled(true);
    setProfModalOpen(true);
  }

  function openEditProfile(p: RoutingProfile) {
    setEditingProf(p);
    setProfName(p.name);
    setProfDesc(p.description || '');
    setProfStrategy(p.strategy || 'priority');
    setProfRouteIds(p.route_ids || []);
    setProfCaps(p.capabilities || []);
    setProfLangs(p.languages || []);
    setProfStrict(!!p.strict);
    setProfEnabled(!!p.enabled);
    setProfModalOpen(true);
  }

  function toggleProfRoute(rid: number) {
    setProfRouteIds((prev) => (prev.includes(rid) ? prev.filter((id) => id !== rid) : [...prev, rid]));
  }

  async function saveProfile(e: React.FormEvent) {
    e.preventDefault();
    setSavingProf(true);
    try {
      const payload = {
        name: profName.trim(),
        description: profDesc.trim(),
        strategy: profStrategy,
        route_ids: profRouteIds,
        capabilities: profCaps,
        languages: profLangs,
        strict: profStrict,
        enabled: profEnabled,
      };
      if (editingProf) {
        await api.updateProfile(editingProf.id, payload);
        onToast(`Updated routing profile "${payload.name}"`);
      } else {
        await api.createProfile(payload);
        onToast(`Created routing profile "${payload.name}"`);
      }
      setProfModalOpen(false);
      await onRefresh();
    } catch (err: any) {
      onToast(err.message || 'Failed to save routing profile');
    } finally {
      setSavingProf(false);
    }
  }

  async function deleteProfile(p: RoutingProfile) {
    if (!confirm(`Delete routing profile "${p.name}"?`)) return;
    try {
      await api.deleteProfile(p.id);
      await onRefresh();
      onToast(`Deleted profile "${p.name}"`);
    } catch (err: any) {
      onToast(err.message || 'Failed to delete profile');
    }
  }

  const selectedProv = providers.find((p) => p.id === rProviderId);
  const selectedPreset = presets.find((pr) => pr.type === selectedProv?.type);
  const taskPresets = capabilityPresets.filter((p) => p.category !== 'language');
  const languagePresets = capabilityPresets.filter((p) => p.category === 'language');
  const usedCapabilities = Array.from(new Set(routes.flatMap((rt) => rt.capabilities || [])));
  const filteredRoutes =
    capFilter === 'all'
      ? routes
      : capFilter === 'unclassified'
        ? routes.filter((rt) => !rt.capabilities || rt.capabilities.length === 0)
        : routes.filter((rt) => (rt.capabilities || []).includes(capFilter));

  function classificationBadgeClass(cap: string): string {
    if (cap === 'multilingual') return 'gr-badge gr-badge--ink';
    if (isLanguageClassification(cap, capabilityPresets)) return 'gr-badge gr-badge--outline';
    return 'gr-badge gr-badge--red';
  }

  return (
    <div className="gr-stack" style={{ gap: 22 }}>
      {/* Quick Add Presets */}
      <section className="gr-card">
        <div className="gr-card__head">
          <div>
            <h2 className="gr-h3">Quick-Add AI Provider</h2>
            <p className="gr-caption">
              Connect OpenAI (ChatGPT), Google Gemini, Anthropic Claude, OpenRouter, Ollama, NVIDIA NIM, or any custom OpenAI-compatible server.
            </p>
          </div>
          <button type="button" className="gr-btn gr-btn--primary gr-btn--pill" onClick={() => openNewProvider()}>
            <Icon name="plus" /> New Provider
          </button>
        </div>
        <div className="gr-quick">
          {presets.map((pr) => (
            <button
              key={pr.type}
              type="button"
              className="gr-quick__item"
              onClick={() => openNewProvider(pr)}
            >
              <span className="gr-well">
                <Icon name="globe" />
              </span>
              <span>{pr.label}</span>
            </button>
          ))}
        </div>
      </section>

      {/* Configured Providers */}
      <section className="gr-card">
        <div className="gr-card__head">
          <h2 className="gr-h3">Configured Providers ({providers.length})</h2>
        </div>
        {providers.length === 0 ? (
          <p className="gr-muted">No providers configured yet. Click any preset above to add one.</p>
        ) : (
          <div className="gr-tablewrap">
            <table className="gr-table">
              <thead>
                <tr>
                  <th>Provider</th>
                  <th>Type</th>
                  <th>Base URL</th>
                  <th>API Key</th>
                  <th>Status</th>
                  <th style={{ textAlign: 'right' }}>Actions</th>
                </tr>
              </thead>
              <tbody>
                {providers.map((p) => (
                  <tr key={p.id}>
                    <td className="is-strong">{p.name}</td>
                    <td>
                      <span className="gr-badge gr-badge--neutral">{p.type}</span>
                    </td>
                    <td>
                      <span className="gr-code">{p.base_url}</span>
                    </td>
                    <td>
                      {p.has_api_key ? (
                        <span className="gr-mono" style={{ fontSize: 12 }}>{p.api_key_masked}</span>
                      ) : (
                        <span className="gr-caption">No key (local)</span>
                      )}
                    </td>
                    <td>
                      <span className={`gr-badge ${p.enabled ? 'gr-badge--success' : 'gr-badge--neutral'}`}>
                        {p.enabled ? 'Enabled' : 'Disabled'}
                      </span>
                    </td>
                    <td style={{ textAlign: 'right' }}>
                      <div className="gr-row" style={{ justifyContent: 'flex-end', gap: 6 }}>
                        <button
                          type="button"
                          className="gr-btn gr-btn--soft gr-btn--sm"
                          onClick={() => openNewRoute(p.id)}
                        >
                          <Icon name="plus" /> Add Model
                        </button>
                        <button
                          type="button"
                          className="gr-iconbtn gr-iconbtn--outline gr-iconbtn--sm"
                          onClick={() => openEditProvider(p)}
                          title="Edit provider"
                        >
                          <Icon name="edit" />
                        </button>
                        <button
                          type="button"
                          className="gr-iconbtn gr-iconbtn--outline gr-iconbtn--sm"
                          onClick={() => deleteProvider(p)}
                          title="Delete provider"
                        >
                          <Icon name="trash" />
                        </button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

      {/* Models in Fallback Queue */}
      <section className="gr-card">
        <div className="gr-card__head">
          <div>
            <h2 className="gr-h3">Fallback Models ({routes.length})</h2>
            <p className="gr-caption">Add as many models as needed across any providers. Lower priority number runs first.</p>
          </div>
          <button
            type="button"
            className="gr-btn gr-btn--primary gr-btn--pill"
            disabled={providers.length === 0}
            onClick={() => openNewRoute()}
          >
            <Icon name="plus" /> Add Model to Queue
          </button>
        </div>

        {routes.length === 0 ? (
          <p className="gr-muted">Add a provider first, then attach models to build your fallback order.</p>
        ) : (
          <>
            {usedCapabilities.length > 0 && (
              <div className="gr-row" style={{ gap: 6, marginBottom: 14, flexWrap: 'wrap' }}>
                <span className="gr-caption" style={{ marginRight: 4 }}>Filter by classification:</span>
                <button
                  type="button"
                  className={`gr-btn gr-btn--sm gr-btn--pill ${capFilter === 'all' ? 'gr-btn--ink' : 'gr-btn--secondary'}`}
                  style={{ height: 28, padding: '0 12px', fontSize: 12 }}
                  onClick={() => setCapFilter('all')}
                >
                  All ({routes.length})
                </button>
                {usedCapabilities.map((c) => (
                  <button
                    key={c}
                    type="button"
                    className={`gr-btn gr-btn--sm gr-btn--pill ${capFilter === c ? 'gr-btn--primary' : 'gr-btn--secondary'}`}
                    style={{ height: 28, padding: '0 12px', fontSize: 12 }}
                    onClick={() => setCapFilter(c)}
                  >
                    {formatCapabilityLabel(c, capabilityPresets)}
                  </button>
                ))}
                {routes.some((rt) => !rt.capabilities || rt.capabilities.length === 0) && (
                  <button
                    type="button"
                    className={`gr-btn gr-btn--sm gr-btn--pill ${capFilter === 'unclassified' ? 'gr-btn--ink' : 'gr-btn--secondary'}`}
                    style={{ height: 28, padding: '0 12px', fontSize: 12 }}
                    onClick={() => setCapFilter('unclassified')}
                  >
                    Unclassified
                  </button>
                )}
              </div>
            )}
            <div className="gr-tablewrap">
              <table className="gr-table">
                <thead>
                  <tr>
                    <th>Priority</th>
                    <th>Model</th>
                    <th>Classifications</th>
                    <th>Provider</th>
                    <th>Pricing (/1M)</th>
                    <th>Health</th>
                    <th>Avg Latency</th>
                    <th style={{ textAlign: 'right' }}>Actions</th>
                  </tr>
                </thead>
                <tbody>
                  {filteredRoutes.map((rt) => (
                    <tr key={rt.id}>
                      <td className="is-strong">#{rt.priority}</td>
                      <td>
                        <div className="is-strong">{rt.display_name || rt.model_name}</div>
                        <div className="gr-caption gr-mono">{rt.model_name}</div>
                      </td>
                      <td>
                        {rt.capabilities && rt.capabilities.length > 0 ? (
                          <div className="gr-row" style={{ gap: 4, flexWrap: 'wrap' }}>
                            {rt.capabilities.map((cap) => (
                              <span key={cap} className={classificationBadgeClass(cap)}>
                                {formatCapabilityLabel(cap, capabilityPresets)}
                              </span>
                            ))}
                          </div>
                        ) : (
                          <span className="gr-caption">Unclassified</span>
                        )}
                      </td>
                      <td>
                        {rt.provider_name} <span className="gr-caption">({rt.provider_type})</span>
                      </td>
                      <td className="gr-caption gr-mono">
                        {rt.input_cost_per_1m > 0 || rt.output_cost_per_1m > 0
                          ? `$${rt.input_cost_per_1m} / $${rt.output_cost_per_1m}`
                          : 'Free / Unset'}
                      </td>
                    <td>
                      {!rt.enabled ? (
                        <span className="gr-badge gr-badge--neutral">Disabled</span>
                      ) : rt.is_cooling_down ? (
                        <span className="gr-badge gr-badge--ink">
                          Cooldown ({rt.cooldown_remaining_sec || 1}s)
                        </span>
                      ) : rt.status === 'failed' ? (
                        <span className="gr-badge gr-badge--red">Failed</span>
                      ) : (
                        <span className="gr-badge gr-badge--success">Healthy</span>
                      )}
                    </td>
                    <td>
                      {rt.avg_latency_ms > 0 ? `${rt.avg_latency_ms} ms` : '—'}
                      {rt.speed_rank > 0 && (
                        <div className="gr-caption" style={{ marginTop: 2 }}>
                          Speed #{rt.speed_rank} ({rt.speed_latency_ms} ms)
                        </div>
                      )}
                    </td>
                    <td style={{ textAlign: 'right' }}>
                      <div className="gr-row" style={{ justifyContent: 'flex-end', gap: 6 }}>
                        <button
                          type="button"
                          className="gr-iconbtn gr-iconbtn--outline gr-iconbtn--sm"
                          onClick={() => openEditRoute(rt)}
                        >
                          <Icon name="edit" />
                        </button>
                        <button
                          type="button"
                          className="gr-iconbtn gr-iconbtn--outline gr-iconbtn--sm"
                          onClick={() => deleteRoute(rt)}
                        >
                          <Icon name="trash" />
                        </button>
                      </div>
                    </td>
                  </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </>
        )}
      </section>

      {/* Virtual Model Aliases & Routing Profiles */}
      <section className="gr-card">
        <div className="gr-card__head">
          <div>
            <h2 className="gr-h3">Virtual Model Aliases & Routing Profiles</h2>
            <p className="gr-caption">
              Built-in aliases: <span className="gr-code">router-auto</span>, <span className="gr-code">router-fastest</span>,{' '}
              <span className="gr-code">router-cheapest</span> · Or define custom model names (e.g.{' '}
              <span className="gr-code">coding-pro</span>, <span className="gr-code">support-bot</span>) with their own route subset, strategy, and capabilities.
            </p>
          </div>
          <button
            type="button"
            className="gr-btn gr-btn--primary gr-btn--pill"
            disabled={routes.length === 0}
            onClick={openNewProfile}
          >
            <Icon name="plus" /> New Profile
          </button>
        </div>

        {profiles.length === 0 ? (
          <p className="gr-muted">
            No custom routing profiles configured yet. Clients can already request specific model IDs directly (e.g.{' '}
            <span className="gr-code">gpt-4o</span>) or built-in aliases (<span className="gr-code">router-fastest</span>,{' '}
            <span className="gr-code">router-cheapest</span>).
          </p>
        ) : (
          <div className="gr-tablewrap">
            <table className="gr-table">
              <thead>
                <tr>
                  <th>Model Alias</th>
                  <th>Strategy</th>
                  <th>Routes</th>
                  <th>Default Tags</th>
                  <th>Mode</th>
                  <th>Status</th>
                  <th style={{ textAlign: 'right' }}>Actions</th>
                </tr>
              </thead>
              <tbody>
                {profiles.map((p) => (
                  <tr key={p.id}>
                    <td>
                      <div className="gr-code is-strong">{p.name}</div>
                      {p.description && <div className="gr-caption">{p.description}</div>}
                    </td>
                    <td>
                      <span className="gr-badge gr-badge--ink">{p.strategy}</span>
                    </td>
                    <td className="gr-caption">
                      {p.route_ids && p.route_ids.length > 0
                        ? p.route_ids
                            .map((rid) => routes.find((r) => r.id === rid)?.model_name || `#${rid}`)
                            .join(' → ')
                        : 'All capable routes'}
                    </td>
                    <td>
                      {[...(p.capabilities || []), ...(p.languages || [])].length > 0 ? (
                        <div className="gr-row" style={{ gap: 4, flexWrap: 'wrap' }}>
                          {[...(p.capabilities || []), ...(p.languages || [])].map((t) => (
                            <span key={t} className="gr-badge gr-badge--neutral">
                              {formatCapabilityLabel(t, capabilityPresets)}
                            </span>
                          ))}
                        </div>
                      ) : (
                        <span className="gr-caption">None</span>
                      )}
                    </td>
                    <td>
                      <span className={`gr-badge ${p.strict ? 'gr-badge--red' : 'gr-badge--neutral'}`}>
                        {p.strict ? 'Strict' : 'Resilient'}
                      </span>
                    </td>
                    <td>
                      <span className={`gr-badge ${p.enabled ? 'gr-badge--success' : 'gr-badge--neutral'}`}>
                        {p.enabled ? 'Enabled' : 'Disabled'}
                      </span>
                    </td>
                    <td style={{ textAlign: 'right' }}>
                      <div className="gr-row" style={{ justifyContent: 'flex-end', gap: 6 }}>
                        <button
                          type="button"
                          className="gr-iconbtn gr-iconbtn--outline gr-iconbtn--sm"
                          onClick={() => openEditProfile(p)}
                        >
                          <Icon name="edit" />
                        </button>
                        <button
                          type="button"
                          className="gr-iconbtn gr-iconbtn--outline gr-iconbtn--sm"
                          onClick={() => deleteProfile(p)}
                        >
                          <Icon name="trash" />
                        </button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

      {/* Provider Modal */}
      <Modal
        open={provModalOpen}
        onClose={() => setProvModalOpen(false)}
        wide
        title={editingProv ? `Edit Provider · ${editingProv.name}` : 'Configure AI Provider'}
        subtitle="Credentials are stored locally in SQLite and never exposed back in plaintext."
        footer={
          <>
            <button type="button" className="gr-btn gr-btn--secondary" onClick={() => setProvModalOpen(false)}>
              Cancel
            </button>
            <button type="submit" form="prov-form" className="gr-btn gr-btn--primary" disabled={savingProv}>
              {savingProv ? <span className="gr-spin" /> : 'Save Provider'}
            </button>
          </>
        }
      >
        <form id="prov-form" className="gr-stack" style={{ gap: 14 }} onSubmit={saveProvider}>
          <div className="gr-field">
            <label>Provider Type</label>
            <select
              className="gr-select"
              value={pType}
              onChange={(e) => {
                const t = e.target.value;
                setPType(t);
                const pr = presets.find((x) => x.type === t);
                if (pr && !editingProv) {
                  setPBaseURL(pr.default_base_url);
                  if (!pName) setPName(pr.label);
                }
              }}
            >
              {presets.map((pr) => (
                <option key={pr.type} value={pr.type}>
                  {pr.label}
                </option>
              ))}
            </select>
          </div>

          <div className="gr-field">
            <label>Display Name</label>
            <input
              className="gr-input"
              placeholder="e.g., OpenAI Production"
              value={pName}
              onChange={(e) => setPName(e.target.value)}
              required
            />
          </div>

          <div className="gr-field">
            <label>Base URL</label>
            <input
              className="gr-input"
              placeholder="https://api.openai.com/v1"
              value={pBaseURL}
              onChange={(e) => setPBaseURL(e.target.value)}
              required
            />
          </div>

          <div className="gr-field">
            <label>
              API Key {editingProv?.has_api_key ? `(leave blank to keep ${editingProv.api_key_masked})` : ''}
            </label>
            <input
              className="gr-input"
              type="password"
              placeholder={pType === 'ollama' ? 'Optional for local Ollama' : 'sk-...'}
              value={pApiKey}
              onChange={(e) => setPApiKey(e.target.value)}
            />
          </div>

          <div className="gr-field">
            <label>Extra Headers (optional JSON)</label>
            <textarea
              className="gr-textarea gr-mono"
              style={{ minHeight: 72, fontSize: 12 }}
              placeholder='{"X-Custom-Header": "value"}'
              value={pHeadersText}
              onChange={(e) => setPHeadersText(e.target.value)}
            />
          </div>

          <label className="gr-switch">
            <input type="checkbox" checked={pEnabled} onChange={(e) => setPEnabled(e.target.checked)} />
            Provider enabled
          </label>
        </form>
      </Modal>

      {/* Route / Model Modal */}
      <Modal
        open={routeModalOpen}
        onClose={() => setRouteModalOpen(false)}
        wide
        title={editingRoute ? `Edit Model · ${editingRoute.model_name}` : 'Add Model to Fallback Queue'}
        subtitle="Specify the exact upstream model ID expected by the provider."
        footer={
          <>
            <button type="button" className="gr-btn gr-btn--secondary" onClick={() => setRouteModalOpen(false)}>
              Cancel
            </button>
            <button type="submit" form="route-form" className="gr-btn gr-btn--primary" disabled={savingRoute}>
              {savingRoute ? <span className="gr-spin" /> : 'Save Model'}
            </button>
          </>
        }
      >
        <form id="route-form" className="gr-stack" style={{ gap: 14 }} onSubmit={saveRoute}>
          <div className="gr-field">
            <label>Provider</label>
            <div className="gr-row" style={{ gap: 8, flexWrap: 'nowrap' }}>
              <select
                className="gr-select"
                style={{ flex: 1 }}
                value={rProviderId}
                onChange={(e) => {
                  const pid = Number(e.target.value);
                  setRProviderId(pid);
                  setRModelName('');
                  setRDisplayName('');
                  fetchModelsForProvider(pid, true);
                }}
                required
              >
                {providers.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name} ({p.type})
                  </option>
                ))}
              </select>
              <button
                type="button"
                className="gr-btn gr-btn--secondary"
                disabled={loadingModels || !rProviderId}
                onClick={() => fetchModelsForProvider(rProviderId, false)}
                title="Load available models from provider API"
              >
                {loadingModels ? <span className="gr-spin" /> : <Icon name="refresh" />} Load API Models
              </button>
            </div>
          </div>

          {modelsErr && (
            <div className="gr-alert gr-alert--info" style={{ padding: '10px 12px', fontSize: 12.5 }}>
              <Icon name="info" />
              <div>
                <b>Could not load live models from API</b>
                <span>{modelsErr} — you can still enter a model ID manually or use presets below.</span>
              </div>
            </div>
          )}

          {apiModels.length > 0 && (
            <div className="gr-field">
              <div className="gr-row" style={{ justifyContent: 'space-between' }}>
                <label>Available Models from API ({apiModels.length})</label>
                {apiModels.length > 8 && (
                  <input
                    className="gr-input"
                    style={{ height: 30, width: 180, fontSize: 12 }}
                    placeholder="Filter models..."
                    value={modelFilter}
                    onChange={(e) => setModelFilter(e.target.value)}
                  />
                )}
              </div>
              <select
                className="gr-select"
                value={apiModels.some((m) => m.id === rModelName) ? rModelName : ''}
                onChange={(e) => {
                  const val = e.target.value;
                  if (!val) return;
                  const found = apiModels.find((m) => m.id === val);
                  setRModelName(val);
                  if (!rDisplayName || apiModels.some((m) => m.display_name === rDisplayName || m.id === rDisplayName)) {
                    setRDisplayName(found?.display_name || val);
                  }
                }}
              >
                <option value="">Select from {apiModels.length} available models...</option>
                {apiModels
                  .filter((m) => {
                    if (!modelFilter.trim()) return true;
                    const q = modelFilter.toLowerCase();
                    return m.id.toLowerCase().includes(q) || (m.display_name || '').toLowerCase().includes(q);
                  })
                  .map((m) => (
                    <option key={m.id} value={m.id}>
                      {m.display_name && m.display_name !== m.id ? `${m.id} — ${m.display_name}` : m.id}
                    </option>
                  ))}
              </select>
            </div>
          )}

          <div className="gr-field">
            <label>Model ID</label>
            <input
              className="gr-input"
              placeholder="gpt-4o / gemini-2.5-flash / claude-3-5-sonnet-latest"
              value={rModelName}
              onChange={(e) => setRModelName(e.target.value)}
              required
            />
            {apiModels.length === 0 && !loadingModels && selectedPreset && selectedPreset.sample_models.length > 0 && (
              <div className="gr-row" style={{ gap: 6, marginTop: 6 }}>
                <span className="gr-caption">Presets:</span>
                {selectedPreset.sample_models.map((m) => (
                  <button
                    key={m}
                    type="button"
                    className="gr-badge gr-badge--red"
                    style={{ border: 0, cursor: 'pointer' }}
                    onClick={() => setRModelName(m)}
                  >
                    {m}
                  </button>
                ))}
              </div>
            )}
          </div>

          <div className="gr-field">
            <label>Display Label (optional)</label>
            <input
              className="gr-input"
              placeholder="e.g., Primary GPT-4o"
              value={rDisplayName}
              onChange={(e) => setRDisplayName(e.target.value)}
            />
          </div>

          <div className="gr-grid gr-form2">
            <div className="gr-field">
              <label>Fallback Priority Order (1 = highest)</label>
              <input
                className="gr-input"
                type="number"
                min={1}
                value={rPriority}
                onChange={(e) => setRPriority(Number(e.target.value))}
                required
              />
            </div>

            <div className="gr-field">
              <label>Fallback Timeout Override (sec)</label>
              <input
                className="gr-input"
                type="number"
                min={0}
                value={rTimeoutSec}
                onChange={(e) => setRTimeoutSec(Number(e.target.value))}
                placeholder="0 = global default"
              />
              <span className="gr-field__help">0 uses global router timeout</span>
            </div>
          </div>

          <div className="gr-grid gr-form2">
            <div className="gr-field">
              <label>Input Cost ($ per 1M tokens)</label>
              <input
                className="gr-input"
                type="number"
                min={0}
                step="0.001"
                value={rInputCost}
                onChange={(e) => setRInputCost(e.target.value)}
                placeholder="0.00"
              />
            </div>

            <div className="gr-field">
              <div className="gr-row" style={{ justifyContent: 'space-between' }}>
                <label>Output Cost ($ per 1M tokens)</label>
                <button
                  type="button"
                  className="gr-btn gr-btn--secondary gr-btn--sm"
                  style={{ height: 24, padding: '0 8px', fontSize: 11 }}
                  onClick={() => {
                    if (!applyPricingPresetForModel(rModelName, selectedProv?.type)) {
                      onToast('No built-in pricing preset matched this model ID');
                    }
                  }}
                >
                  Auto-fill rate
                </button>
              </div>
              <input
                className="gr-input"
                type="number"
                min={0}
                step="0.001"
                value={rOutputCost}
                onChange={(e) => setROutputCost(e.target.value)}
                placeholder="0.00"
              />
            </div>
          </div>

          <div className="gr-field">
            <label>Model Classifications / Capabilities</label>
            <div className="gr-row" style={{ gap: 6, flexWrap: 'wrap', marginTop: 4 }}>
              {taskPresets.map((preset) => {
                const active = rCapabilities.includes(preset.id);
                return (
                  <button
                    key={preset.id}
                    type="button"
                    className={`gr-btn gr-btn--sm gr-btn--pill ${active ? 'gr-btn--primary' : 'gr-btn--secondary'}`}
                    style={{ height: 30, padding: '0 12px', fontSize: 12 }}
                    title={preset.description}
                    onClick={() => toggleCapability(preset.id)}
                  >
                    {active && <Icon name="check" />} {preset.label}
                  </button>
                );
              })}
            </div>

            <label style={{ marginTop: 12 }}>Languages & Multi-lingual Support</label>
            <div className="gr-row" style={{ gap: 6, flexWrap: 'wrap', marginTop: 4 }}>
              {languagePresets.map((preset) => {
                const active = rCapabilities.includes(preset.id);
                const isMulti = preset.id === 'multilingual';
                return (
                  <button
                    key={preset.id}
                    type="button"
                    className={`gr-btn gr-btn--sm gr-btn--pill ${
                      active ? (isMulti ? 'gr-btn--ink' : 'gr-btn--primary') : 'gr-btn--secondary'
                    }`}
                    style={{ height: 28, padding: '0 11px', fontSize: 12 }}
                    title={preset.description}
                    onClick={() => toggleCapability(preset.id)}
                  >
                    {active && <Icon name="check" />} {preset.label}
                  </button>
                );
              })}
              {rCapabilities
                .filter((c) => !capabilityPresets.some((p) => p.id === c))
                .map((custom) => (
                  <button
                    key={custom}
                    type="button"
                    className="gr-btn gr-btn--sm gr-btn--pill gr-btn--ink"
                    style={{ height: 28, padding: '0 11px', fontSize: 12 }}
                    title="Click to remove custom tag"
                    onClick={() => toggleCapability(custom)}
                  >
                    {formatCapabilityLabel(custom, capabilityPresets)} ×
                  </button>
                ))}
            </div>

            <div className="gr-row" style={{ gap: 8, marginTop: 8, flexWrap: 'nowrap' }}>
              <input
                className="gr-input"
                style={{ flex: 1, height: 34, fontSize: 13 }}
                placeholder="Add custom classification or language (e.g., fast, math, swahili)..."
                value={customCapInput}
                onChange={(e) => setCustomCapInput(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') {
                    e.preventDefault();
                    addCustomCapability();
                  }
                }}
              />
              <button
                type="button"
                className="gr-btn gr-btn--secondary gr-btn--sm"
                style={{ height: 34 }}
                onClick={addCustomCapability}
              >
                Add Tag
              </button>
            </div>
            <span className="gr-field__help">
              Classify capabilities and languages (or <span className="gr-code">Multi-lingual</span> for any language) so requests with{' '}
              <span className="gr-code">capability</span> / <span className="gr-code">language</span> can auto-select it.
            </span>
          </div>

          <label className="gr-switch">
            <input type="checkbox" checked={rEnabled} onChange={(e) => setREnabled(e.target.checked)} />
            Route enabled
          </label>
        </form>
      </Modal>

      {/* Routing Profile Modal */}
      <Modal
        open={profModalOpen}
        onClose={() => setProfModalOpen(false)}
        wide
        title={editingProf ? `Edit Routing Profile · ${editingProf.name}` : 'Create Virtual Model Profile'}
        subtitle="Clients passing this alias as `model` use this profile's route pool, strategy, and default tags."
        footer={
          <>
            <button type="button" className="gr-btn gr-btn--secondary" onClick={() => setProfModalOpen(false)}>
              Cancel
            </button>
            <button type="submit" form="profile-form" className="gr-btn gr-btn--primary" disabled={savingProf}>
              {savingProf ? <span className="gr-spin" /> : 'Save Profile'}
            </button>
          </>
        }
      >
        <form id="profile-form" className="gr-stack" style={{ gap: 14 }} onSubmit={saveProfile}>
          <div className="gr-grid gr-form2">
            <div className="gr-field">
              <label>Model Alias Name</label>
              <input
                className="gr-input gr-mono"
                placeholder="e.g., coding-pro, support-bot"
                value={profName}
                onChange={(e) => setProfName(e.target.value)}
                required
              />
            </div>
            <div className="gr-field">
              <label>Routing Strategy</label>
              <select
                className="gr-select"
                value={profStrategy}
                onChange={(e) => setProfStrategy(e.target.value as 'priority' | 'fastest' | 'cheapest')}
              >
                <option value="priority">Priority / Listed Route Order</option>
                <option value="fastest">Fastest (Speed-Ranked)</option>
                <option value="cheapest">Cheapest (Lowest Token Cost)</option>
              </select>
            </div>
          </div>

          <div className="gr-field">
            <label>Description (optional)</label>
            <input
              className="gr-input"
              placeholder="e.g., High-accuracy coding agents with Claude + GPT-4o fallback"
              value={profDesc}
              onChange={(e) => setProfDesc(e.target.value)}
            />
          </div>

          <div className="gr-field">
            <label>Profile Route Pool (leave all unchecked to allow any capable route)</label>
            <div className="gr-row" style={{ gap: 6, flexWrap: 'wrap', marginTop: 4 }}>
              {routes.map((rt) => {
                const selected = profRouteIds.includes(rt.id);
                const orderIdx = profRouteIds.indexOf(rt.id);
                return (
                  <button
                    key={rt.id}
                    type="button"
                    className={`gr-btn gr-btn--sm gr-btn--pill ${selected ? 'gr-btn--primary' : 'gr-btn--secondary'}`}
                    style={{ height: 30, padding: '0 12px', fontSize: 12 }}
                    onClick={() => toggleProfRoute(rt.id)}
                  >
                    {selected ? `#${orderIdx + 1} · ` : ''}
                    {rt.provider_name} / {rt.model_name}
                  </button>
                );
              })}
            </div>
          </div>

          <div className="gr-field">
            <label>Default Required Capabilities</label>
            <div className="gr-row" style={{ gap: 6, flexWrap: 'wrap', marginTop: 4 }}>
              {taskPresets.map((preset) => {
                const active = profCaps.includes(preset.id);
                return (
                  <button
                    key={preset.id}
                    type="button"
                    className={`gr-btn gr-btn--sm gr-btn--pill ${active ? 'gr-btn--primary' : 'gr-btn--secondary'}`}
                    style={{ height: 28, padding: '0 11px', fontSize: 12 }}
                    onClick={() =>
                      setProfCaps((prev) =>
                        prev.includes(preset.id) ? prev.filter((c) => c !== preset.id) : [...prev, preset.id]
                      )
                    }
                  >
                    {active && <Icon name="check" />} {preset.label}
                  </button>
                );
              })}
            </div>
          </div>

          <div className="gr-field">
            <label>Default Required Languages (optional)</label>
            <div className="gr-row" style={{ gap: 6, flexWrap: 'wrap', marginTop: 4 }}>
              {languagePresets.slice(0, 12).map((preset) => {
                const active = profLangs.includes(preset.id);
                return (
                  <button
                    key={preset.id}
                    type="button"
                    className={`gr-btn gr-btn--sm gr-btn--pill ${active ? 'gr-btn--ink' : 'gr-btn--secondary'}`}
                    style={{ height: 26, padding: '0 10px', fontSize: 11.5 }}
                    onClick={() =>
                      setProfLangs((prev) =>
                        prev.includes(preset.id) ? prev.filter((l) => l !== preset.id) : [...prev, preset.id]
                      )
                    }
                  >
                    {active && <Icon name="check" />} {preset.label}
                  </button>
                );
              })}
            </div>
          </div>

          <div className="gr-row" style={{ gap: 18 }}>
            <label className="gr-switch">
              <input type="checkbox" checked={profStrict} onChange={(e) => setProfStrict(e.target.checked)} />
              Strict (do not fall back outside profile routes)
            </label>
            <label className="gr-switch">
              <input type="checkbox" checked={profEnabled} onChange={(e) => setProfEnabled(e.target.checked)} />
              Profile enabled
            </label>
          </div>
        </form>
      </Modal>
    </div>
  );
}
