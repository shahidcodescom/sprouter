import React, { useState } from 'react';
import { api, ApiError, User } from '../api/client';
import { BrandSymbol, BrandWordmark, Icon } from '../components/Icons';

export function AuthPage({
  initialMode,
  onSuccess,
  theme,
  onThemeChange,
}: {
  initialMode: 'login' | 'signup';
  onSuccess: (user: User) => void;
  theme: 'light' | 'dark';
  onThemeChange: (t: 'light' | 'dark') => void;
}) {
  const [mode, setMode] = useState<'login' | 'signup'>(initialMode);
  const [name, setName] = useState('');
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [showPw, setShowPw] = useState(false);
  const [error, setError] = useState('');
  const [rateLimited, setRateLimited] = useState(false);
  const [loading, setLoading] = useState(false);

  const pwStrength = (() => {
    let score = 0;
    if (password.length >= 8) score++;
    if (/[A-Z]/.test(password) && /[a-z]/.test(password)) score++;
    if (/\d/.test(password)) score++;
    if (/[^A-Za-z0-9]/.test(password)) score++;
    return score;
  })();

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setError('');
    setRateLimited(false);
    setLoading(true);
    try {
      const res =
        mode === 'signup'
          ? await api.signup(name, email, password)
          : await api.login(email, password);
      onSuccess(res.user);
    } catch (err) {
      if (err instanceof ApiError) {
        setError(err.message);
        setRateLimited(err.status === 429);
      } else {
        setError('Authentication failed. Please try again.');
      }
    } finally {
      setLoading(false);
    }
  }

  return (
    <div className="gr">
      <div className="gr-signin">
        <div className="gr-signin__brand">
          <span className="gr-signin__mark">
            <BrandSymbol white />
          </span>
          <div className="gr-row" style={{ justifyContent: 'space-between', position: 'relative' }}>
            <BrandWordmark white width={180} />
          </div>
          <div style={{ marginTop: 'auto', position: 'relative', maxWidth: 520 }}>
            <div className="gr-overline" style={{ color: 'rgba(255,255,255,.82)' }}>
              Resilient LLM Gateway
            </div>
            <h1 className="gr-signin__title">Zero-downtime routing across every AI model.</h1>
            <p style={{ fontSize: 16, lineHeight: '26px', color: 'rgba(255,255,255,.88)' }}>
              Configure ChatGPT, Gemini, Claude, OpenRouter, Ollama, and NVIDIA in an orderly fallback queue with automatic circuit breaking, background recovery probes, and one OpenAI-compatible endpoint.
            </p>
          </div>
        </div>

        <div className="gr-signin__form" style={{ position: 'relative' }}>
          <div style={{ position: 'absolute', top: 24, right: 24 }}>
            <div className="gr-seg" data-theme-toggle>
              <button
                type="button"
                aria-pressed={theme === 'light'}
                onClick={() => onThemeChange('light')}
              >
                <Icon name="sun" /> Light
              </button>
              <button
                type="button"
                aria-pressed={theme === 'dark'}
                onClick={() => onThemeChange('dark')}
              >
                <Icon name="moon" /> Dark
              </button>
            </div>
          </div>

          <div className="gr-card gr-signin__card">
            <div className="gr-tabs gr-tabs--pill" style={{ marginBottom: 24, width: '100%', display: 'flex' }}>
              <button
                type="button"
                className={`gr-tab ${mode === 'login' ? 'is-active' : ''}`}
                style={{ flex: 1, justifyContent: 'center' }}
                onClick={() => {
                  setMode('login');
                  setError('');
                }}
              >
                Sign in
              </button>
              <button
                type="button"
                className={`gr-tab ${mode === 'signup' ? 'is-active' : ''}`}
                style={{ flex: 1, justifyContent: 'center' }}
                onClick={() => {
                  setMode('signup');
                  setError('');
                }}
              >
                Create account
              </button>
            </div>

            <h2 className="gr-h2">{mode === 'login' ? 'Welcome back' : 'Create router account'}</h2>
            <p className="gr-muted" style={{ margin: '6px 0 22px' }}>
              {mode === 'login'
                ? 'Sign in to manage providers, fallback routes, and API keys.'
                : 'Set up your workspace credentials to start routing LLM traffic.'}
            </p>

            {error && (
              <div className="gr-alert gr-alert--danger" style={{ marginBottom: 18 }}>
                <Icon name="alert" />
                <div>
                  <b>{rateLimited ? 'Rate limit active' : 'Authentication error'}</b>
                  <span style={{ fontSize: 13 }}>{error}</span>
                </div>
              </div>
            )}

            <form className="gr-stack" style={{ gap: 16 }} onSubmit={submit}>
              {mode === 'signup' && (
                <div className="gr-field">
                  <label htmlFor="auth-name">Full name</label>
                  <div className="gr-inputwrap">
                    <Icon name="user" />
                    <input
                      id="auth-name"
                      className="gr-input"
                      placeholder="Alex Rivera"
                      value={name}
                      onChange={(e) => setName(e.target.value)}
                      required
                    />
                  </div>
                </div>
              )}

              <div className="gr-field">
                <label htmlFor="auth-email">Work email</label>
                <div className="gr-inputwrap">
                  <Icon name="mail" />
                  <input
                    id="auth-email"
                    className="gr-input"
                    type="email"
                    placeholder="you@company.com"
                    value={email}
                    onChange={(e) => setEmail(e.target.value)}
                    required
                  />
                </div>
              </div>

              <div className="gr-field">
                <label htmlFor="auth-pw">Password</label>
                <div className="gr-pass">
                  <input
                    id="auth-pw"
                    className="gr-input"
                    type={showPw ? 'text' : 'password'}
                    placeholder="Minimum 8 characters"
                    value={password}
                    onChange={(e) => setPassword(e.target.value)}
                    required
                    minLength={8}
                  />
                  <button
                    type="button"
                    className="gr-iconbtn gr-iconbtn--sm"
                    onClick={() => setShowPw(!showPw)}
                    aria-label={showPw ? 'Hide password' : 'Show password'}
                  >
                    <Icon name="eye" />
                  </button>
                </div>
                {mode === 'signup' && password.length > 0 && (
                  <>
                    <div className="gr-meter" style={{ marginTop: 6 }}>
                      {[1, 2, 3, 4].map((n) => (
                        <span key={n} className={pwStrength >= n ? 'on' : ''} />
                      ))}
                    </div>
                    <span className="gr-field__help">
                      {pwStrength <= 1
                        ? 'Weak — add uppercase, numbers, or symbols'
                        : pwStrength === 2
                          ? 'Fair — getting stronger'
                          : pwStrength === 3
                            ? 'Good password strength'
                            : 'Strong password'}
                    </span>
                  </>
                )}
              </div>

              <button
                type="submit"
                className="gr-btn gr-btn--primary gr-btn--lg gr-btn--block"
                disabled={loading}
              >
                {loading ? (
                  <span className="gr-spin" />
                ) : (
                  <>
                    {mode === 'login' ? 'Sign in' : 'Create account'} <Icon name="arrow-right" />
                  </>
                )}
              </button>
            </form>

            <p className="gr-caption" style={{ textAlign: 'center', marginTop: 22 }}>
              Protected by sliding-window authentication rate limiting.
            </p>
          </div>
        </div>
      </div>
    </div>
  );
}
