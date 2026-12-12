import React, { useEffect, useRef, useState } from 'react';
import { flushSync } from 'react-dom';
import ReactMarkdown from 'react-markdown';
import remarkGfm from 'remark-gfm';
import {
  api,
  DEFAULT_CAPABILITY_PRESETS,
  formatCapabilityLabel,
  isLanguageClassification,
  routeSupportsFilter,
  RouteItem,
  RouterSettings,
} from '../api/client';
import { Icon } from '../components/Icons';

type MediaAttachmentKind = 'image' | 'audio' | 'pdf' | 'video';

interface MediaAttachment {
  id: string;
  kind: MediaAttachmentKind;
  name: string;
  mimeType: string;
  sizeBytes: number;
  dataUrl: string;
  base64: string;
  audioFormat?: string;
}

interface ChatMsg {
  role: 'user' | 'assistant';
  content: string;
  attachments?: MediaAttachment[];
  reasoning?: string;
  meta?: string;
  streaming?: boolean;
}

function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

function classifyFileKind(file: File): MediaAttachmentKind | null {
  const mime = (file.type || '').toLowerCase();
  const name = file.name.toLowerCase();
  if (mime.startsWith('image/') || /\.(png|jpe?g|gif|webp|bmp|svg)$/.test(name)) return 'image';
  if (mime.startsWith('audio/') || /\.(mp3|wav|ogg|oga|m4a|flac|aac|webm|opus)$/.test(name)) return 'audio';
  if (mime === 'application/pdf' || name.endsWith('.pdf')) return 'pdf';
  if (mime.startsWith('video/') || /\.(mp4|mov|webm|mkv|avi|m4v)$/.test(name)) return 'video';
  return null;
}

function inferAudioFormat(file: File, mime: string): string {
  const m = mime.toLowerCase();
  if (m.includes('wav')) return 'wav';
  if (m.includes('ogg')) return 'ogg';
  if (m.includes('flac')) return 'flac';
  if (m.includes('aac')) return 'aac';
  if (m.includes('webm')) return 'webm';
  if (m.includes('mp4') || m.includes('m4a')) return 'm4a';
  if (m.includes('mpeg') || m.includes('mp3')) return 'mp3';
  const ext = file.name.split('.').pop()?.toLowerCase();
  return ext || 'mp3';
}

function buildOpenAIContentParts(text: string, attachments?: MediaAttachment[]): string | any[] {
  if (!attachments || attachments.length === 0) {
    return text;
  }
  const parts: any[] = [];
  if (text.trim()) {
    parts.push({ type: 'text', text });
  }
  for (const att of attachments) {
    if (att.kind === 'image') {
      parts.push({ type: 'image_url', image_url: { url: att.dataUrl } });
    } else if (att.kind === 'audio') {
      parts.push({
        type: 'input_audio',
        input_audio: { data: att.base64, format: att.audioFormat || 'mp3' },
      });
    } else if (att.kind === 'pdf') {
      parts.push({
        type: 'file',
        file: { filename: att.name, file_data: att.dataUrl },
      });
    } else if (att.kind === 'video') {
      parts.push({ type: 'video_url', video_url: { url: att.dataUrl } });
    }
  }
  return parts;
}

