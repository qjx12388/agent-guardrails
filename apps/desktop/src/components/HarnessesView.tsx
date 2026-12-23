import { useState } from 'preact/hooks';
import { t, type Locale } from '../i18n';
import type { ConfigureReport, DetectReport, HarnessInfo } from '../types';
import { IconCheck, IconLock, IconRefresh, IconX } from './Icons';

interface Props {
  locale: Locale;
  detect: DetectReport | null;
  busy: boolean;
  onRescan: () => Promise<void>;
  onPreview: (ids: string[], allDetected: boolean, uninstall: boolean) => Promise<ConfigureReport | null>;
  onApply: (ids: string[], allDetected: boolean, uninstall: boolean) => Promise<void>;
}

function renderDiffLine(line: string, idx: number) {
  let cls = 'diff-line';
  if (line.includes('[REDACTED]')) cls += ' redact';
  else if (line.startsWith('+++') || line.startsWith('---') || line.startsWith('@@')) cls += ' hdr';
  else if (line.startsWith('+')) cls += ' add';
  else if (line.startsWith('-')) cls += ' del';
  return (
    <div class={cls} key={idx}>
      {line}
    </div>
  );
}

export function HarnessesView({ locale, detect, busy, onRescan, onPreview, onApply }: Props) {
  const [drawer, setDrawer] = useState<{
    title: string;
    ids: string[];
    allDetected: boolean;
    uninstall: boolean;
    report: ConfigureReport;
  } | null>(null);
  const [showMissing, setShowMissing] = useState(false);

  const harnesses = detect?.harnesses ?? [];
  const installed = harnesses.filter((h) => h.installed);
  const missing = harnesses.filter((h) => !h.installed);

  const openPreview = async (h: HarnessInfo | null, allDetected: boolean, uninstall: boolean) => {
    const ids = h ? [h.id] : [];
    const rep = await onPreview(ids, allDetected, uninstall);
    if (!rep) return;
    setDrawer({
      title: h ? h.id : 'all-detected',
      ids,
      allDetected,
      uninstall,
      report: rep,
    });
  };

  const confirmApply = async () => {
    if (!drawer) return;
    await onApply(drawer.ids, drawer.allDetected, drawer.uninstall);
    setDrawer(null);
  };

  return (
    <div>
      <div class="page-header">
        <div>
          <h1 class="page-title">{t(locale, 'harnessesTitle')}</h1>
          <p class="page-sub">
            {t(locale, 'harnessesSub', {
              detected: detect?.detected_count ?? 0,
              total: harnesses.length || 10,
            })}
          </p>
        </div>
        <div class="actions-row">
          <button class="btn" disabled={busy} onClick={() => void onRescan()}>
            <IconRefresh size={14} /> {t(locale, 'rescan')}
          </button>
          <button class="btn" disabled={busy || installed.length === 0} onClick={() => void openPreview(null, true, false)}>
            {t(locale, 'previewAll')}
          </button>
          <button class="btn btn-primary" disabled={busy || installed.length === 0} onClick={() => void onApply([], true, false)}>
            <IconCheck size={14} /> {t(locale, 'configureAll')}
          </button>
        </div>
      </div>

      <div class="summary-strip">
        <span>{t(locale, 'detectedLabel')}: <strong>{detect?.detected_count ?? 0}</strong></span>
        <span>·</span>
        <span>{t(locale, 'configuredLabel')}: <strong>{detect?.configured_count ?? 0}</strong></span>
        <span>·</span>
        <span>{t(locale, 'backupLabel')}: <strong>.aguard.bak (0600)</strong></span>
      </div>

      <div class={drawer ? 'drawer-layout' : ''}>
        <div>
          <div class="panel-head" style="margin-bottom: 10px;">
            <h2 class="panel-title">{t(locale, 'detectedSection')}</h2>
            <span class="mono" style="font-size: 11.5px; color: var(--muted);">
              {detect?.platform ?? 'darwin'} · :{detect?.proxy_port ?? 18080}
            </span>
          </div>

          <div class="harness-list">
            {installed.map((h) => (
              <div class={`harness-card ${drawer?.title === h.id ? 'selected' : ''}`} key={h.id}>
                <div class="harness-meta">
                  <div class="harness-top">
                    <span class="harness-name">{h.name}</span>
                    <span class={`chip ${h.status === 'configured' ? 'ok' : ''}`}>
                      <span class={`dot ${h.status === 'configured' ? 'ok' : ''}`} />
                      {h.status === 'configured' ? t(locale, 'badgeConfigured') : t(locale, 'badgeReady')}
                    </span>
                    <span class="chip mono" style="font-weight: 500;">{h.integration_mode}</span>
                  </div>
                  <div class="harness-path">{h.binary_path || h.app_bundle_path || h.config_path}</div>
                  {h.config_path && h.binary_path && (
                    <div class="harness-path" style="opacity: 0.85;">{h.config_path}</div>
                  )}
                </div>
                <div class="actions-row" style="flex-shrink: 0;">
                  {h.status === 'configured' ? (
                    <button class="btn btn-sm" disabled={busy} onClick={() => void openPreview(h, false, true)}>
                      {t(locale, 'revert')}
                    </button>
                  ) : (
                    <>
                      <button class="btn btn-sm" disabled={busy} onClick={() => void openPreview(h, false, false)}>
                        {t(locale, 'previewDiff')}
                      </button>
                      <button class="btn btn-primary btn-sm" disabled={busy} onClick={() => void onApply([h.id], false, false)}>
                        {t(locale, 'configure')}
                      </button>
                    </>
                  )}
                </div>
              </div>
            ))}
          </div>

          {missing.length > 0 && (
            <>
              <button class="collapsed-row" onClick={() => setShowMissing((s) => !s)}>
                <span>
                  {t(locale, 'notInstalledSection', { count: missing.length })} ({missing.map((m) => m.name).join(', ')})
                </span>
                <span class="mono">{showMissing ? '−' : '+'}</span>
              </button>
              {showMissing && (
                <div class="harness-list" style="margin-top: 8px;">
                  {missing.map((h) => (
                    <div class="harness-card" style="opacity: 0.72;" key={h.id}>
                      <div class="harness-meta">
                        <div class="harness-top">
                          <span class="harness-name">{h.name}</span>
                          <span class="chip">{t(locale, 'badgeNotInstalled')}</span>
                          <span class="chip mono">{h.integration_mode}</span>
                        </div>
                        <div class="harness-path">{h.config_path}</div>
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </>
          )}
        </div>

        {drawer && (
          <aside class="diff-drawer" aria-label={t(locale, 'diffDrawerTitle')}>
            <div class="panel-head">
              <h2 class="panel-title mono" style="font-size: 13px;">
                {t(locale, 'diffDrawerTitle')} — {drawer.title}
              </h2>
              <button class="btn btn-icon btn-sm" onClick={() => setDrawer(null)} aria-label={t(locale, 'cancel')}>
                <IconX size={14} />
              </button>
            </div>
            <div class="security-banner">
              <IconLock size={14} />
              <span>{t(locale, 'securityBanner')}</span>
            </div>

            {drawer.report.results.map((res) => (
              <div key={res.tool} style="margin-bottom: 14px;">
                <div class="panel-head" style="margin-bottom: 6px;">
                  <span class="mono" style="font-size: 11.5px; color: var(--text);">
                    {res.files?.[0] ?? res.tool}
                  </span>
                  <span class={`chip ${drawer.uninstall ? 'warn' : 'ok'}`}>{res.action}</span>
                </div>
                <div class="diff-box">
                  {(res.diff || '(no file edits — env instructions printed)')
                    .split('\n')
                    .map((line, idx) => renderDiffLine(line, idx))}
                </div>
                {res.notes && res.notes.length > 0 && (
                  <div style="margin-top: 6px; font-size: 11.5px; color: var(--muted);">
                    {res.notes[0]}
                  </div>
                )}
              </div>
            ))}

            <div style="display: flex; align-items: center; justify-content: space-between; gap: 10px; border-top: 1px solid var(--border); padding-top: 12px; margin-top: 6px;">
              <div style="min-width: 0;">
                <div class="eyebrow" style="margin-bottom: 1px;">{t(locale, 'backupPathLabel')}</div>
                <div class="mono" style="font-size: 11px; color: var(--muted); overflow: hidden; text-overflow: ellipsis; white-space: nowrap;">
                  {drawer.report.results[0]?.files?.[0] ? `${drawer.report.results[0].files[0]}.aguard.bak` : '~/.aguard/'}
                </div>
              </div>
              <div class="actions-row" style="flex-shrink: 0;">
                <button class="btn btn-sm" onClick={() => setDrawer(null)}>{t(locale, 'cancel')}</button>
                <button
                  class={`btn btn-sm ${drawer.uninstall ? 'btn-danger' : 'btn-primary'}`}
                  disabled={busy}
                  onClick={() => void confirmApply()}
                >
                  {drawer.uninstall ? t(locale, 'revert') : t(locale, 'applyChanges')}
                </button>
              </div>
            </div>
          </aside>
        )}
      </div>
    </div>
  );
}
