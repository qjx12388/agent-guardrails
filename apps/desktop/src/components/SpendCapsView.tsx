import { t, type Locale } from '../i18n';
import type { SpendSummary } from '../types';

interface Props {
  locale: Locale;
  spend: SpendSummary;
}

export function SpendCapsView({ locale, spend }: Props) {
  const maxModel = Math.max(0.01, ...spend.by_model.map((m) => m.usd));
  return (
    <div>
      <div class="page-header">
        <div>
          <h1 class="page-title">{t(locale, 'spendTitle')}</h1>
          <p class="page-sub">{t(locale, 'spendSub')}</p>
        </div>
        <span class="chip ok mono">${spend.daily_usd.toFixed(2)} / ${spend.daily_cap_usd.toFixed(2)}</span>
      </div>

      <div class="kpi-grid">
        <div class="kpi-box">
          <div class="eyebrow">{t(locale, 'sessionCap')}</div>
          <div class="kpi-val">${spend.session_cap_usd.toFixed(2)}</div>
        </div>
        <div class="kpi-box">
          <div class="eyebrow">{t(locale, 'dailyCap')}</div>
          <div class="kpi-val">${spend.daily_cap_usd.toFixed(2)}</div>
        </div>
        <div class="kpi-box">
          <div class="eyebrow">{t(locale, 'warnRatio')}</div>
          <div class="kpi-val" style="color: var(--warn);">{Math.round(spend.warn_ratio * 100)}%</div>
        </div>
        <div class="kpi-box">
          <div class="eyebrow">{t(locale, 'loopGuard')}</div>
          <div class="kpi-val" style="font-size: 15px;">{spend.loop_threshold}</div>
        </div>
      </div>

      <section class="panel">
        <div class="panel-head" style={spend.by_model.length === 0 ? 'margin-bottom: 0;' : undefined}>
          <h2 class="panel-title">{t(locale, 'modelBreakdown')}</h2>
          <span class="mono" style="font-size: 11.5px; color: var(--muted);">UTC daily bucket</span>
        </div>
        <div style="display: flex; flex-direction: column; gap: 14px;">
          {spend.by_model.map((m) => (
            <div key={m.model}>
              <div class="gauge-head">
                <span class="mono" style="color: var(--text);">{m.model}</span>
                <span class="mono">${m.usd.toFixed(2)}</span>
              </div>
              <div class="gauge-track">
                <div class="gauge-fill" style={`width: ${(m.usd / maxModel) * 100}%`} />
              </div>
            </div>
          ))}
        </div>
      </section>
    </div>
  );
}