export function PlaygroundPage({
  activeRoute,
  routes,
  settings,
  onAfterRun,
  onToast,
}: {
  activeRoute: RouteItem | null;
  routes: RouteItem[];
  settings: RouterSettings;
  onAfterRun: () => Promise<void>;
  onToast: (msg: string) => void;
}) {
  const [selectedRouteId, setSelectedRouteId] = useState<number | 'auto'>('auto');
  const [selectedCapability, setSelectedCapability] = useState<string>('');
  const [selectedLanguage, setSelectedLanguage] = useState<string>('');
  const [pinning, setPinning] = useState(false);
  const [systemPrompt, setSystemPrompt] = useState('You are a concise, helpful assistant.');
  const [input, setInput] = useState('');
  const [attachments, setAttachments] = useState<MediaAttachment[]>([]);
  const [stream, setStream] = useState(true);
  const [temperature, setTemperature] = useState(0.7);
  const [messages, setMessages] = useState<ChatMsg[]>([]);
  const [sending, setSending] = useState(false);

  const chatBoxRef = useRef<HTMLDivElement | null>(null);
  const abortRef = useRef<AbortController | null>(null);
  const fileInputRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    const el = chatBoxRef.current;
    if (el) {
      el.scrollTop = el.scrollHeight;
    }
  }, [messages]);

  function stopStream() {
    abortRef.current?.abort();
  }

  async function handleFilesSelected(fileList: FileList | null) {
    if (!fileList || fileList.length === 0) return;
    const files = Array.from(fileList);
    const maxTotalBytes = 32 * 1024 * 1024;
    let runningSize = attachments.reduce((sum, a) => sum + a.sizeBytes, 0);
    const nextAttachments: MediaAttachment[] = [];

    for (const file of files) {
      const kind = classifyFileKind(file);
      if (!kind) {
        onToast(`Unsupported file type: ${file.name} (supported: image, audio, PDF, video)`);
        continue;
      }
      if (runningSize + file.size > maxTotalBytes) {
        onToast('Total attachments exceed 32 MB limit');
        break;
      }
      runningSize += file.size;
      const dataUrl = await new Promise<string>((resolve, reject) => {
        const reader = new FileReader();
        reader.onload = () => resolve(String(reader.result || ''));
        reader.onerror = () => reject(new Error(`Failed to read ${file.name}`));
        reader.readAsDataURL(file);
      });
      const commaIdx = dataUrl.indexOf(',');
      const base64 = commaIdx >= 0 ? dataUrl.slice(commaIdx + 1) : '';
      const mimeType =
        file.type ||
        (kind === 'pdf'
          ? 'application/pdf'
          : kind === 'image'
            ? 'image/png'
            : kind === 'audio'
              ? 'audio/mpeg'
              : 'video/mp4');
      nextAttachments.push({
        id: `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`,
        kind,
        name: file.name,
        mimeType,
        sizeBytes: file.size,
        dataUrl,
        base64,
        audioFormat: kind === 'audio' ? inferAudioFormat(file, mimeType) : undefined,
      });
    }
    if (nextAttachments.length > 0) {
      setAttachments((prev) => [...prev, ...nextAttachments]);
    }
    if (fileInputRef.current) {
      fileInputRef.current.value = '';
    }
  }

  const selectedRoute =
    selectedRouteId === 'auto' ? null : routes.find((r) => r.id === selectedRouteId) || null;
  const availableCapabilities = Array.from(
    new Set([
      ...DEFAULT_CAPABILITY_PRESETS.filter((p) => p.category !== 'language').map((p) => p.id),
      ...routes.flatMap((rt) => (rt.capabilities || []).filter((c) => !isLanguageClassification(c) && c !== 'multilingual')),
    ])
  );
  const availableLanguages = Array.from(
    new Set([
      ...DEFAULT_CAPABILITY_PRESETS.filter((p) => p.category === 'language').map((p) => p.id),
      ...routes.flatMap((rt) => (rt.capabilities || []).filter((c) => isLanguageClassification(c))),
    ])
  );
  const sortedRoutes =
    settings.auto_routing_enabled && settings.routing_mode !== 'pinned'
      ? [...routes].sort((a, b) => {
          const aRanked = a.speed_rank > 0;
          const bRanked = b.speed_rank > 0;
          if (aRanked !== bRanked) return aRanked ? -1 : 1;
          if (aRanked && bRanked) {
            if (a.speed_rank !== b.speed_rank) return a.speed_rank - b.speed_rank;
            if (a.speed_latency_ms !== b.speed_latency_ms) return a.speed_latency_ms - b.speed_latency_ms;
          }
          return a.priority - b.priority;
        })
      : routes;
  const hasExplicitCapFilter = Boolean(selectedCapability && selectedCapability !== 'auto');
  const hasExplicitLangFilter = Boolean(selectedLanguage && selectedLanguage !== 'auto');
  const matchingAutoRoute =
    selectedRouteId === 'auto' && (hasExplicitCapFilter || hasExplicitLangFilter)
      ? sortedRoutes.find(
          (r) =>
            r.enabled &&
            r.provider_enabled &&
            r.status !== 'failed' &&
            !r.is_ignored &&
            routeSupportsFilter(r.capabilities, selectedCapability, selectedLanguage)
        ) ||
        sortedRoutes.find(
          (r) =>
            r.enabled &&
            r.provider_enabled &&
            routeSupportsFilter(r.capabilities, selectedCapability, selectedLanguage)
        ) ||
        null
      : activeRoute;

  async function pinSelectedRoute() {
    if (!selectedRoute) return;
    setPinning(true);
    try {
      const isPinned = settings.routing_mode === 'pinned' && settings.pinned_route_id === selectedRoute.id;
      await api.pinRoute(selectedRoute.id, isPinned ? 'priority' : 'pinned');
      await onAfterRun();
      onToast(
        isPinned
          ? 'Switched router back to Priority Fallback mode'
          : `Pinned ${selectedRoute.model_name} as active primary model`
      );
    } catch (err: any) {
      onToast(err.message || 'Failed to switch primary model');
    } finally {
      setPinning(false);
    }
  }

  async function send(e: React.FormEvent) {
    e.preventDefault();
    const prompt = input.trim();
    const activeAttachments = [...attachments];
    if ((!prompt && activeAttachments.length === 0) || sending) return;

    const controller = new AbortController();
    abortRef.current = controller;

    const nextMsgs: ChatMsg[] = [
      ...messages,
      {
        role: 'user',
        content: prompt,
        attachments: activeAttachments.length > 0 ? activeAttachments : undefined,
      },
    ];
    setMessages([
      ...nextMsgs,
      {
        role: 'assistant',
        content: '',
        reasoning: '',
        streaming: stream,
        meta: stream ? 'Connecting to active model...' : 'Waiting for response...',
      },
    ]);
    setInput('');
    setAttachments([]);
    setSending(true);

    const payloadMessages = [
      ...(systemPrompt.trim() ? [{ role: 'system', content: systemPrompt.trim() }] : []),
      ...nextMsgs.map((m) => ({
        role: m.role,
        content: buildOpenAIContentParts(m.content, m.attachments),
      })),
    ];

    const t0 = performance.now();
    try {
      const res = await fetch('/api/playground/chat', {
        method: 'POST',
        credentials: 'include',
        signal: controller.signal,
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          model: selectedRoute ? selectedRoute.model_name : 'router-auto',
          route_id: selectedRoute ? selectedRoute.id : undefined,
          capability: !selectedRoute && selectedCapability ? selectedCapability : undefined,
          language: !selectedRoute && selectedLanguage ? selectedLanguage : undefined,
          messages: payloadMessages,
          stream,
          temperature,
        }),
      });

      const providerHdr = res.headers.get('X-Router-Provider') || '';
      const modelHdr = res.headers.get('X-Router-Model') || '';
      const attemptsHdr = res.headers.get('X-Router-Attempts') || '1';
      const capsHdr = res.headers.get('X-Router-Capabilities') || '';
      const contentType = res.headers.get('Content-Type') || '';

      if (!res.ok) {
        const errData = await res.json().catch(() => ({}));
        const msg = errData?.error?.message || errData?.error || res.statusText;
        setMessages((prev) => {
          const copy = [...prev];
          copy[copy.length - 1] = {
            role: 'assistant',
            content: `Error: ${msg}`,
            meta: 'All candidate routes failed',
            streaming: false,
          };
          return copy;
        });
        onToast(msg);
        await onAfterRun();
        return;
      }

      if (stream && res.body && contentType.includes('text/event-stream')) {
        const reader = res.body.getReader();
        const decoder = new TextDecoder();
        let buffer = '';
        let acc = '';
        let accReasoning = '';

        const updateStreamMsg = (doneStreaming: boolean, elapsedMs?: number) => {
          const capNote = capsHdr ? ` · [${capsHdr}]` : '';
          const routeLabel = providerHdr && modelHdr ? `${providerHdr} / ${modelHdr} · ${attemptsHdr} attempt(s)${capNote}` : 'Router';
          const meta = doneStreaming
            ? `${routeLabel} · ${elapsedMs ?? 0} ms · SSE streamed`
            : `${routeLabel} · streaming...`;
          flushSync(() => {
            setMessages((prev) => {
              const copy = [...prev];
              copy[copy.length - 1] = {
                role: 'assistant',
                content: doneStreaming ? acc || (accReasoning ? '' : '(empty response)') : acc,
                reasoning: accReasoning,
                meta,
                streaming: !doneStreaming,
              };
              return copy;
            });
          });
        };

        // Show active route info immediately once headers arrive
        updateStreamMsg(false);

        const processLine = (rawLine: string) => {
          const line = rawLine.trim();
          if (!line.startsWith('data:')) return;
          const data = line.slice(5).trim();
          if (!data || data === '[DONE]') return;
          try {
            const parsed = JSON.parse(data);
            const deltaObj = parsed?.choices?.[0]?.delta;
            if (!deltaObj) return;
            const textDelta = typeof deltaObj.content === 'string' ? deltaObj.content : '';
            const reasonDelta =
              typeof deltaObj.reasoning_content === 'string'
                ? deltaObj.reasoning_content
                : typeof deltaObj.reasoning === 'string'
                  ? deltaObj.reasoning
                  : '';
            if (textDelta || reasonDelta) {
              acc += textDelta;
              accReasoning += reasonDelta;
              updateStreamMsg(false);
            }
          } catch {
            // ignore partial/non-JSON SSE lines
          }
        };

        while (true) {
          const { done, value } = await reader.read();
          if (done) break;
          buffer += decoder.decode(value, { stream: true });
          const lines = buffer.split('\n');
          buffer = lines.pop() || '';
          for (const rawLine of lines) {
            processLine(rawLine);
          }
        }
        // Flush any remaining decoder/line buffer at EOF
        buffer += decoder.decode();
        if (buffer.trim()) {
          for (const rawLine of buffer.split('\n')) {
            processLine(rawLine);
          }
        }

        const elapsed = Math.round(performance.now() - t0);
        updateStreamMsg(true, elapsed);
      } else {
        const data = await res.json();
        const content = data?.choices?.[0]?.message?.content || '';
        const elapsed = Math.round(performance.now() - t0);
        setMessages((prev) => {
          const copy = [...prev];
          const capNote = capsHdr ? ` · [${capsHdr}]` : '';
          copy[copy.length - 1] = {
            role: 'assistant',
            content: content || '(empty response)',
            meta: `${providerHdr} / ${modelHdr} · ${attemptsHdr} attempt(s)${capNote} · ${elapsed} ms`,
            streaming: false,
          };
          return copy;
        });
      }

      await onAfterRun();
    } catch (err: any) {
      if (err?.name === 'AbortError') {
        setMessages((prev) => {
          const copy = [...prev];
          const last = copy[copy.length - 1];
          if (last) {
            copy[copy.length - 1] = {
              ...last,
              streaming: false,
              meta: (last.meta || '').replace('streaming...', 'stopped by user'),
            };
          }
          return copy;
        });
        onToast('Stream stopped');
      } else {
        onToast(err.message || 'Playground request failed');
      }
    } finally {
      abortRef.current = null;
      setSending(false);
    }
  }

  return (
    <div className="gr-stack" style={{ gap: 22 }}>
      <section className="gr-card">
        <div className="gr-card__head">
          <div>
            <h2 className="gr-h3">Live Router Playground</h2>
            <p className="gr-caption">
              Test streaming & fallback behavior or switch to any configured model directly.
              {selectedRoute
                ? ` Starting with ${selectedRoute.provider_name} / ${selectedRoute.model_name} (with automatic fallback).`
                : selectedCapability === 'auto' || selectedLanguage === 'auto'
                  ? ` Auto-detecting${selectedCapability === 'auto' ? ' capability' : ''}${selectedCapability === 'auto' && selectedLanguage === 'auto' ? ' & ' : ''}${selectedLanguage === 'auto' ? ' language' : ''} from your prompt.`
                  : matchingAutoRoute
                    ? ` Auto-routing first to ${matchingAutoRoute.provider_name} / ${matchingAutoRoute.model_name}${
                        hasExplicitCapFilter || hasExplicitLangFilter
                          ? ` (${[
                              hasExplicitCapFilter ? formatCapabilityLabel(selectedCapability) : '',
                              hasExplicitLangFilter ? formatCapabilityLabel(selectedLanguage) : '',
                            ]
                              .filter(Boolean)
                              .join(' · ')})`
                          : ''
                      }.`
                    : hasExplicitCapFilter || hasExplicitLangFilter
                      ? ` No enabled model currently classified for "${[
                          hasExplicitCapFilter ? formatCapabilityLabel(selectedCapability) : '',
                          hasExplicitLangFilter ? formatCapabilityLabel(selectedLanguage) : '',
                        ]
                          .filter(Boolean)
                          .join(' + ')}".`
                      : ''}
            </p>
          </div>
          <div className="gr-row" style={{ gap: 14 }}>
            <label className="gr-switch">
              <input type="checkbox" checked={stream} onChange={(e) => setStream(e.target.checked)} />
              Stream SSE
            </label>
            <button
              type="button"
              className="gr-btn gr-btn--secondary gr-btn--sm"
              disabled={sending}
              onClick={() => setMessages([])}
            >
              Clear Chat
            </button>
          </div>
        </div>

        <div className="gr-grid gr-cols-3" style={{ marginBottom: 16 }}>
          <div className="gr-field">
            <label>Model / Route</label>
            <div className="gr-row" style={{ gap: 8, flexWrap: 'nowrap' }}>
              <select
                className="gr-select"
                style={{ flex: 1 }}
                value={selectedRouteId}
                onChange={(e) => {
                  const v = e.target.value;
                  setSelectedRouteId(v === 'auto' ? 'auto' : Number(v));
                }}
              >
                <option value="auto">
                  Auto · Fallback Pipeline{matchingAutoRoute ? ` (${matchingAutoRoute.model_name})` : ''}
                </option>
                {routes.map((rt) => (
                  <option key={rt.id} value={rt.id}>
                    #{rt.priority} · {rt.provider_name} / {rt.display_name || rt.model_name}
                    {rt.capabilities?.length ? ` [${rt.capabilities.join(', ')}]` : ''}
                    {!rt.enabled || !rt.provider_enabled ? ' (disabled)' : rt.status === 'failed' ? ' (failed)' : ''}
                  </option>
                ))}
              </select>
              {selectedRouteId === 'auto' && (
                <>
                  <select
                    className="gr-select"
                    style={{ width: 155, flex: 'none' }}
                    value={selectedCapability}
                    onChange={(e) => setSelectedCapability(e.target.value)}
                    title="Optional capability / use-case filter for automatic model selection"
                  >
                    <option value="">Capability: Any</option>
                    <option value="auto">Cap: Auto-detect</option>
                    {availableCapabilities.map((c) => (
                      <option key={c} value={c}>
                        {formatCapabilityLabel(c)}
                      </option>
                    ))}
                  </select>
                  <select
                    className="gr-select"
                    style={{ width: 155, flex: 'none' }}
                    value={selectedLanguage}
                    onChange={(e) => setSelectedLanguage(e.target.value)}
                    title="Optional language or multi-lingual filter for automatic model selection"
                  >
                    <option value="">Language: Any</option>
                    <option value="auto">Lang: Auto-detect</option>
                    {availableLanguages.map((l) => (
                      <option key={l} value={l}>
                        {formatCapabilityLabel(l)}
                      </option>
                    ))}
                  </select>
                </>
              )}
              {selectedRoute && (
                <button
                  type="button"
                  className={`gr-btn gr-btn--sm ${
                    settings.routing_mode === 'pinned' && settings.pinned_route_id === selectedRoute.id
                      ? 'gr-btn--ink'
                      : 'gr-btn--secondary'
                  }`}
                  disabled={pinning || !selectedRoute.enabled || !selectedRoute.provider_enabled}
                  onClick={pinSelectedRoute}
                  title="Pin or unpin this model as the global active primary route"
                >
                  {settings.routing_mode === 'pinned' && settings.pinned_route_id === selectedRoute.id
                    ? 'Unpin'
                    : 'Set Primary'}
                </button>
              )}
            </div>
          </div>
          <div className="gr-field">
            <label>System Prompt</label>
            <input className="gr-input" value={systemPrompt} onChange={(e) => setSystemPrompt(e.target.value)} />
          </div>
          <div className="gr-field">
            <label>Temperature ({temperature.toFixed(1)})</label>
            <input
              className="gr-range"
              type="range"
              min="0"
              max="1.5"
              step="0.1"
              value={temperature}
              onChange={(e) => setTemperature(Number(e.target.value))}
              style={{ marginTop: 14, '--v': `${(temperature / 1.5) * 100}%` } as React.CSSProperties}
            />
          </div>
        </div>

        <div ref={chatBoxRef} className="gr-chat-box">
          {messages.length === 0 ? (
            <div className="gr-empty" style={{ padding: '28px 16px' }}>
              <span className="gr-well">
                <Icon name="chat" />
              </span>
              <div className="gr-label">Send a prompt to test live routing & failover</div>
              <p className="gr-caption">
                If the top-priority provider returns an error or times out, the router marks it failed and immediately falls back in the same request.
              </p>
            </div>
          ) : (
            messages.map((m, i) => (
              <div key={i} className={`gr-msg ${m.role === 'user' ? 'gr-msg--user' : 'gr-msg--assistant'}`}>
                {m.reasoning && (
                  <div
                    className="gr-caption"
                    style={{
                      marginBottom: m.content ? 8 : 0,
                      padding: '8px 10px',
                      borderRadius: 'var(--radius-sm)',
                      background: 'var(--surface-2)',
                      borderLeft: '2px solid var(--primary)',
                      whiteSpace: 'pre-wrap',
                    }}
                  >
                    <div style={{ fontWeight: 700, fontSize: 11, marginBottom: 2, color: 'var(--primary)' }}>
                      Reasoning
                    </div>
                    {m.reasoning}
                  </div>
                )}
                {m.role === 'assistant' ? (
                  <div className="gr-md">
                    {m.content ? (
                      <ReactMarkdown
                        remarkPlugins={[remarkGfm]}
                        components={{
                          a: ({ node, ...props }) => (
                            <a {...props} target="_blank" rel="noopener noreferrer" />
                          ),
                        }}
                      >
                        {m.content}
                      </ReactMarkdown>
                    ) : !m.reasoning && m.streaming ? (
                      <span className="gr-muted">Thinking...</span>
                    ) : null}
                    {m.streaming && (
                      <span
                        style={{
                          display: 'inline-block',
                          width: 7,
                          height: 15,
                          marginLeft: 3,
                          verticalAlign: 'text-bottom',
                          background: 'var(--primary)',
                          borderRadius: 2,
                          animation: 'gr-beat 1s ease-in-out infinite',
                        }}
                      />
                    )}
                  </div>
                ) : (
                  <div className="gr-stack" style={{ gap: 8 }}>
                    {m.attachments && m.attachments.length > 0 && (
                      <div className="gr-row" style={{ gap: 8, flexWrap: 'wrap' }}>
                        {m.attachments.map((att) =>
                          att.kind === 'image' ? (
                            <img
                              key={att.id}
                              src={att.dataUrl}
                              alt={att.name}
                              style={{
                                maxWidth: 180,
                                maxHeight: 140,
                                borderRadius: 'var(--radius-sm)',
                                objectFit: 'cover',
                                border: '1px solid rgba(255,255,255,0.25)',
                              }}
                            />
                          ) : att.kind === 'audio' ? (
                            <div
                              key={att.id}
                              style={{
                                padding: '6px 10px',
                                borderRadius: 'var(--radius-sm)',
                                background: 'rgba(255,255,255,0.14)',
                                display: 'flex',
                                flexDirection: 'column',
                                gap: 4,
                              }}
                            >
                              <span style={{ fontSize: 11.5, fontWeight: 600 }}>
                                Audio: {att.name} ({formatBytes(att.sizeBytes)})
                              </span>
                              <audio controls src={att.dataUrl} style={{ height: 30, maxWidth: 240 }} />
                            </div>
                          ) : att.kind === 'video' ? (
                            <div
                              key={att.id}
                              style={{
                                padding: '6px 10px',
                                borderRadius: 'var(--radius-sm)',
                                background: 'rgba(255,255,255,0.14)',
                                display: 'flex',
                                flexDirection: 'column',
                                gap: 4,
                              }}
                            >
                              <span style={{ fontSize: 11.5, fontWeight: 600 }}>
                                Video: {att.name} ({formatBytes(att.sizeBytes)})
                              </span>
                              <video controls src={att.dataUrl} style={{ maxWidth: 220, maxHeight: 140, borderRadius: 4 }} />
                            </div>
                          ) : (
                            <span
                              key={att.id}
                              className="gr-badge gr-badge--ink"
                              style={{ border: '1px solid rgba(255,255,255,0.25)' }}
                            >
                              <Icon name="file" /> {att.name} ({formatBytes(att.sizeBytes)})
                            </span>
                          )
                        )}
                      </div>
                    )}
                    {m.content && <div>{m.content}</div>}
                  </div>
                )}
                {m.meta && (
                  <div
                    className="gr-caption"
                    style={{
                      marginTop: 6,
                      fontSize: 11,
                      color: m.role === 'user' ? 'rgba(255,255,255,0.8)' : undefined,
                      display: 'flex',
                      alignItems: 'center',
                      gap: 6,
                    }}
                  >
                    {m.streaming && <span className="gr-dot" style={{ color: 'var(--primary)' }} />}
                    {m.meta}
                  </div>
                )}
              </div>
            ))
          )}
        </div>

        {attachments.length > 0 && (
          <div className="gr-row" style={{ marginTop: 12, gap: 8, flexWrap: 'wrap' }}>
            {attachments.map((att) => (
              <span
                key={att.id}
                className="gr-badge gr-badge--neutral gr-badge--lg"
                style={{ gap: 8, paddingRight: 8 }}
              >
                <Icon
                  name={
                    att.kind === 'image'
                      ? 'image'
                      : att.kind === 'audio'
                        ? 'mic'
                        : att.kind === 'video'
                          ? 'video'
                          : 'file'
                  }
                />
                <span>
                  {att.name} ({formatBytes(att.sizeBytes)})
                </span>
                <button
                  type="button"
                  onClick={() => setAttachments((prev) => prev.filter((a) => a.id !== att.id))}
                  style={{
                    border: 0,
                    background: 'transparent',
                    cursor: 'pointer',
                    color: 'inherit',
                    display: 'inline-flex',
                    padding: 0,
                  }}
                  title="Remove attachment"
                  aria-label={`Remove ${att.name}`}
                >
                  <Icon name="x" />
                </button>
              </span>
            ))}
          </div>
        )}

        <form className="gr-row" style={{ marginTop: 12, gap: 10 }} onSubmit={send}>
          <input
            ref={fileInputRef}
            type="file"
            multiple
            accept="image/*,audio/*,application/pdf,video/*"
            style={{ display: 'none' }}
            onChange={(e) => handleFilesSelected(e.target.files)}
          />
          <button
            type="button"
            className="gr-btn gr-btn--secondary gr-btn--pill"
            disabled={sending}
            onClick={() => fileInputRef.current?.click()}
            title="Attach Image, Audio, PDF, or Video"
          >
            <Icon name="paperclip" /> Attach Media
          </button>
          <input
            className="gr-input"
            style={{ flex: 1 }}
            placeholder="Ask anything or attach Image / Audio / PDF / Video..."
            value={input}
            onChange={(e) => setInput(e.target.value)}
          />
          {sending ? (
            <button type="button" className="gr-btn gr-btn--danger gr-btn--pill" onClick={stopStream}>
              <Icon name="x" /> Stop
            </button>
          ) : (
            <button
              type="submit"
              className="gr-btn gr-btn--primary gr-btn--pill"
              disabled={!input.trim() && attachments.length === 0}
            >
              <Icon name="arrow-right" /> Send
            </button>
          )}
        </form>
      </section>
    </div>
  );
}
