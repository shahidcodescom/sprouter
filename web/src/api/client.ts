export interface User {
  id: number;
  name: string;
  email: string;
  role: string;
  created_at: string;
}

export interface Provider {
  id: number;
  name: string;
  type: string;
  base_url: string;
  api_key_masked: string;
  has_api_key: boolean;
  extra_headers: Record<string, string>;
  enabled: boolean;
  created_at: string;
  updated_at: string;
}

export interface ProviderPreset {
  type: string;
  label: string;
  default_base_url: string;
  requires_key: boolean;
  sample_models: string[];
}

export interface ProviderModelInfo {
  id: string;
  display_name?: string;
  owned_by?: string;
}

export interface CapabilityPreset {
  id: string;
  label: string;
  description: string;
  category?: 'capability' | 'language' | string;
}

export const DEFAULT_CAPABILITY_PRESETS: CapabilityPreset[] = [
  { id: 'text', label: 'Text', description: 'General text generation, chat, and Q&A', category: 'capability' },
  { id: 'vision', label: 'Vision', description: 'Image understanding and multimodal visual input', category: 'capability' },
  { id: 'decision', label: 'Decision', description: 'Complex decision making, planning, and evaluation', category: 'capability' },
  { id: 'tool_calling', label: 'Tools Calling', description: 'Function calling, MCP tools, and agentic workflows', category: 'capability' },
  { id: 'audio', label: 'Audio', description: 'Audio input/output, speech, and transcription', category: 'capability' },
  { id: 'pdf', label: 'PDF / Docs', description: 'PDF documents, file attachments, and document extraction', category: 'capability' },
  { id: 'video', label: 'Video', description: 'Video input understanding and temporal visual analysis', category: 'capability' },
  { id: 'code', label: 'Code', description: 'Code generation, refactoring, and debugging', category: 'capability' },
  { id: 'reasoning', label: 'Reasoning', description: 'Deep step-by-step reasoning and analysis', category: 'capability' },
  { id: 'structured_output', label: 'Structured JSON', description: 'Reliable JSON schema and structured extraction', category: 'capability' },

  { id: 'multilingual', label: 'Multi-lingual', description: 'Supports multiple languages, cross-lingual understanding, and translation', category: 'language' },
  { id: 'english', label: 'English', description: 'English language comprehension and generation', category: 'language' },
  { id: 'spanish', label: 'Spanish', description: 'Spanish language comprehension and generation', category: 'language' },
  { id: 'french', label: 'French', description: 'French language comprehension and generation', category: 'language' },
  { id: 'german', label: 'German', description: 'German language comprehension and generation', category: 'language' },
  { id: 'chinese', label: 'Chinese', description: 'Chinese (Simplified/Traditional) comprehension and generation', category: 'language' },
  { id: 'japanese', label: 'Japanese', description: 'Japanese language comprehension and generation', category: 'language' },
  { id: 'korean', label: 'Korean', description: 'Korean language comprehension and generation', category: 'language' },
  { id: 'arabic', label: 'Arabic', description: 'Arabic language comprehension and generation', category: 'language' },
  { id: 'hindi', label: 'Hindi', description: 'Hindi language comprehension and generation', category: 'language' },
  { id: 'portuguese', label: 'Portuguese', description: 'Portuguese language comprehension and generation', category: 'language' },
  { id: 'russian', label: 'Russian', description: 'Russian language comprehension and generation', category: 'language' },
  { id: 'italian', label: 'Italian', description: 'Italian language comprehension and generation', category: 'language' },
  { id: 'dutch', label: 'Dutch', description: 'Dutch language comprehension and generation', category: 'language' },
  { id: 'turkish', label: 'Turkish', description: 'Turkish language comprehension and generation', category: 'language' },
  { id: 'vietnamese', label: 'Vietnamese', description: 'Vietnamese language comprehension and generation', category: 'language' },
  { id: 'thai', label: 'Thai', description: 'Thai language comprehension and generation', category: 'language' },
  { id: 'indonesian', label: 'Indonesian', description: 'Indonesian language comprehension and generation', category: 'language' },
  { id: 'urdu', label: 'Urdu', description: 'Urdu language comprehension and generation', category: 'language' },
  { id: 'bengali', label: 'Bengali', description: 'Bengali language comprehension and generation', category: 'language' },
  { id: 'polish', label: 'Polish', description: 'Polish language comprehension and generation', category: 'language' },
  { id: 'ukrainian', label: 'Ukrainian', description: 'Ukrainian language comprehension and generation', category: 'language' },
  { id: 'persian', label: 'Persian', description: 'Persian / Farsi language comprehension and generation', category: 'language' },
];

