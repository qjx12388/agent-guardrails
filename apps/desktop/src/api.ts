import { invoke } from '@tauri-apps/api/core';
import type {
  AuditEventRow,
  CliInstallStatus,
  ConfigureReport,
  DetectReport,
  DoctorReport,
  ProxyStatus,
  SnapshotItem,
  SpendSummary,
} from './types';

type MockModule = typeof import('./mock');

function inTauri(): boolean {
  return typeof window !== 'undefined' && '__TAURI_INTERNALS__' in window;
}

let mockModPromise: Promise<MockModule> | null = null;
let mockState: DetectReport | null = null;
let mockProxy: ProxyStatus = { running: true, port: 18080, base_url: 'http://127.0.0.1:18080' };

async function loadMock(): Promise<{ mod: MockModule; state: DetectReport }> {
  if (!mockModPromise) {
    mockModPromise = import('./mock');
  }
  const mod = await mockModPromise;
  if (!mockState) {
    mockState = structuredClone(mod.mockDetectReport);
  }
  return { mod, state: mockState };
}

export async function harnessDetect(port = 18080): Promise<DetectReport> {
  if (!inTauri()) {
    const { state } = await loadMock();
    return structuredClone(state);
  }
  return invoke<DetectReport>('harness_detect', { port });
}

export async function harnessConfigure(
  ids: string[],
  allDetected: boolean,
  dryRun: boolean,
  uninstall: boolean,
  port = 18080,
): Promise<ConfigureReport> {
  if (!inTauri()) {
    const { mod, state } = await loadMock();
    const targets = allDetected ? state.harnesses.filter((h) => h.installed).map((h) => h.id) : ids;
    const rep = mod.mockConfigurePreview(targets, dryRun, uninstall);
    if (!dryRun) {
      mockState = {
        ...state,
        harnesses: state.harnesses.map((h) =>
          targets.includes(h.id) && h.installed
            ? { ...h, status: uninstall ? 'not_configured' : 'configured' }
            : h,
        ),
      };
      mockState.configured_count = mockState.harnesses.filter((h) => h.status === 'configured').length;
    }
    return rep;
  }
  return invoke<ConfigureReport>('harness_configure', {
    ids,
    allDetected,
    dryRun,
    uninstall,
    port,
  });
}

export async function getProxyStatus(): Promise<ProxyStatus> {
  if (!inTauri()) return { ...mockProxy };
  const res = await invoke<ProxyStatus>('get_proxy_status');
  if (!res.port && res.base_url) {
    try {
      const parsed = Number(new URL(res.base_url).port);
      if (parsed > 0) return { ...res, port: parsed };
    } catch {}
  }
  return { ...res, port: res.port ?? 18080 };
}

export async function startProxy(port = 18080): Promise<ProxyStatus> {
  if (!inTauri()) {
    mockProxy = { running: true, port, base_url: `http://127.0.0.1:${port}` };
    return { ...mockProxy };
  }
  const res = await invoke<ProxyStatus>('proxy_start', { port });
  if (!res.port && res.base_url) {
    try {
      const parsed = Number(new URL(res.base_url).port);
      if (parsed > 0) return { ...res, port: parsed };
    } catch {}
  }
  return { ...res, port: res.port ?? port };
}

export async function stopProxy(): Promise<ProxyStatus> {
  if (!inTauri()) {
    mockProxy = { running: false, port: mockProxy.port ?? 18080 };
    return { ...mockProxy };
  }
  return invoke<ProxyStatus>('proxy_stop');
}

export async function getSpend(): Promise<SpendSummary> {
  if (!inTauri()) return (await loadMock()).mod.mockSpend;
  const fallback: SpendSummary = {
    session_usd: 0,
    session_cap_usd: 10,
    daily_usd: 0,
    daily_cap_usd: 25,
    warn_ratio: 0.8,
    loop_threshold: '3 calls / 60s',
    by_model: [],
  };
  const [spendRes, policyRes] = await Promise.allSettled([
    invoke<Record<string, unknown>>('get_spend', {}),
    invoke<Record<string, unknown>>('get_policy', {}),
  ]);
  if (policyRes.status === 'fulfilled' && Array.isArray(policyRes.value.fields)) {
    const map = new Map<string, unknown>();
    for (const f of policyRes.value.fields as Record<string, unknown>[]) {
      if (typeof f.key === 'string') map.set(f.key, f.value);
    }
    const maxSess = Number(map.get('max_session_usd'));
    const maxDay = Number(map.get('max_day_usd'));
    const warn = Number(map.get('warn_ratio'));
    const loopThresh = Number(map.get('loop_repeat_threshold'));
    if (Number.isFinite(maxSess) && maxSess > 0) fallback.session_cap_usd = maxSess;
    if (Number.isFinite(maxDay) && maxDay > 0) fallback.daily_cap_usd = maxDay;
    if (Number.isFinite(warn) && warn > 0 && warn <= 1) fallback.warn_ratio = warn;
    if (Number.isFinite(loopThresh) && loopThresh > 0) fallback.loop_threshold = `${loopThresh} calls / 60s`;
  }
  if (spendRes.status !== 'fulfilled') return fallback;
  const raw = spendRes.value;
  const total =
    raw.total_cost_nd != null
      ? Number(raw.total_cost_nd) / 1e9
      : Number(raw.total_usd ?? raw.spend_usd ?? 0);
  let byModel: { model: string; usd: number }[] = [];
  if (Array.isArray(raw.breakdown)) {
    byModel = (raw.breakdown as Record<string, unknown>[])
      .map((b) => ({
        model: String(b.model ?? 'unknown'),
        usd: b.cost_nd != null ? Number(b.cost_nd) / 1e9 : Number(b.usd ?? 0),
      }))
      .sort((a, b) => b.usd - a.usd);
  } else if (Array.isArray(raw.by_model)) {
    byModel = raw.by_model as { model: string; usd: number }[];
  }
  return {
    ...fallback,
    session_usd: total,
    daily_usd: total,
    by_model: byModel,
  };
}

