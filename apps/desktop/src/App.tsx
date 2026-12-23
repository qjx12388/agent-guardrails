import { useCallback, useEffect, useState } from 'preact/hooks';
import {
  getAuditEvents,
  getHistory,
  getProxyStatus,
  getSpend,
  harnessConfigure,
  harnessDetect,
  startProxy,
  stopProxy,
} from './api';
import { HarnessesView } from './components/HarnessesView';
import {
  IconGauge,
  IconGrid,
  IconHistory,
  IconNetwork,
  IconSettings,
  IconShield,
  IconTerminal,
  IconX,
} from './components/Icons';
import { OverviewView } from './components/OverviewView';
import { ProxyMcpView } from './components/ProxyMcpView';
import { SettingsView } from './components/SettingsView';
import { SnapshotsView } from './components/SnapshotsView';
import { SpendCapsView } from './components/SpendCapsView';
import { normalizeLocale, SUPPORTED_LOCALES, t, type Locale } from './i18n';
import type { AuditEventRow, ConfigureReport, DetectReport, ProxyStatus, SnapshotItem, SpendSummary } from './types';

type Tab = 'overview' | 'harnesses' | 'spend' | 'snapshots' | 'proxy' | 'settings';
export type ThemeMode = 'system' | 'dark' | 'light' | 'amber-console' | 'high-contrast';

const VALID_THEMES: ThemeMode[] = ['system', 'dark', 'light', 'amber-console', 'high-contrast'];

function initialTheme(): ThemeMode {
  try {
    const q = new URLSearchParams(window.location.search).get('theme');
    if (q && VALID_THEMES.includes(q as ThemeMode)) return q as ThemeMode;
    const saved = window.localStorage.getItem('aguard.theme');
    if (saved && VALID_THEMES.includes(saved as ThemeMode)) return saved as ThemeMode;
  } catch {}
  return 'dark';
}

function resolveTheme(mode: ThemeMode): Exclude<ThemeMode, 'system'> {
  if (mode !== 'system') return mode;
  return typeof window !== 'undefined' && window.matchMedia?.('(prefers-color-scheme: dark)').matches
    ? 'dark'
    : 'light';
}

