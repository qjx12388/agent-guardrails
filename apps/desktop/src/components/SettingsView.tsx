import { useEffect, useState } from 'preact/hooks';
import { getCliStatus, installCliSymlink, runDoctor } from '../api';
import type { ThemeMode } from '../App';
import { SUPPORTED_LOCALES, t, type Locale, type MessageKey } from '../i18n';
import type { CliInstallStatus, DoctorReport } from '../types';

interface Props {
  locale: Locale;
  theme: ThemeMode;
  onLocale: (l: Locale) => void;
  onTheme: (th: ThemeMode) => void;
  onNotice: (kind: 'ok' | 'err', msg: string) => void;
}

const THEME_SWATCHES: { id: ThemeMode; labelKey: MessageKey; dots: [string, string, string] }[] = [
  { id: 'system', labelKey: 'themeSystem', dots: ['#0e1116', '#f7f8fa', '#10b981'] },
  { id: 'dark', labelKey: 'themeDark', dots: ['#0e1116', '#151a22', '#10b981'] },
  { id: 'light', labelKey: 'themeLight', dots: ['#f7f8fa', '#ffffff', '#059669'] },
  { id: 'amber-console', labelKey: 'themeAmber', dots: ['#13110e', '#1b1814', '#f59e0b'] },
  { id: 'high-contrast', labelKey: 'themeHighContrast', dots: ['#080b10', '#182030', '#34d399'] },
];

export function SettingsView({ locale, theme, onLocale, onTheme, onNotice }: Props) {
  const [cli, setCli] = useState<CliInstallStatus | null>(null);
  const [doc, setDoc] = useState<DoctorReport | null>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    void getCliStatus().then(setCli).catch(() => {});
  }, []);

  const linkCli = async () => {
    setBusy(true);
    try {
      const next = await installCliSymlink();
      setCli(next);
      onNotice('ok', `aguard linked to ${next.target_path}`);
    } catch (e) {
      onNotice('err', String(e));
    } finally {
      setBusy(false);
    }
  };

  const checkDoctor = async () => {
    setBusy(true);
    try {
      const d = await runDoctor();
      setDoc(d);
    } catch (e) {
      onNotice('err', String(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div>
      <div class="page-header">
        <div>
          <h1 class="page-title">{t(locale, 'settingsTitle')}</h1>
          <p class="page-sub">{t(locale, 'settingsSub')}</p>
        </div>
      </div>

      <div class="grid-asym">
        <section class="panel">
          <div class="panel-head">
            <h2 class="panel-title">{t(locale, 'appearanceTitle')}</h2>
          </div>
          <div style="display: flex; flex-direction: column; gap: 16px;">
            <div>
              <div class="eyebrow" style="margin-bottom: 8px;">{t(locale, 'themeLabel')}</div>
              <div class="theme-grid" role="radiogroup" aria-label={t(locale, 'themeLabel')}>
                {THEME_SWATCHES.map((sw) => (
                  <button
                    key={sw.id}
                    type="button"
                    role="radio"
                    aria-checked={theme === sw.id}
                    class={`theme-swatch ${theme === sw.id ? 'active' : ''}`}
                    onClick={() => onTheme(sw.id)}
                  >
                    <span class="swatch-dots" aria-hidden="true">
                      <span class="swatch-dot" style={`background:${sw.dots[0]}`} />
                      <span class="swatch-dot" style={`background:${sw.dots[1]}`} />
                      <span class="swatch-dot" style={`background:${sw.dots[2]}`} />
                    </span>
                    <span>{t(locale, sw.labelKey)}</span>
                  </button>
                ))}
              </div>
            </div>
            <div style="display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap;">
              <span>{t(locale, 'langLabel')}</span>
              <div class="actions-row">
                {SUPPORTED_LOCALES.map((opt) => (
                  <button
                    key={opt.code}
                    class={`btn btn-sm ${locale === opt.code ? 'btn-primary' : ''}`}
                    onClick={() => onLocale(opt.code)}
                  >
                    {opt.label}
                  </button>
                ))}
              </div>
            </div>
          </div>
        </section>

        <section class="panel">
          <div class="panel-head">
            <div>
              <h2 class="panel-title">{t(locale, 'cliTitle')}</h2>
              <p style="margin: 3px 0 0; font-size: 12px; color: var(--muted);">{t(locale, 'cliSub')}</p>
            </div>
            <span class={`chip ${cli?.installed ? 'ok' : 'warn'}`}>
              {cli?.installed ? t(locale, 'cliInstalled') : t(locale, 'cliMissing')}
            </span>
          </div>
          {cli && (
            <div class="mono" style="font-size: 11.5px; color: var(--muted); margin-bottom: 12px;">
              {cli.target_path}
            </div>
          )}
          <button class="btn btn-primary btn-sm" disabled={busy} onClick={() => void linkCli()}>
            {t(locale, 'installCli')}
          </button>
        </section>
      </div>

      <section class="panel">
        <div class="panel-head">
          <h2 class="panel-title">{t(locale, 'doctorTitle')}</h2>
          <button class="btn btn-sm" disabled={busy} onClick={() => void checkDoctor()}>
            {t(locale, 'runDoctor')}
          </button>
        </div>
        {doc && (
          <div>
            <span class={`chip ${doc.healthy ? 'ok' : 'warn'}`} style="margin-bottom: 10px;">
              {doc.healthy ? t(locale, 'healthy') : t(locale, 'checkRequired')}
            </span>
            <div class="diff-box" style="padding: 10px 12px;">
              <div class="diff-line">{JSON.stringify(doc.checks, null, 2)}</div>
            </div>
          </div>
        )}
      </section>
    </div>
  );
}