export async function getHistory(): Promise<SnapshotItem[]> {
  if (!inTauri()) return (await loadMock()).mod.mockSnapshots;
  try {
    const raw = await invoke<Record<string, unknown>>('get_history', { limit: 25 });
    const list = (raw.snapshots ?? raw.items ?? []) as Record<string, unknown>[];
    return list.map((s) => ({
      id: String(s.ID ?? s.id ?? ''),
      label: String(s.Trigger ?? s.label ?? 'snapshot'),
      created_at: String(s.CreatedAt ?? s.created_at ?? ''),
      files_changed: Number(s.FileCount ?? s.files_changed ?? s.file_count ?? 0),
      bytes: Number(s.ApparentBytes ?? s.bytes ?? s.total_bytes ?? 0),
      backend: String(s.CowBackend ?? s.backend ?? s.cow_backend ?? 'auto'),
      repo_path: typeof (s.RepoPath ?? s.repo_path) === 'string' ? String(s.RepoPath ?? s.repo_path) : undefined,
    }));
  } catch {
    return [];
  }
}

export async function getSnapshotDiff(snapshotId: string, repo?: string): Promise<string> {
  if (!inTauri()) return (await loadMock()).mod.mockDiffText;
  try {
    const raw = await invoke<Record<string, unknown>>('get_snapshot_diff', { snapshotId, repo });
    if (typeof raw.diff === 'string' && raw.diff.trim() !== '') return raw.diff;
    if (Array.isArray(raw.changes)) {
      if (raw.changes.length === 0) return 'Working tree matches snapshot (0 changes).';
      return (raw.changes as Record<string, unknown>[])
        .map((ch) => {
          if (typeof ch.diff_text === 'string' && ch.diff_text.trim() !== '') {
            return ch.diff_text.trimEnd();
          }
          const kind = String(ch.kind ?? 'modified');
          const rel = String(ch.rel_path ?? '');
          const binNote = ch.is_binary ? ' (binary)' : '';
          return `--- ${rel}\n+++ ${rel}\n@@ [${kind}]${binNote} @@`;
        })
        .join('\n\n');
    }
    return JSON.stringify(raw, null, 2);
  } catch (e) {
    return String(e);
  }
}

export async function runUndo(
  snapshotId: string,
  dryRun: boolean,
  repo?: string,
): Promise<{ ok: boolean; output: string }> {
  if (!inTauri()) {
    return { ok: true, output: dryRun ? `Dry-run: would restore ${snapshotId}` : `Restored ${snapshotId}` };
  }
  return invoke<{ ok: boolean; output: string }>('run_undo', { snapshotId, dryRun, repo });
}

export async function getAuditEvents(): Promise<AuditEventRow[]> {
  if (!inTauri()) return (await loadMock()).mod.mockAuditEvents;
  try {
    const rows = await invoke<Record<string, unknown>[]>('get_logs', { errorsOnly: false });
    return rows.slice(0, 12).map((r) => {
      const data = (r.data ?? r.fields) as Record<string, unknown> | undefined;
      const inTok = Number(data?.input_tokens ?? 0);
      const outTok = Number(data?.output_tokens ?? 0);
      const tokens = Number(data?.tokens ?? inTok + outTok);
      const costUsd = data?.cost_nd != null ? Number(data.cost_nd) / 1e9 : Number(data?.cost_usd ?? 0);
      return {
        ts: String(r.ts ?? '').slice(11, 19) || '--:--:--',
        harness: String(r.component ?? 'proxy'),
        action: String(r.event_type ?? r.event ?? r.message ?? 'event'),
        model: String(data?.model ?? '—'),
        tokens,
        cost_usd: costUsd,
        status: r.severity === 'error' ? 'blocked' : r.severity === 'warn' ? 'warned' : 'allowed',
      };
    });
  } catch {
    return [];
  }
}

export async function runDoctor(): Promise<DoctorReport> {
  if (!inTauri()) {
    return {
      healthy: true,
      checks: {
        proxy_loopback_only: { ok: true, detail: '127.0.0.1:18080' },
        sqlite_wal: { ok: true, detail: 'quick_check ok' },
        cow_backend: { ok: true, detail: 'apfs_clonefile' },
      },
    };
  }
  return invoke<DoctorReport>('run_doctor');
}

export async function getCliStatus(): Promise<CliInstallStatus> {
  if (!inTauri()) return (await loadMock()).mod.mockCliStatus;
  return invoke<CliInstallStatus>('get_cli_install_status');
}

export async function installCliSymlink(): Promise<CliInstallStatus> {
  if (!inTauri()) return { ...(await loadMock()).mod.mockCliStatus, installed: true, in_path: true };
  return invoke<CliInstallStatus>('install_cli_symlink');
}