function parseHashTab(): Tab {
  const h = window.location.hash.replace(/^#\/?/, '').toLowerCase();
  if (h === 'harnesses' || h === 'spend' || h === 'snapshots' || h === 'proxy' || h === 'settings') {
    return h;
  }
  return 'overview';
}

function initialLocale(): Locale {
  try {
    const saved = window.localStorage.getItem('aguard.locale');
    if (saved) return normalizeLocale(saved);
  } catch {}
  return normalizeLocale(typeof navigator !== 'undefined' ? navigator.language : 'en');
}

export function App() {
  const [tab, setTab] = useState<Tab>(parseHashTab);
  const [locale, setLocale] = useState<Locale>(initialLocale);
  const [theme, setTheme] = useState<ThemeMode>(initialTheme);
  const [detect, setDetect] = useState<DetectReport | null>(null);
  const [proxy, setProxy] = useState<ProxyStatus>({ running: false, port: 18080 });
  const [spend, setSpend] = useState<SpendSummary>({
    session_usd: 0,
    session_cap_usd: 10,
    daily_usd: 0,
    daily_cap_usd: 25,
    warn_ratio: 0.8,
    loop_threshold: '3 calls / 60s',
    by_model: [],
  });
  const [events, setEvents] = useState<AuditEventRow[]>([]);
  const [snapshots, setSnapshots] = useState<SnapshotItem[]>([]);
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<{ kind: 'ok' | 'err'; msg: string } | null>(null);

  useEffect(() => {
    const apply = () => document.documentElement.setAttribute('data-theme', resolveTheme(theme));
    apply();
    try {
      window.localStorage.setItem('aguard.theme', theme);
    } catch {}
    if (theme !== 'system' || !window.matchMedia) return;
    const mq = window.matchMedia('(prefers-color-scheme: dark)');
    mq.addEventListener('change', apply);
    return () => mq.removeEventListener('change', apply);
  }, [theme]);

  useEffect(() => {
    document.documentElement.lang = locale;
    try {
      window.localStorage.setItem('aguard.locale', locale);
    } catch {}
  }, [locale]);

  useEffect(() => {
    const onHash = () => setTab(parseHashTab());
    window.addEventListener('hashchange', onHash);
    return () => window.removeEventListener('hashchange', onHash);
  }, []);

  const navigate = useCallback((next: string) => {
    const safe = (['overview', 'harnesses', 'spend', 'snapshots', 'proxy', 'settings'].includes(next)
      ? next
      : 'overview') as Tab;
    setTab(safe);
    window.location.hash = safe;
  }, []);

  const refreshAll = useCallback(async () => {
    const [d, p, sp, ev, sn] = await Promise.all([
      harnessDetect(18080),
      getProxyStatus(),
      getSpend(),
      getAuditEvents(),
      getHistory(),
    ]);
    setDetect(d);
    setProxy(p);
    setSpend(sp);
    setEvents(ev);
    setSnapshots(sn);
  }, []);

  useEffect(() => {
    void refreshAll().catch((e) => setNotice({ kind: 'err', msg: String(e) }));
  }, [refreshAll]);

  const handlePreview = async (ids: string[], allDetected: boolean, uninstall: boolean): Promise<ConfigureReport | null> => {
    setBusy(true);
    try {
      return await harnessConfigure(ids, allDetected, true, uninstall, proxy.port ?? 18080);
    } catch (e) {
      setNotice({ kind: 'err', msg: String(e) });
      return null;
    } finally {
      setBusy(false);
    }
  };

  const handleApply = async (ids: string[], allDetected: boolean, uninstall: boolean) => {
    setBusy(true);
    try {
      await harnessConfigure(ids, allDetected, false, uninstall, proxy.port ?? 18080);
      const nextDetect = await harnessDetect(proxy.port ?? 18080);
      setDetect(nextDetect);
      setNotice({ kind: 'ok', msg: uninstall ? t(locale, 'revertSuccess') : t(locale, 'actionSuccess') });
    } catch (e) {
      setNotice({ kind: 'err', msg: String(e) });
    } finally {
      setBusy(false);
    }
  };

  const handleToggleProxy = async () => {
    setBusy(true);
    try {
      const next = proxy.running ? await stopProxy() : await startProxy(proxy.port ?? 18080);
      setProxy(next);
    } catch (e) {
      setNotice({ kind: 'err', msg: String(e) });
    } finally {
      setBusy(false);
    }
  };

  const navItems: { id: Tab; label: string; icon: preact.JSX.Element; badge?: number }[] = [
    { id: 'overview', label: t(locale, 'navOverview'), icon: <IconGrid size={15} /> },
    { id: 'harnesses', label: t(locale, 'navHarnesses'), icon: <IconTerminal size={15} />, badge: detect?.detected_count },
    { id: 'spend', label: t(locale, 'navSpend'), icon: <IconGauge size={15} /> },
    { id: 'snapshots', label: t(locale, 'navSnapshots'), icon: <IconHistory size={15} /> },
    { id: 'proxy', label: t(locale, 'navProxy'), icon: <IconNetwork size={15} /> },
    { id: 'settings', label: t(locale, 'navSettings'), icon: <IconSettings size={15} /> },
  ];

  return (
    <div class="shell">
      <aside class="sidebar">
        <div class="brand">
          <div class="brand-mark"><IconShield size={16} /></div>
          <div>
            <div class="brand-title">AgentGuardrails</div>
            <div class="brand-sub">{t(locale, 'brandSub')}</div>
          </div>
        </div>

        <nav class="nav-list" aria-label="Primary">
          {navItems.map((item) => (
            <button
              key={item.id}
              class={`nav-item ${tab === item.id ? 'active' : ''}`}
              onClick={() => navigate(item.id)}
            >
              {item.icon}
              <span>{item.label}</span>
              {typeof item.badge === 'number' && <span class="nav-badge">{item.badge}</span>}
            </button>
          ))}
        </nav>

        <div class="sidebar-foot">
          <span class="dot ok" />
          <span>v1.1.1 · {t(locale, 'cowReady')}</span>
        </div>
      </aside>

      <div class="main-col">
        <header class="topbar">
          <div class="topbar-left">
            <span class="topbar-crumb">AgentGuardrails</span>
            <span class="topbar-sep">/</span>
            <span class={`proxy-pill ${proxy.running ? 'running' : ''}`}>
              <span class={`dot ${proxy.running ? 'ok' : ''}`} />
              {proxy.running
                ? `${t(locale, 'proxyActive')} (:${proxy.port ?? 18080})`
                : t(locale, 'proxyStopped')}
            </span>
          </div>
          <div class="topbar-right">
            <select
              class="lang-select"
              aria-label={t(locale, 'langLabel')}
              value={locale}
              onChange={(e) => setLocale(normalizeLocale((e.currentTarget as HTMLSelectElement).value))}
            >
              {SUPPORTED_LOCALES.map((opt) => (
                <option key={opt.code} value={opt.code}>
                  {opt.label}
                </option>
              ))}
            </select>
            <select
              class="lang-select"
              aria-label={t(locale, 'themeLabel')}
              value={theme}
              onChange={(e) => setTheme((e.currentTarget as HTMLSelectElement).value as ThemeMode)}
            >
              <option value="system">{t(locale, 'themeSystem')}</option>
              <option value="dark">{t(locale, 'themeDark')}</option>
              <option value="light">{t(locale, 'themeLight')}</option>
              <option value="amber-console">{t(locale, 'themeAmber')}</option>
              <option value="high-contrast">{t(locale, 'themeHighContrast')}</option>
            </select>
          </div>
        </header>

        <main class="content">
          {notice && (
            <div class={`banner-msg ${notice.kind}`}>
              <span>{notice.msg}</span>
              <button class="btn btn-icon btn-sm" onClick={() => setNotice(null)} aria-label="Dismiss">
                <IconX size={13} />
              </button>
            </div>
          )}

          {tab === 'overview' && (
            <OverviewView
              locale={locale}
              detect={detect}
              proxy={proxy}
              spend={spend}
              events={events}
              onNavigate={navigate}
            />
          )}
          {tab === 'harnesses' && (
            <HarnessesView
              locale={locale}
              detect={detect}
              busy={busy}
              onRescan={async () => {
                setBusy(true);
                try {
                  setDetect(await harnessDetect(proxy.port ?? 18080));
                } finally {
                  setBusy(false);
                }
              }}
              onPreview={handlePreview}
              onApply={handleApply}
            />
          )}
          {tab === 'spend' && <SpendCapsView locale={locale} spend={spend} />}
          {tab === 'snapshots' && (
            <SnapshotsView
              locale={locale}
              snapshots={snapshots}
              spend={spend}
              onNotice={(kind, msg) => setNotice({ kind, msg })}
            />
          )}
          {tab === 'proxy' && (
            <ProxyMcpView locale={locale} proxy={proxy} onToggleProxy={handleToggleProxy} />
          )}
          {tab === 'settings' && (
            <SettingsView
              locale={locale}
              theme={theme}
              onLocale={setLocale}
              onTheme={setTheme}
              onNotice={(kind, msg) => setNotice({ kind, msg })}
            />
          )}
        </main>
      </div>
    </div>
  );
}
