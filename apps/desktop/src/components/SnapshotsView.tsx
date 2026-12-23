import { useEffect, useState } from 'preact/hooks';
import { getSnapshotDiff, runUndo } from '../api';
import { t, type Locale } from '../i18n';
import type { SnapshotItem, SpendSummary } from '../types';

interface Props {
  locale: Locale;
  snapshots: SnapshotItem[];
  spend: SpendSummary;
  onNotice: (kind: 'ok' | 'err', msg: string) => void;
}

function fmtBytes(n: number): string {
  if (n >= 1024 * 1024) return `${(n / (1024 * 1024)).toFixed(1)} MB`;
  if (n >= 1024) return `${Math.round(n / 1024)} KB`;
  return `${n} B`;
}

export function SnapshotsView({ locale, snapshots, spend, onNotice }: Props) {
  const [selectedId, setSelectedId] = useState<string>(snapshots[0]?.id ?? '');
  const [diffText, setDiffText] = useState<string>('');
  const [busy, setBusy] = useState(false);

  const selected = snapshots.find((s) => s.id === selectedId) ?? snapshots[0];

  useEffect(() => {
    const target = selected?.id ?? '';
    if (!target) {
      setDiffText('');
      return;
    }
    if (selectedId !== target) setSelectedId(target);
    void getSnapshotDiff(target, selected?.repo_path).then(setDiffText);
  }, [selected?.id, selected?.repo_path, selectedId]);

  const handleUndo = async (dryRun: boolean) => {
    if (!selected) return;
    setBusy(true);
    try {
      const res = await runUndo(selected.id, dryRun, selected.repo_path);
      onNotice('ok', res.output || `${dryRun ? 'Dry-run' : 'Undo'} complete for ${selected.id}`);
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
          <h1 class="page-title">{t(locale, 'snapshotsTitle')}</h1>
          <p class="page-sub">{t(locale, 'snapshotsSub')}</p>
        </div>
        <span class="chip ok mono">{t(locale, 'checkpointsBadge', { count: snapshots.length })}</span>
      </div>

      <div class="split-view">
        <section class="panel">
          <div class="panel-head">
            <h2 class="panel-title">{t(locale, 'navSnapshots')}</h2>
            <span class="mono" style="font-size: 11px; color: var(--muted);">
              {selected?.backend || snapshots[0]?.backend || 'auto'}
            </span>
          </div>
          {snapshots.length === 0 ? (
            <p style="color: var(--muted);">{t(locale, 'noSnapshots')}</p>
          ) : (
            snapshots.map((s) => (
              <button
                class={`snap-item ${s.id === selectedId ? 'active' : ''}`}
                key={s.id}
                onClick={() => setSelectedId(s.id)}
              >
                <div style="display: flex; justify-content: space-between; align-items: center; gap: 8px;">
                  <span class="mono" style="color: var(--accent); font-weight: 600;">{s.id}</span>
                  <span class="chip">{s.files_changed} files</span>
                </div>
                <div style="font-weight: 600; font-size: 13px;">{s.label}</div>
                <div class="mono" style="font-size: 11px; color: var(--muted);">
                  {s.created_at} · {fmtBytes(s.bytes)}
                </div>
              </button>
            ))
          )}
        </section>

        <div style="display: flex; flex-direction: column; gap: 18px;">
          <section class="panel">
            <div class="panel-head">
              <div>
                <h2 class="panel-title">{t(locale, 'inlineDiff')}</h2>
                <div class="mono" style="font-size: 11px; color: var(--muted);">{selectedId || '—'}</div>
              </div>
              <div class="actions-row">
                <button class="btn btn-sm" disabled={busy || !selectedId} onClick={() => void handleUndo(true)}>
                  {t(locale, 'dryRunUndo')}
                </button>
                <button class="btn btn-primary btn-sm" disabled={busy || !selectedId} onClick={() => void handleUndo(false)}>
                  {t(locale, 'restoreCheckpoint')}
                </button>
              </div>
            </div>
            <div class="diff-box">
              {(diffText || t(locale, 'noSnapshots')).split('\n').map((line, i) => {
                let cls = 'diff-line';
                if (line.startsWith('+++') || line.startsWith('---') || line.startsWith('@@')) cls += ' hdr';
                else if (line.startsWith('+')) cls += ' add';
                else if (line.startsWith('-')) cls += ' del';
                return <div class={cls} key={i}>{line}</div>;
              })}
            </div>
          </section>

          <section class="panel">
            <div class="panel-head" style={spend.by_model.length === 0 ? 'margin-bottom: 0;' : undefined}>
              <h2 class="panel-title">{t(locale, 'modelBreakdown')}</h2>
              <span class="mono" style="color: var(--accent); font-size: 11.5px;">
                ${spend.daily_usd.toFixed(2)} / ${spend.daily_cap_usd.toFixed(2)}
              </span>
            </div>
            {spend.by_model.map((m) => (
              <div class="gauge" key={m.model} style="margin-bottom: 10px;">
                <div class="gauge-head">
                  <span class="mono">{m.model}</span>
                  <span class="mono">${m.usd.toFixed(2)}</span>
                </div>
                <div class="gauge-track">
                  <div class="gauge-fill" style={`width: ${Math.min(100, (m.usd / Math.max(0.01, spend.daily_usd)) * 100)}%`} />
                </div>
              </div>
            ))}
          </section>
        </div>
      </div>
    </div>
  );
}
