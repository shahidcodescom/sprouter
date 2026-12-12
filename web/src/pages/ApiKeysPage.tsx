import React, { useEffect, useState } from 'react';
import { api, APIKeyItem, DEFAULT_CAPABILITY_PRESETS, formatCapabilityLabel } from '../api/client';
import { Icon } from '../components/Icons';
import { formatTimeAgo, Modal } from '../components/Modal';

export function ApiKeysPage({
  siteBaseUrl,
  onToast,
}: {
  siteBaseUrl?: string;
  onToast: (msg: string) => void;
}) {
  const [keys, setKeys] = useState<APIKeyItem[]>([]);
  const [newName, setNewName] = useState('');
  const [newRpm, setNewRpm] = useState('');
  const [newTpm, setNewTpm] = useState('');
  const [newBudget, setNewBudget] = useState('');
  const [newPeriod, setNewPeriod] = useState<'daily' | 'monthly' | 'total'>('monthly');
  const [creating, setCreating] = useState(false);

  const [editKey, setEditKey] = useState<APIKeyItem | null>(null);
  const [editName, setEditName] = useState('');
  const [editRpm, setEditRpm] = useState('0');
  const [editTpm, setEditTpm] = useState('0');
  const [editBudget, setEditBudget] = useState('0');
  const [editPeriod, setEditPeriod] = useState<'daily' | 'monthly' | 'total'>('monthly');
  const [editResetSpend, setEditResetSpend] = useState(false);
  const [savingEdit, setSavingEdit] = useState(false);
  const [revealedKey, setRevealedKey] = useState<string | null>(null);
  const [snippetTab, setSnippetTab] = useState<'curl' | 'python' | 'node' | 'anthropic'>('curl');
  const [snippetStream, setSnippetStream] = useState(true);
  const [snippetCap, setSnippetCap] = useState<string>('');
  const [snippetLang, setSnippetLang] = useState<string>('');

  const configuredOrigin = (siteBaseUrl || '').trim().replace(/\/+$/, '');
  const rootOrigin = configuredOrigin || window.location.origin;
  const baseUrl = `${rootOrigin}/v1`;

  async function loadKeys() {
    try {
      const res = await api.listKeys();
      setKeys(res.keys || []);
    } catch (err: any) {
      onToast(err.message || 'Failed to load API keys');
    }
  }

  useEffect(() => {
    loadKeys();
  }, []);

  async function createKey(e: React.FormEvent) {
    e.preventDefault();
    setCreating(true);
    try {
      const res = await api.createKey({
        name: newName || 'Production App',
        rpm_limit: Math.max(0, Number(newRpm) || 0),
        tpm_limit: Math.max(0, Number(newTpm) || 0),
        budget_limit_usd: Math.max(0, Number(newBudget) || 0),
        budget_period: newPeriod,
      });
      setRevealedKey(res.secret_key);
      setNewName('');
      setNewRpm('');
      setNewTpm('');
      setNewBudget('');
      await loadKeys();
      onToast('Router API key created');
    } catch (err: any) {
      onToast(err.message || 'Failed to create API key');
    } finally {
      setCreating(false);
    }
  }

  function openEditKey(k: APIKeyItem) {
    setEditKey(k);
    setEditName(k.name);
    setEditRpm(String(k.rpm_limit || 0));
    setEditTpm(String(k.tpm_limit || 0));
    setEditBudget(String(k.budget_limit_usd || 0));
    setEditPeriod(k.budget_period || 'monthly');
    setEditResetSpend(false);
  }

  async function saveEditKey(e: React.FormEvent) {
    e.preventDefault();
    if (!editKey) return;
    setSavingEdit(true);
    try {
      await api.updateKey(editKey.id, {
        name: editName.trim() || editKey.name,
        rpm_limit: Math.max(0, Number(editRpm) || 0),
        tpm_limit: Math.max(0, Number(editTpm) || 0),
        budget_limit_usd: Math.max(0, Number(editBudget) || 0),
        budget_period: editPeriod,
        reset_spend: editResetSpend,
      });
      setEditKey(null);
      await loadKeys();
      onToast('API key limits & budget updated');
    } catch (err: any) {
      onToast(err.message || 'Failed to update API key');
    } finally {
      setSavingEdit(false);
    }
  }

  async function toggleKey(k: APIKeyItem) {
    try {
      await api.toggleKey(k.id, !k.enabled);
      await loadKeys();
      onToast(`API key ${!k.enabled ? 'enabled' : 'revoked'}`);
    } catch (err: any) {
      onToast(err.message || 'Failed to update key');
    }
  }

  async function deleteKey(k: APIKeyItem) {
    if (!confirm(`Delete API key "${k.name}"? Any client using it will fail authentication.`)) return;
    try {
      await api.deleteKey(k.id);
      await loadKeys();
      onToast('API key deleted');
    } catch (err: any) {
      onToast(err.message || 'Failed to delete key');
    }
  }

  const displayKey = revealedKey || 'sk-gr-YOUR_ROUTER_API_KEY';

  const capabilityPresets = DEFAULT_CAPABILITY_PRESETS.filter((c) => c.category !== 'language');
  const languagePresets = DEFAULT_CAPABILITY_PRESETS.filter((c) => c.category === 'language');

  const capLineCurl = snippetCap ? `\n    "capability": "${snippetCap}",` : '';
  const langLineCurl = snippetLang ? `\n    "language": "${snippetLang}",` : '';
  const extraBodyEntries = [
    snippetCap ? `"capability": "${snippetCap}"` : '',
    snippetLang ? `"language": "${snippetLang}"` : '',
  ].filter(Boolean);
  const capLinePython = extraBodyEntries.length > 0 ? `\n    extra_body={${extraBodyEntries.join(', ')}},` : '';
  const capLineNode = snippetCap ? `\n  capability: "${snippetCap}",` : '';
  const langLineNode = snippetLang ? `\n  language: "${snippetLang}",` : '';
  const hasNodeExtra = Boolean(snippetCap || snippetLang);

  const sampleMessagesJson = (() => {
    if (snippetCap === 'vision') {
      return `[{\n      "role": "user",\n      "content": [\n        {"type": "text", "text": "Describe this image."},\n        {"type": "image_url", "image_url": {"url": "data:image/png;base64,BASE64_IMAGE"}}\n      ]\n    }]`;
    }
    if (snippetCap === 'audio') {
      return `[{\n      "role": "user",\n      "content": [\n        {"type": "text", "text": "Transcribe and summarize this audio."},\n        {"type": "input_audio", "input_audio": {"data": "BASE64_AUDIO", "format": "mp3"}}\n      ]\n    }]`;
    }
    if (snippetCap === 'pdf') {
      return `[{\n      "role": "user",\n      "content": [\n        {"type": "text", "text": "Summarize this PDF document."},\n        {"type": "file", "file": {"filename": "document.pdf", "file_data": "data:application/pdf;base64,BASE64_PDF"}}\n      ]\n    }]`;
    }
    if (snippetCap === 'video') {
      return `[{\n      "role": "user",\n      "content": [\n        {"type": "text", "text": "Describe what happens in this video."},\n        {"type": "video_url", "video_url": {"url": "data:video/mp4;base64,BASE64_VIDEO"}}\n      ]\n    }]`;
    }
    return `[{"role": "user", "content": "Hello from my app!"}]`;
  })();

  const sampleMessagesPy = (() => {
    if (snippetCap === 'vision') {
      return `[{\n        "role": "user",\n        "content": [\n            {"type": "text", "text": "Describe this image."},\n            {"type": "image_url", "image_url": {"url": "data:image/png;base64,BASE64_IMAGE"}},\n        ],\n    }]`;
    }
    if (snippetCap === 'audio') {
      return `[{\n        "role": "user",\n        "content": [\n            {"type": "text", "text": "Transcribe and summarize this audio."},\n            {"type": "input_audio", "input_audio": {"data": "BASE64_AUDIO", "format": "mp3"}},\n        ],\n    }]`;
    }
    if (snippetCap === 'pdf') {
      return `[{\n        "role": "user",\n        "content": [\n            {"type": "text", "text": "Summarize this PDF document."},\n            {"type": "file", "file": {"filename": "document.pdf", "file_data": "data:application/pdf;base64,BASE64_PDF"}},\n        ],\n    }]`;
    }
    if (snippetCap === 'video') {
      return `[{\n        "role": "user",\n        "content": [\n            {"type": "text", "text": "Describe what happens in this video."},\n            {"type": "video_url", "video_url": {"url": "data:video/mp4;base64,BASE64_VIDEO"}},\n        ],\n    }]`;
    }
    return `[{"role": "user", "content": "Explain circuit breakers concisely."}]`;
  })();

  const sampleMessagesNode = (() => {
    if (snippetCap === 'vision') {
      return `[{\n    role: "user",\n    content: [\n      { type: "text", text: "Describe this image." },\n      { type: "image_url", image_url: { url: "data:image/png;base64,BASE64_IMAGE" } },\n    ],\n  }]`;
    }
    if (snippetCap === 'audio') {
      return `[{\n    role: "user",\n    content: [\n      { type: "text", text: "Transcribe and summarize this audio." },\n      { type: "input_audio", input_audio: { data: "BASE64_AUDIO", format: "mp3" } },\n    ],\n  }]`;
    }
    if (snippetCap === 'pdf') {
      return `[{\n    role: "user",\n    content: [\n      { type: "text", text: "Summarize this PDF document." },\n      { type: "file", file: { filename: "document.pdf", file_data: "data:application/pdf;base64,BASE64_PDF" } },\n    ],\n  }]`;
    }
    if (snippetCap === 'video') {
      return `[{\n    role: "user",\n    content: [\n      { type: "text", text: "Describe what happens in this video." },\n      { type: "video_url", video_url: { url: "data:video/mp4;base64,BASE64_VIDEO" } },\n    ],\n  }]`;
    }
    return `[{ role: "user", content: "Hello from Node.js!" }]`;
  })();

  const snippets = {
    curl: `curl ${baseUrl}/chat/completions \\
  -H "Content-Type: application/json" \\
  -H "Authorization: Bearer ${displayKey}" \\
  -d '{
    "model": "router-auto",${capLineCurl}${langLineCurl}
    "stream": ${snippetStream},
    "messages": ${sampleMessagesJson}
  }'`,
    python: snippetStream
      ? `from openai import OpenAI

client = OpenAI(
    base_url="${baseUrl}",
    api_key="${displayKey}",
)

stream = client.chat.completions.create(
    model="router-auto",
    messages=${sampleMessagesPy},
    stream=True,${capLinePython}
)
for chunk in stream:
    print(chunk.choices[0].delta.content or "", end="", flush=True)`
      : `from openai import OpenAI

client = OpenAI(
    base_url="${baseUrl}",
    api_key="${displayKey}",
)

resp = client.chat.completions.create(
    model="router-auto",
    messages=${sampleMessagesPy},
    stream=False,${capLinePython}
)
print(resp.choices[0].message.content)`,
    node: snippetStream
      ? `import OpenAI from "openai";

const client = new OpenAI({
  baseURL: "${baseUrl}",
  apiKey: "${displayKey}",
});

const stream = await client.chat.completions.create({
  model: "router-auto",
  messages: ${sampleMessagesNode},
  stream: true,${capLineNode}${langLineNode}
}${hasNodeExtra ? ' as any' : ''});

for await (const chunk of stream) {
  process.stdout.write(chunk.choices[0]?.delta?.content ?? "");
}`
      : `import OpenAI from "openai";

const client = new OpenAI({
  baseURL: "${baseUrl}",
  apiKey: "${displayKey}",
});

const resp = await client.chat.completions.create({
  model: "router-auto",
  messages: [{ role: "user", "content": "Hello from Node.js!" }],
  stream: false,${capLineNode}${langLineNode}
}${hasNodeExtra ? ' as any' : ''});

console.log(resp.choices[0]?.message?.content);`,
    anthropic: `# Claude Code / Anthropic CLI
export ANTHROPIC_BASE_URL="${rootOrigin}"
export ANTHROPIC_API_KEY="${displayKey}"

# Or curl /v1/messages directly (routes to any configured provider)
curl ${baseUrl}/messages \\
  -H "Content-Type: application/json" \\
  -H "x-api-key: ${displayKey}" \\
  -H "anthropic-version: 2023-06-01" \\
  -d '{
    "model": "router-auto",${capLineCurl}${langLineCurl}
    "max_tokens": 1024,
    "stream": ${snippetStream},
    "messages": [{"role": "user", "content": "Hello from Anthropic Messages API!"}]
  }'`,
  };

  return (
    <div className="gr-stack" style={{ gap: 22 }}>
      {revealedKey && (
        <div className="gr-alert gr-alert--success" style={{ alignItems: 'center', flexWrap: 'wrap' }}>
          <Icon name="check" />
          <div style={{ flex: 1, minWidth: 220 }}>
            <b>Save your new Router API Key now</b>
            <span className="gr-mono" style={{ fontSize: 13, wordBreak: 'break-all' }}>
              {revealedKey}
            </span>
          </div>
          <div className="gr-row" style={{ gap: 8 }}>
            <button
              type="button"
              className="gr-btn gr-btn--primary gr-btn--sm"
              onClick={() => {
                navigator.clipboard?.writeText(revealedKey);
                onToast('API key copied to clipboard');
              }}
            >
              <Icon name="copy" /> Copy Key
            </button>
            <button type="button" className="gr-btn gr-btn--secondary gr-btn--sm" onClick={() => setRevealedKey(null)}>
              Dismiss
            </button>
          </div>
        </div>
      )}

      {/* Create Key */}
      <section className="gr-card">
        <div className="gr-card__head">
          <div>
            <h2 className="gr-h3">OpenAI-Compatible Router API Keys</h2>
            <p className="gr-caption">
              Use any key below with the standard OpenAI SDK. Model switching & fallback happen centrally inside this router.
            </p>
          </div>
        </div>

        <form className="gr-stack" style={{ gap: 10, marginBottom: 20 }} onSubmit={createKey}>
          <div className="gr-row" style={{ gap: 12 }}>
            <input
              className="gr-input"
              style={{ flex: '1 1 240px' }}
              placeholder="Key label (e.g., Customer Support Agent)"
              value={newName}
              onChange={(e) => setNewName(e.target.value)}
            />
            <input
              className="gr-input"
              type="number"
              min={0}
              style={{ width: 115 }}
              placeholder="RPM (0=∞)"
              title="Requests per minute limit (0 = unlimited)"
              value={newRpm}
              onChange={(e) => setNewRpm(e.target.value)}
            />
            <input
              className="gr-input"
              type="number"
              min={0}
              style={{ width: 125 }}
              placeholder="TPM (0=∞)"
              title="Tokens per minute limit (0 = unlimited)"
              value={newTpm}
              onChange={(e) => setNewTpm(e.target.value)}
            />
            <input
              className="gr-input"
              type="number"
              min={0}
              step="0.01"
              style={{ width: 135 }}
              placeholder="Budget $ (0=∞)"
              title="Spend cap in USD (0 = unlimited)"
              value={newBudget}
              onChange={(e) => setNewBudget(e.target.value)}
            />
            <select
              className="gr-select"
              style={{ width: 118 }}
              value={newPeriod}
              onChange={(e) => setNewPeriod(e.target.value as 'daily' | 'monthly' | 'total')}
              title="Budget reset period"
            >
              <option value="daily">Daily</option>
              <option value="monthly">Monthly</option>
              <option value="total">Lifetime</option>
            </select>
            <button type="submit" className="gr-btn gr-btn--primary gr-btn--pill" disabled={creating}>
              {creating ? <span className="gr-spin" /> : <Icon name="plus" />} Generate API Key
            </button>
          </div>
        </form>

        {keys.length === 0 ? (
          <p className="gr-muted">No router API keys created yet. Generate one above to integrate your applications.</p>
        ) : (
          <div className="gr-tablewrap">
            <table className="gr-table">
              <thead>
                <tr>
                  <th>Name</th>
                  <th>Key Prefix</th>
                  <th>Requests / Tokens</th>
                  <th>Rate Limits</th>
                  <th>Budget & Spend</th>
                  <th>Last Used</th>
                  <th>Status</th>
                  <th style={{ textAlign: 'right' }}>Actions</th>
                </tr>
              </thead>
              <tbody>
                {keys.map((k) => {
                  const overBudget = k.budget_limit_usd > 0 && k.spent_usd >= k.budget_limit_usd;
                  return (
                    <tr key={k.id}>
                      <td className="is-strong">{k.name}</td>
                      <td>
                        <span className="gr-code">{k.key_prefix}</span>
                      </td>
                      <td>
                        <div>{k.request_count.toLocaleString()} reqs</div>
                        <div className="gr-caption">
                          {(k.total_prompt_tokens + k.total_completion_tokens).toLocaleString()} tok
                        </div>
                      </td>
                      <td className="gr-caption">
                        <div>RPM: {k.rpm_limit > 0 ? k.rpm_limit : '∞'}</div>
                        <div>TPM: {k.tpm_limit > 0 ? k.tpm_limit.toLocaleString() : '∞'}</div>
                      </td>
                      <td>
                        <div className="gr-row" style={{ gap: 6 }}>
                          <span className="gr-mono" style={{ fontWeight: 600 }}>
                            ${(k.spent_usd || 0).toFixed(4)}
                          </span>
                          <span className="gr-caption">
                            / {k.budget_limit_usd > 0 ? `$${k.budget_limit_usd.toFixed(2)} (${k.budget_period})` : '∞'}
                          </span>
                          {overBudget && <span className="gr-badge gr-badge--red">Exceeded</span>}
                        </div>
                        <div className="gr-caption">Total: ${(k.total_spent_usd || 0).toFixed(4)}</div>
                      </td>
                      <td>{formatTimeAgo(k.last_used_at)}</td>
                      <td>
                        <label className="gr-switch">
                          <input type="checkbox" checked={k.enabled} onChange={() => toggleKey(k)} />
                          <span>{k.enabled ? 'Active' : 'Revoked'}</span>
                        </label>
                      </td>
                      <td style={{ textAlign: 'right' }}>
                        <div className="gr-row" style={{ gap: 6, justifyContent: 'flex-end' }}>
                          <button
                            type="button"
                            className="gr-iconbtn gr-iconbtn--outline gr-iconbtn--sm"
                            onClick={() => openEditKey(k)}
                            title="Edit rate limits & budget"
                          >
                            <Icon name="edit" />
                          </button>
                          <button
                            type="button"
                            className="gr-iconbtn gr-iconbtn--outline gr-iconbtn--sm"
                            onClick={() => deleteKey(k)}
                            title="Delete key"
                          >
                            <Icon name="trash" />
                          </button>
                        </div>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </section>

      {/* Integration Snippets */}
      <section className="gr-card">
        <div className="gr-card__head">
          <div>
            <h2 className="gr-h3">OpenAI & Anthropic Endpoint Integration</h2>
            <p className="gr-caption">
              OpenAI Base URL: <span className="gr-code">{baseUrl}</span> · Anthropic Base URL: <span className="gr-code">{rootOrigin}</span> · Optional params: <span className="gr-code">capability</span>, <span className="gr-code">language</span>, <span className="gr-code">use_case</span>.
            </p>
          </div>
          <div className="gr-row" style={{ gap: 12 }}>
            <select
              className="gr-select"
              style={{ height: 34, width: 175, fontSize: 12.5 }}
              value={snippetCap}
              onChange={(e) => setSnippetCap(e.target.value)}
              title="Preview optional capability parameter in snippets"
            >
              <option value="">capability: (none)</option>
              <option value="auto">capability: auto</option>
              {capabilityPresets.map((c) => (
                <option key={c.id} value={c.id}>
                  capability: {formatCapabilityLabel(c.id)}
                </option>
              ))}
            </select>
            <select
              className="gr-select"
              style={{ height: 34, width: 175, fontSize: 12.5 }}
              value={snippetLang}
              onChange={(e) => setSnippetLang(e.target.value)}
              title="Preview optional language parameter in snippets"
            >
              <option value="">language: (none)</option>
              <option value="auto">language: auto</option>
              {languagePresets.map((l) => (
                <option key={l.id} value={l.id}>
                  language: {formatCapabilityLabel(l.id)}
                </option>
              ))}
            </select>
            <label className="gr-switch">
              <input type="checkbox" checked={snippetStream} onChange={(e) => setSnippetStream(e.target.checked)} />
              <span>stream: {snippetStream ? 'true' : 'false'}</span>
            </label>
            <div className="gr-tabs gr-tabs--pill">
              {(['curl', 'python', 'node', 'anthropic'] as const).map((t) => (
                <button
                  key={t}
                  type="button"
                  className={`gr-tab ${snippetTab === t ? 'is-active' : ''}`}
                  onClick={() => setSnippetTab(t)}
                >
                  {t === 'curl' ? 'cURL' : t === 'python' ? 'Python SDK' : t === 'node' ? 'Node / TS SDK' : 'Anthropic / Claude Code'}
                </button>
              ))}
            </div>
          </div>
        </div>
        <pre className="gr-codeblock">{snippets[snippetTab]}</pre>
        <div className="gr-row" style={{ marginTop: 12, justifyContent: 'flex-end' }}>
          <button
            type="button"
            className="gr-btn gr-btn--secondary gr-btn--sm"
            onClick={() => {
              navigator.clipboard?.writeText(snippets[snippetTab]);
              onToast('Snippet copied to clipboard');
            }}
          >
            <Icon name="copy" /> Copy Snippet
          </button>
        </div>
      </section>

      <Modal
        open={!!editKey}
        onClose={() => setEditKey(null)}
        title={editKey ? `Edit Limits & Budget · ${editKey.name}` : 'Edit Key'}
        subtitle="Set RPM, TPM, and USD spend caps for this API key (0 = unlimited)."
        footer={
          <>
            <button type="button" className="gr-btn gr-btn--secondary" onClick={() => setEditKey(null)}>
              Cancel
            </button>
            <button type="submit" form="edit-key-form" className="gr-btn gr-btn--primary" disabled={savingEdit}>
              {savingEdit ? <span className="gr-spin" /> : 'Save Limits'}
            </button>
          </>
        }
      >
        <form id="edit-key-form" className="gr-stack" style={{ gap: 14 }} onSubmit={saveEditKey}>
          <div className="gr-field">
            <label>Key Name</label>
            <input className="gr-input" value={editName} onChange={(e) => setEditName(e.target.value)} required />
          </div>
          <div className="gr-grid gr-form2">
            <div className="gr-field">
              <label>RPM Limit (req / min)</label>
              <input className="gr-input" type="number" min={0} value={editRpm} onChange={(e) => setEditRpm(e.target.value)} />
            </div>
            <div className="gr-field">
              <label>TPM Limit (tokens / min)</label>
              <input className="gr-input" type="number" min={0} value={editTpm} onChange={(e) => setEditTpm(e.target.value)} />
            </div>
          </div>
          <div className="gr-grid gr-form2">
            <div className="gr-field">
              <label>Budget Limit (USD)</label>
              <input
                className="gr-input"
                type="number"
                min={0}
                step="0.01"
                value={editBudget}
                onChange={(e) => setEditBudget(e.target.value)}
              />
            </div>
            <div className="gr-field">
              <label>Budget Period</label>
              <select
                className="gr-select"
                value={editPeriod}
                onChange={(e) => setEditPeriod(e.target.value as 'daily' | 'monthly' | 'total')}
              >
                <option value="daily">Daily (UTC)</option>
                <option value="monthly">Monthly (UTC)</option>
                <option value="total">Lifetime</option>
              </select>
            </div>
          </div>
          <label className="gr-switch">
            <input type="checkbox" checked={editResetSpend} onChange={(e) => setEditResetSpend(e.target.checked)} />
            <span>Reset current period spend (${(editKey?.spent_usd || 0).toFixed(4)}) to $0</span>
          </label>
        </form>
      </Modal>
    </div>
  );
}
