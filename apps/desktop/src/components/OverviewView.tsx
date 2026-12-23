import { useState } from 'preact/hooks';
import { t, type Locale } from '../i18n';
import type { AuditEventRow, DetectReport, ProxyStatus, SpendSummary } from '../types';
import { IconCheck, IconCopy, IconTerminal } from './Icons';

interface Props {
  locale: Locale;
  detect: DetectReport | null;
  proxy: ProxyStatus;
  spend: SpendSummary;
  events: AuditEventRow[];
  onNavigate: (tab: string) => void;
}

function gaugeClass(ratio: number): string {
  if (ratio >= 1) return 'danger';
  if (ratio >= 0.8) return 'warn';
  return '';
}

export function OverviewView({ locale, detect, proxy, spend, events, onNavigate }: Props) {
  const [copied, setCopied] = useState(false);
  const port = proxy.port ?? detect?.proxy_port ?? 18080;
  const snippet = `NO_PROXY=127.0.0.1,localhost,::1 OPENAI_BASE_URL=http://127.0.0.1:${port}/openai/v1`;
  const sessRatio = spend.session_cap_usd > 0 ? spend.session_usd / spend.session_cap_usd : 0;
  const dayRatio = spend.daily_cap_usd > 0 ? spend.daily_usd / spend.daily_cap_usd : 0;
  const detectedHarnesses = (detect?.harnesses ?? []).filter((h) => h.installed);

  const handleCopy = () => {
    void navigator.clipboard?.writeText(snippet);
    setCopied(true);
    setTimeout(() => setCopied(false), 1600);
  };

  return (
    <div>
      <div class="page-header">
        <div>
          <h1 class="page-title">{t(locale, 'overviewTitle')}</h1>
          <p class="page-sub">{t(locale, 'overviewSub')}</p>
        </div>
        <span class="mono" style="color: var(--muted); font-size: 11.5px;">
          {detect ? `${detect.platform} · :${port}` : '—'}
        </span>
      </div>

      <div class="grid-asym">
        <section class="panel">
          <div class="panel-head">
            <div>
              <div class="eyebrow">{t(locale, 'spendGuardEyebrow')}</div>
              <h2 class="panel-title">{t(locale, 'spendGuardTitle')}</h2>
            </div>
            <span class="chip ok">{t(locale, 'hardCapArmed')}</span>
          </div>

          <div class="gauge">
            <div class="gauge-head">
              <span>{t(locale, 'sessionLabel')}</span>
              <span class="mono">
                <strong>${spend.session_usd.toFixed(2)}</strong> / ${spend.session_cap_usd.toFixed(2)}{' '}
                <span style="color: var(--accent); margin-left: 6px;">{(sessRatio * 100).toFixed(1)}%</span>
              </span>
            </div>
            <div class="gauge-track">
              <div class={`gauge-fill ${gaugeClass(sessRatio)}`} style={`width: ${Math.min(100, sessRatio * 100)}%`} />
            </div>
          </div>

          <div class="gauge" style="margin-bottom: 16px;">
            <div class="gauge-head">
              <span>{t(locale, 'dailyLabel')}</span>
              <span class="mono">
                <strong>${spend.daily_usd.toFixed(2)}</strong> / ${spend.daily_cap_usd.toFixed(2)}{' '}
                <span style="color: var(--accent); margin-left: 6px;">{(dayRatio * 100).toFixed(1)}%</span>
              </span>
            </div>
            <div class="gauge-track">
              <div class={`gauge-fill ${gaugeClass(dayRatio)}`} style={`width: ${Math.min(100, dayRatio * 100)}%`} />
            </div>
          </div>

          <div class="snippet-bar">
            <span style="font-size: 11.5px; color: var(--muted); white-space: nowrap;">{t(locale, 'proxyRoute')}</span>
            <code class="snippet-code">{snippet}</code>
            <button class="btn btn-sm" onClick={handleCopy}>
              {copied ? <IconCheck size={13} /> : <IconCopy size={13} />}
              {copied ? t(locale, 'copied') : t(locale, 'copy')}
            </button>
          </div>
        </section>

        <section class="panel">
          <div class="panel-head">
            <div>
              <div class="eyebrow">{t(locale, 'localAgentsEyebrow')}</div>
              <h2 class="panel-title">{t(locale, 'protectedHarnesses')}</h2>
            </div>
            <button class="link-btn" onClick={() => onNavigate('harnesses')}>{t(locale, 'manageAll')}</button>
          </div>
          <div class="quick-list">
            {detectedHarnesses.slice(0, 5).map((h) => (
              <div class="quick-row" key={h.id}>
                <div class="quick-icon"><IconTerminal size={13} /></div>
                <div style="min-width: 0; flex: 1;">
                  <div style="font-weight: 600; color: var(--text); font-size: 12.5px;">{h.name}</div>
                  {h.version && <div class="mono" style="font-size: 10.5px; color: var(--muted); overflow: hidden; text-overflow: ellipsis; white-space: nowrap;">{h.version}</div>}
                </div>
                <span class={`chip ${h.status === 'configured' ? 'ok' : ''}`}>
                  {h.status === 'configured' ? t(locale, 'badgeConfigured') : t(locale, 'badgeReady')}
                </span>
              </div>
            ))}
          </div>
        </section>
      </div>

      <section class="panel">
        <div class="panel-head">
          <div>
            <div class="eyebrow">{t(locale, 'auditEyebrow')}</div>
            <h2 class="panel-title">{t(locale, 'recentEvents')}</h2>
          </div>
          <span class="mono" style="font-size: 11.5px; color: var(--muted);">
            {events.length} events · :{port}
          </span>
        </div>
        <div style="overflow-x: auto;">
          <table class="data-table">
            <thead>
              <tr>
                <th>{t(locale, 'colTime')}</th>
                <th>{t(locale, 'colHarness')}</th>
                <th>{t(locale, 'colAction')}</th>
                <th>{t(locale, 'colModel')}</th>
                <th>{t(locale, 'colTokens')}</th>
                <th>{t(locale, 'colCost')}</th>
                <th>{t(locale, 'colStatus')}</th>
              </tr>
            </thead>
            <tbody>
              {events.map((ev, i) => (
                <tr key={`${ev.ts}-${i}`}>
                  <td class="mono">{ev.ts}</td>
                  <td style="color: var(--text); font-weight: 550;">{ev.harness}</td>
                  <td class="mono">{ev.action}</td>
                  <td class="mono">{ev.model}</td>
                  <td class="mono">{ev.tokens.toLocaleString()}</td>
                  <td class="mono">${ev.cost_usd.toFixed(2)}</td>
                  <td>
                    <span class={`chip ${ev.status === 'allowed' ? 'ok' : ev.status === 'warned' ? 'warn' : 'danger'}`}>
                      {ev.status === 'allowed'
                        ? t(locale, 'statusAllowed')
                        : ev.status === 'warned'
                          ? t(locale, 'statusWarned')
                          : t(locale, 'statusBlocked')}
                    </span>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </section>
    </div>
  );
}