const EXTRA_KNOWN_LANGUAGES = new Set([
  'greek', 'hebrew', 'swedish', 'norwegian', 'danish', 'finnish', 'czech',
  'romanian', 'hungarian', 'malay', 'tagalog', 'tamil', 'telugu', 'marathi',
  'gujarati', 'punjabi', 'swahili',
]);

export function isLanguageClassification(cap: string, presets: CapabilityPreset[] = DEFAULT_CAPABILITY_PRESETS): boolean {
  const found = presets.find((p) => p.id === cap);
  if (found) return found.category === 'language';
  return EXTRA_KNOWN_LANGUAGES.has(cap);
}

export function isSpecificLanguageClassification(cap: string, presets: CapabilityPreset[] = DEFAULT_CAPABILITY_PRESETS): boolean {
  if (cap === 'multilingual') return false;
  return isLanguageClassification(cap, presets);
}

export function routeSupportsFilter(
  routeCaps: string[] | undefined,
  selectedCap: string,
  selectedLang: string,
  presets: CapabilityPreset[] = DEFAULT_CAPABILITY_PRESETS
): boolean {
  const caps = routeCaps || [];
  const isMulti = caps.includes('multilingual');
  if (selectedCap && selectedCap !== 'auto') {
    if (!caps.includes(selectedCap)) {
      if (!(isSpecificLanguageClassification(selectedCap, presets) && isMulti)) {
        return false;
      }
    }
  }
  if (selectedLang && selectedLang !== 'auto') {
    if (!caps.includes(selectedLang)) {
      if (!(selectedLang !== 'multilingual' && isMulti)) {
        return false;
      }
    }
  }
  return true;
}

export function formatCapabilityLabel(cap: string, presets: CapabilityPreset[] = DEFAULT_CAPABILITY_PRESETS): string {
  const found = presets.find((p) => p.id === cap);
  if (found) return found.label;
  return cap.replace(/_/g, ' ').replace(/\b\w/g, (ch) => ch.toUpperCase());
}

