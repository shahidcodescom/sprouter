import React, { useCallback, useEffect, useState } from 'react';
import { api, DashboardData, User } from './api/client';
import { BrandSymbol, BrandWordmark, Icon } from './components/Icons';
import { AuthPage } from './pages/AuthPage';
import { DashboardPage } from './pages/DashboardPage';
import { ProvidersModelsPage } from './pages/ProvidersModelsPage';
import { ApiKeysPage } from './pages/ApiKeysPage';
import { PlaygroundPage } from './pages/PlaygroundPage';
import { LogsPage } from './pages/LogsPage';
import { SettingsPage } from './pages/SettingsPage';

type TabKey = 'dashboard' | 'providers' | 'keys' | 'playground' | 'logs' | 'settings';

export function App() {
  const [theme, setTheme] = useState<'light' | 'dark'>(() => {
    const saved = localStorage.getItem('gr_theme');
    return saved === 'dark' ? 'dark' : 'light';
  });
  const [authChecked, setAuthChecked] = useState(false);
  const [needsSetup, setNeedsSetup] = useState(false);
  const [user, setUser] = useState<User | null>(null);
  const [tab, setTab] = useState<TabKey>('dashboard');
  const [dashboard, setDashboard] = useState<DashboardData | null>(null);
  const [toasts, setToasts] = useState<{ id: number; text: string }[]>([]);

  useEffect(() => {
    document.documentElement.setAttribute('data-theme', theme);
    localStorage.setItem('gr_theme', theme);
  }, [theme]);

  const addToast = useCallback((text: string) => {
    const id = Date.now() + Math.random();
    setToasts((prev) => [...prev, { id, text }]);
    setTimeout(() => {
      setToasts((prev) => prev.filter((t) => t.id !== id));
    }, 3400);
  }, []);

  const loadDashboard = useCallback(async () => {
    try {
      const data = await api.dashboard();
      setDashboard(data);
    } catch {
      // ignore if unauthenticated
    }
  }, []);

  useEffect(() => {
    api
      .me()
      .then((res) => {
        setNeedsSetup(res.needs_setup);
        setUser(res.user);
        if (res.user) {
          loadDashboard();
        }
      })
      .finally(() => setAuthChecked(true));
  }, [loadDashboard]);

  // Poll dashboard periodically so background health recovery & outage alerts update live
  useEffect(() => {
    if (!user) return;
    const iv = setInterval(() => {
      loadDashboard();
    }, 10000);
    return () => clearInterval(iv);
  }, [user, loadDashboard]);

  async function handleLogout() {
    await api.logout();
    setUser(null);
    setDashboard(null);
  }

  if (!authChecked) {
    return (
      <div className="gr" style={{ minHeight: '100vh', display: 'grid', placeItems: 'center', background: 'var(--bg)' }}>
        <div className="gr-stack" style={{ alignItems: 'center', gap: 14 }}>
          <span className="gr-spin" style={{ width: 32, height: 32, color: 'var(--primary)' }} />
          <span className="gr-muted">Loading Sprouter...</span>
        </div>
      </div>
    );
  }

  if (!user) {
    return (
      <AuthPage
        initialMode={needsSetup ? 'signup' : 'login'}
        onSuccess={(u) => {
          setUser(u);
          loadDashboard();
        }}
        theme={theme}
        onThemeChange={setTheme}
      />
    );
  }

  const navItems: { key: TabKey; label: string; icon: string; badge?: number }[] = [
    { key: 'dashboard', label: 'Overview', icon: 'grid', badge: dashboard?.stats.active_alerts || 0 },
    { key: 'providers', label: 'Providers & Models', icon: 'workflow' },
    { key: 'keys', label: 'API Keys', icon: 'key' },
    { key: 'playground', label: 'Playground', icon: 'zap' },
    { key: 'logs', label: 'Logs & Alerts', icon: 'list' },
    { key: 'settings', label: 'Settings', icon: 'settings' },
  ];

  return (
    <div className="gr">
      <div className="gr-shell" style={{ minHeight: '100vh' }}>
        <nav className="gr-sidebar" aria-label="Main">
          <span className="gr-sidebar__logo">
            <BrandSymbol white />
          </span>
          {navItems.map((item) => (
            <button
              key={item.key}
              type="button"
              className={`gr-sidebar__item ${tab === item.key ? 'is-active' : ''}`}
              aria-label={item.label}
              title={item.label}
              onClick={() => setTab(item.key)}
            >
              <Icon name={item.icon} />
              {item.badge && item.badge > 0 ? <span className="gr-dotbadge" /> : null}
            </button>
          ))}
          <span className="gr-sidebar__spacer" />
          <button
            type="button"
            className="gr-sidebar__item"
            aria-label="Log out"
            title="Log out"
            onClick={handleLogout}
          >
            <Icon name="logout" />
          </button>
        </nav>

        <main className="gr-shell__main">
          <header className="gr-topnav">
            <span className="gr-show-sm">
              <BrandWordmark width={120} />
            </span>

            <nav className="gr-tabs" aria-label="Sections">
              {navItems.map((item) => (
                <button
                  key={item.key}
                  type="button"
                  className={`gr-tab ${tab === item.key ? 'is-active' : ''}`}
                  onClick={() => setTab(item.key)}
                >
                  <Icon name={item.icon} />
                  <span>{item.label}</span>
                  {item.badge && item.badge > 0 ? (
                    <span className="gr-btn__badge">{item.badge}</span>
                  ) : null}
                </button>
              ))}
            </nav>

            <span className="gr-spacer" />

            <div className="gr-seg" data-theme-toggle>
              <button
                type="button"
                aria-pressed={theme === 'light'}
                onClick={() => setTheme('light')}
                aria-label="Light theme"
              >
                <Icon name="sun" /> <span className="gr-hide-sm">Light</span>
              </button>
              <button
                type="button"
                aria-pressed={theme === 'dark'}
                onClick={() => setTheme('dark')}
                aria-label="Dark theme"
              >
                <Icon name="moon" /> <span className="gr-hide-sm">Dark</span>
              </button>
            </div>

            <div className="gr-row gr-hide-md" style={{ gap: 8 }}>
              <span className="gr-avatar gr-avatar--sm">{user.name.slice(0, 2).toUpperCase()}</span>
              <span className="gr-caption" style={{ color: 'var(--heading)', fontWeight: 500 }}>
                {user.name}
              </span>
            </div>

            <button
              type="button"
              className="gr-iconbtn gr-iconbtn--outline"
              onClick={handleLogout}
              title="Sign out"
              aria-label="Sign out"
            >
              <Icon name="logout" />
            </button>
          </header>

          {!dashboard ? (
            <div className="gr-card gr-stack" style={{ gap: 14 }}>
              <div className="gr-skel" style={{ height: 28, width: '40%' }} />
              <div className="gr-skel" style={{ height: 80 }} />
            </div>
          ) : (
            <>
              {tab === 'dashboard' && (
                <DashboardPage
                  data={dashboard}
                  onRefresh={loadDashboard}
                  onNavigate={(k) => setTab(k as TabKey)}
                  onToast={addToast}
                />
              )}
              {tab === 'providers' && (
                <ProvidersModelsPage
                  providers={dashboard.providers || []}
                  routes={dashboard.routes || []}
                  profiles={dashboard.profiles || []}
                  onRefresh={loadDashboard}
                  onToast={addToast}
                />
              )}
              {tab === 'keys' && (
                <ApiKeysPage
                  siteBaseUrl={dashboard.runtime_config?.site_base_url}
                  onToast={addToast}
                />
              )}
              <div style={{ display: tab === 'playground' ? undefined : 'none' }}>
                <PlaygroundPage
                  activeRoute={dashboard.active_route}
                  routes={dashboard.routes || []}
                  settings={dashboard.settings}
                  onAfterRun={loadDashboard}
                  onToast={addToast}
                />
              </div>
              {tab === 'logs' && (
                <LogsPage
                  logRetentionSec={dashboard.settings.log_retention_sec}
                  onCleared={loadDashboard}
                  onToast={addToast}
                />
              )}
              {tab === 'settings' && (
                <SettingsPage
                  settings={dashboard.settings}
                  runtimeConfig={dashboard.runtime_config}
                  routes={dashboard.routes || []}
                  theme={theme}
                  onThemeChange={setTheme}
                  onRefresh={loadDashboard}
                  onToast={addToast}
                />
              )}
            </>
          )}
        </main>
      </div>

      {toasts.length > 0 && (
        <div className="gr-toaststack gr">
          {toasts.map((t) => (
            <div key={t.id} className="gr-toast" role="status">
              <span className="gr-toast__icon">
                <Icon name="check" />
              </span>
              <span>{t.text}</span>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

export default App;