export function normalizeCapabilityTag(raw: string): string {
  let norm = raw
    .trim()
    .toLowerCase()
    .replace(/[\s/:-]+/g, '_')
    .replace(/_+/g, '_')
    .replace(/^_+|_+$/g, '');
  const aliases: Record<string, string> = {
    tools: 'tool_calling',
    tool: 'tool_calling',
    tools_calling: 'tool_calling',
    tool_call: 'tool_calling',
    tools_call: 'tool_calling',
    function: 'tool_calling',
    functions: 'tool_calling',
    function_calling: 'tool_calling',
    decisions: 'decision',
    image: 'vision',
    images: 'vision',
    input_image: 'vision',
    image_url: 'vision',
    speech: 'audio',
    voice: 'audio',
    input_audio: 'audio',
    audio_url: 'audio',
    pdfs: 'pdf',
    document: 'pdf',
    documents: 'pdf',
    doc: 'pdf',
    docs: 'pdf',
    file: 'pdf',
    files: 'pdf',
    input_file: 'pdf',
    videos: 'video',
    video_url: 'video',
    input_video: 'video',
    texts: 'text',
    chat: 'text',
    coding: 'code',
    structured: 'structured_output',
    json: 'structured_output',
    json_mode: 'structured_output',
    multi_lingual: 'multilingual',
    multilang: 'multilingual',
    multi_lang: 'multilingual',
    polyglot: 'multilingual',
    all_languages: 'multilingual',
    cross_lingual: 'multilingual',
    en: 'english',
    eng: 'english',
    es: 'spanish',
    spa: 'spanish',
    fr: 'french',
    fra: 'french',
    de: 'german',
    deu: 'german',
    ger: 'german',
    zh: 'chinese',
    zho: 'chinese',
    mandarin: 'chinese',
    ja: 'japanese',
    jp: 'japanese',
    jpn: 'japanese',
    ko: 'korean',
    kr: 'korean',
    kor: 'korean',
    ar: 'arabic',
    ara: 'arabic',
    hi: 'hindi',
    hin: 'hindi',
    pt: 'portuguese',
    por: 'portuguese',
    ru: 'russian',
    rus: 'russian',
    ita: 'italian',
    nl: 'dutch',
    nld: 'dutch',
    tr: 'turkish',
    tur: 'turkish',
    vi: 'vietnamese',
    vie: 'vietnamese',
    th: 'thai',
    tha: 'thai',
    ind: 'indonesian',
    ur: 'urdu',
    urd: 'urdu',
    bn: 'bengali',
    ben: 'bengali',
    bangla: 'bengali',
    pl: 'polish',
    pol: 'polish',
    uk: 'ukrainian',
    ukr: 'ukrainian',
    fa: 'persian',
    fas: 'persian',
    farsi: 'persian',
  };
  if (aliases[norm]) return aliases[norm];
  if (norm.startsWith('lang_')) {
    const trimmed = norm.slice(5);
    return aliases[trimmed] || trimmed;
  }
  if (norm.startsWith('language_')) {
    const trimmed = norm.slice(9);
    return aliases[trimmed] || trimmed;
  }
  return norm;
}

export interface RouteItem {
  id: number;
  provider_id: number;
  provider_name: string;
  provider_type: string;
  provider_base_url?: string;
  provider_enabled: boolean;
  model_name: string;
  display_name: string;
  priority: number;
  timeout_sec: number;
  capabilities: string[];
  input_cost_per_1m: number;
  output_cost_per_1m: number;
  enabled: boolean;
  status: 'healthy' | 'failed';
  failure_count: number;
  consecutive_failures: number;
  last_error: string;
  last_raw_response: string;
  last_error_class?: string;
  failed_at: string | null;
  ignored_until: string | null;
  ignore_remaining_sec: number;
  is_ignored: boolean;
  cooldown_until?: string | null;
  cooldown_remaining_sec?: number;
  is_cooling_down?: boolean;
  alert_dismissed: boolean;
  last_checked_at: string | null;
  last_success_at: string | null;
  avg_latency_ms: number;
  speed_latency_ms: number;
  speed_rank: number;
  speed_checked_at: string | null;
  total_requests: number;
  total_failures: number;
  down_seconds: number;
  is_alerting: boolean;
}

export interface APIKeyItem {
  id: number;
  name: string;
  key_prefix: string;
  enabled: boolean;
  rpm_limit: number;
  tpm_limit: number;
  budget_limit_usd: number;
  budget_period: 'daily' | 'monthly' | 'total';
  spent_usd: number;
  budget_reset_at: string | null;
  total_prompt_tokens: number;
  total_completion_tokens: number;
  total_spent_usd: number;
  last_used_at: string | null;
  request_count: number;
  created_at: string;
}

export interface RouterSettings {
  routing_mode: 'priority' | 'pinned' | 'cheapest';
  pinned_route_id: number | null;
  auto_routing_enabled: boolean;
  speed_check_interval_sec: number;
  health_check_interval_sec: number;
  alert_threshold_sec: number;
  request_timeout_sec: number;
  log_retention_sec: number;
  streaming_enabled: boolean;
  auth_rate_limit_max: number;
  auth_rate_limit_window_sec: number;
  response_cache_enabled?: boolean;
  response_cache_ttl_sec?: number;
  global_budget_limit_usd: number;
  global_budget_period: 'daily' | 'monthly' | 'total';
  strict_model_routing: boolean;
  webhook_url: string;
  webhook_events: string[];
  updated_at: string;
}

export interface RoutingProfile {
  id: number;
  name: string;
  description: string;
  strategy: 'priority' | 'fastest' | 'cheapest';
  route_ids: number[];
  capabilities: string[];
  languages: string[];
  strict: boolean;
  enabled: boolean;
  created_at: string;
  updated_at: string;
}

export interface FallbackAttempt {
  route_id: number;
  provider_name: string;
  provider_type: string;
  model_name: string;
  success: boolean;
  status_code: number;
  latency_ms: number;
  error_class?: string;
  error?: string;
  raw_response?: string;
}

export interface RequestLog {
  id: number;
  api_key_id: number | null;
  requested_model: string;
  requested_capabilities?: string[];
  routed_route_id: number | null;
  provider_name: string;
  actual_model: string;
  status_code: number;
  success: boolean;
  attempts: number;
  fallback_chain: FallbackAttempt[];
  latency_ms: number;
  prompt_tokens: number;
  completion_tokens: number;
  cost_usd: number;
  saved_cost_usd: number;
  cache_hit: boolean;
  error_message: string;
  raw_response: string;
  created_at: string;
}

export interface HealthEvent {
  id: number;
  route_id: number;
  provider_name: string;
  model_name: string;
  event_type: 'failed' | 'recovered' | 'probe_failed' | 'rate_limited';
  message: string;
  raw_response: string;
  latency_ms: number;
  created_at: string;
}

export interface SpeedCheckItem {
  id: number;
  route_id: number;
  provider_name: string;
  model_name: string;
  latency_ms: number;
  rank: number;
  success: boolean;
  error_message: string;
  created_at: string;
}

export interface DashboardStats {
  total_requests: number;
  successful_requests: number;
  failed_requests: number;
  failovers_triggered: number;
  success_rate: number;
  avg_latency_ms: number;
  healthy_routes: number;
  failing_routes: number;
  disabled_routes: number;
  active_alerts: number;
  total_prompt_tokens: number;
  total_completion_tokens: number;
  total_cost_usd: number;
  period_cost_usd: number;
  saved_cost_usd: number;
}

export interface ModelPricingPreset {
  pattern: string;
  provider_type?: string;
  label: string;
  input_cost_per_1m: number;
  output_cost_per_1m: number;
}

export interface ModelCostBreakdown {
  route_id: number | null;
  provider_name: string;
  model_name: string;
  requests: number;
  prompt_tokens: number;
  completion_tokens: number;
  cost_usd: number;
  saved_cost_usd: number;
}

export interface KeyCostBreakdown {
  key_id: number;
  name: string;
  key_prefix: string;
  enabled: boolean;
  rpm_limit: number;
  tpm_limit: number;
  budget_limit_usd: number;
  budget_period: 'daily' | 'monthly' | 'total';
  spent_usd: number;
  total_spent_usd: number;
  total_prompt_tokens: number;
  total_completion_tokens: number;
  request_count: number;
}

export interface DailyCostPoint {
  date: string;
  requests: number;
  prompt_tokens: number;
  completion_tokens: number;
  cost_usd: number;
  saved_cost_usd: number;
}

export interface CostSummary {
  total_cost_usd: number;
  period_cost_usd: number;
  period: 'daily' | 'monthly' | 'total';
  global_budget_limit_usd: number;
  today_cost_usd: number;
  saved_cost_usd: number;
  total_prompt_tokens: number;
  total_completion_tokens: number;
  by_model: ModelCostBreakdown[];
  by_key: KeyCostBreakdown[];
  daily: DailyCostPoint[];
}

export interface RuntimeConfig {
  host: string;
  port: string;
  site_base_url: string;
  effective_base_url: string;
  secure_cookie: boolean;
  trust_proxy: boolean;
}

export interface DashboardData {
  stats: DashboardStats;
  routes: RouteItem[];
  providers: Provider[];
  settings: RouterSettings;
  alerts: RouteItem[];
  active_route: RouteItem | null;
  health_events: HealthEvent[];
  speed_checks?: SpeedCheckItem[];
  profiles?: RoutingProfile[];
  runtime_config?: RuntimeConfig;
}

export class ApiError extends Error {
  status: number;
  retryAfterSec?: number;
  constructor(message: string, status: number, retryAfterSec?: number) {
    super(message);
    this.status = status;
    this.retryAfterSec = retryAfterSec;
  }
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    credentials: 'include',
    headers: {
      'Content-Type': 'application/json',
      ...(init?.headers || {}),
    },
    ...init,
  });
  const text = await res.text();
  let data: any = {};
  try {
    data = text ? JSON.parse(text) : {};
  } catch {
    data = { error: text || res.statusText };
  }
  if (!res.ok) {
    const msg = data?.error?.message || data?.error || res.statusText;
    throw new ApiError(msg, res.status, data?.retry_after_sec);
  }
  return data as T;
}

export const api = {
  me: () => request<{ authenticated: boolean; needs_setup: boolean; user: User | null }>('/api/auth/me'),
  signup: (name: string, email: string, password: string) =>
    request<{ user: User }>('/api/auth/signup', { method: 'POST', body: JSON.stringify({ name, email, password }) }),
  login: (email: string, password: string) =>
    request<{ user: User }>('/api/auth/login', { method: 'POST', body: JSON.stringify({ email, password }) }),
  logout: () => request<{ ok: boolean }>('/api/auth/logout', { method: 'POST' }),

  dashboard: () => request<DashboardData>('/api/dashboard'),
  presets: () => request<{ presets: ProviderPreset[] }>('/api/providers/presets'),
  capabilities: () => request<{ capabilities: CapabilityPreset[] }>('/api/capabilities'),

  listProviders: () => request<{ providers: Provider[] }>('/api/providers'),
  createProvider: (payload: {
    name: string;
    type: string;
    base_url: string;
    api_key: string;
    extra_headers?: Record<string, string>;
    enabled: boolean;
  }) => request<{ provider: Provider }>('/api/providers', { method: 'POST', body: JSON.stringify(payload) }),
  updateProvider: (
    id: number,
    payload: {
      name: string;
      type: string;
      base_url: string;
      api_key?: string;
      extra_headers?: Record<string, string>;
      enabled: boolean;
    }
  ) => request<{ provider: Provider }>(`/api/providers/${id}`, { method: 'PUT', body: JSON.stringify(payload) }),
  deleteProvider: (id: number) => request<{ ok: boolean }>(`/api/providers/${id}`, { method: 'DELETE' }),
  listProviderModels: (id: number) =>
    request<{ provider_id: number; models: ProviderModelInfo[] }>(`/api/providers/${id}/models`),

  listRoutes: () => request<{ routes: RouteItem[] }>('/api/routes'),
  createRoute: (payload: {
    provider_id: number;
    model_name: string;
    display_name: string;
    priority: number;
    timeout_sec?: number;
    capabilities?: string[];
    input_cost_per_1m?: number;
    output_cost_per_1m?: number;
    enabled: boolean;
  }) => request<{ route: RouteItem }>('/api/routes', { method: 'POST', body: JSON.stringify(payload) }),
  updateRoute: (
    id: number,
    payload: {
      provider_id: number;
      model_name: string;
      display_name: string;
      priority: number;
      timeout_sec?: number;
      capabilities?: string[];
      input_cost_per_1m?: number;
      output_cost_per_1m?: number;
      enabled: boolean;
    }
  ) => request<{ route: RouteItem }>(`/api/routes/${id}`, { method: 'PUT', body: JSON.stringify(payload) }),
  deleteRoute: (id: number) => request<{ ok: boolean }>(`/api/routes/${id}`, { method: 'DELETE' }),
  reorderRoutes: (ordered_ids: number[]) =>
    request<{ routes: RouteItem[] }>('/api/routes/reorder', { method: 'POST', body: JSON.stringify({ ordered_ids }) }),
  probeRoute: (id: number) =>
    request<{ route: RouteItem; healthy: boolean; error: string }>(`/api/routes/${id}/probe`, { method: 'POST' }),
  probeFailed: () => request<{ probed: number; routes: RouteItem[] }>('/api/routes/probe-failed', { method: 'POST' }),
  runSpeedCheck: () =>
    request<{ checked: number; routes: RouteItem[]; speed_checks: SpeedCheckItem[] }>('/api/routes/speed-check', {
      method: 'POST',
    }),
  listSpeedChecks: () => request<{ speed_checks: SpeedCheckItem[] }>('/api/speed-checks'),
  pinRoute: (id: number, mode: 'pinned' | 'priority') =>
    request<{ settings: RouterSettings }>(`/api/routes/${id}/pin`, { method: 'POST', body: JSON.stringify({ mode }) }),
  dismissAlert: (id: number) =>
    request<{ ok: boolean }>(`/api/routes/${id}/dismiss-alert`, { method: 'POST' }),
  ignoreRoute: (id: number, duration_sec: number) =>
    request<{ route: RouteItem }>(`/api/routes/${id}/ignore`, {
      method: 'POST',
      body: JSON.stringify({ duration_sec }),
    }),

  listKeys: () => request<{ keys: APIKeyItem[] }>('/api/keys'),
  createKey: (payload: {
    name: string;
    rpm_limit?: number;
    tpm_limit?: number;
    budget_limit_usd?: number;
    budget_period?: 'daily' | 'monthly' | 'total';
  }) => request<{ key: APIKeyItem; secret_key: string }>('/api/keys', { method: 'POST', body: JSON.stringify(payload) }),
  updateKey: (
    id: number,
    payload: {
      name?: string;
      rpm_limit?: number;
      tpm_limit?: number;
      budget_limit_usd?: number;
      budget_period?: 'daily' | 'monthly' | 'total';
      reset_spend?: boolean;
    }
  ) => request<{ key: APIKeyItem }>(`/api/keys/${id}`, { method: 'PUT', body: JSON.stringify(payload) }),
  toggleKey: (id: number, enabled: boolean) =>
    request<{ ok: boolean }>(`/api/keys/${id}`, { method: 'PATCH', body: JSON.stringify({ enabled }) }),
  deleteKey: (id: number) => request<{ ok: boolean }>(`/api/keys/${id}`, { method: 'DELETE' }),

  listLogs: (limit = 100) => request<{ logs: RequestLog[] }>(`/api/logs?limit=${limit}`),
  clearLogs: () => request<{ deleted_events: number; deleted_logs: number }>('/api/logs/clear', { method: 'POST' }),
  listHealthEvents: () => request<{ events: HealthEvent[] }>('/api/health-events'),
  getCosts: (days = 14) => request<{ summary: CostSummary }>(`/api/costs?days=${days}`),
  pricingPresets: () => request<{ presets: ModelPricingPreset[] }>('/api/pricing/presets'),
  listProfiles: () => request<{ profiles: RoutingProfile[] }>('/api/profiles'),
  createProfile: (payload: {
    name: string;
    description?: string;
    strategy: 'priority' | 'fastest' | 'cheapest';
    route_ids: number[];
    capabilities: string[];
    languages: string[];
    strict: boolean;
    enabled: boolean;
  }) => request<{ profile: RoutingProfile }>('/api/profiles', { method: 'POST', body: JSON.stringify(payload) }),
  updateProfile: (
    id: number,
    payload: {
      name: string;
      description?: string;
      strategy: 'priority' | 'fastest' | 'cheapest';
      route_ids: number[];
      capabilities: string[];
      languages: string[];
      strict: boolean;
      enabled: boolean;
    }
  ) => request<{ profile: RoutingProfile }>(`/api/profiles/${id}`, { method: 'PUT', body: JSON.stringify(payload) }),
  deleteProfile: (id: number) => request<{ ok: boolean }>(`/api/profiles/${id}`, { method: 'DELETE' }),
  getSettings: () => request<{ settings: RouterSettings }>('/api/settings'),
  updateSettings: (settings: Partial<RouterSettings>) =>
    request<{ settings: RouterSettings }>('/api/settings', { method: 'PUT', body: JSON.stringify(settings) }),
  testWebhook: (webhook_url?: string) =>
    request<{ ok: boolean }>('/api/settings/test-webhook', {
      method: 'POST',
      body: JSON.stringify({ webhook_url: webhook_url || '' }),
    }),
};
