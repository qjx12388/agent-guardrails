import { invoke } from '@tauri-apps/api/core';
import {
  mockAuditEvents,
  mockCliStatus,
  mockConfigurePreview,
  mockDetectReport,
  mockDiffText,
  mockSnapshots,
  mockSpend,
} from './mock';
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

function inTauri(): boolean {
  return typeof window !== 'undefined' && '__TAURI_INTERNALS__' in window;
}

let mockState: DetectReport = structuredClone(mockDetectReport);
let mockProxy: ProxyStatus = { running: true, port: 18080, base_url: 'http://127.0.0.1:18080' };

export async function harnessDetect(port = 18080): Promise<DetectReport> {
  if (!inTauri()) return structuredClone(mockState);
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
    const targets = allDetected ? mockState.harnesses.filter((h) => h.installed).map((h) => h.id) : ids;
    const rep = mockConfigurePreview(targets, dryRun, uninstall);
    if (!dryRun) {
      mockState = {
        ...mockState,
        harnesses: mockState.harnesses.map((h) =>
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
  return invoke<ProxyStatus>('get_proxy_status');
}

export async function startProxy(port = 18080): Promise<ProxyStatus> {
  if (!inTauri()) {
    mockProxy = { running: true, port, base_url: `http://127.0.0.1:${port}` };
    return { ...mockProxy };
  }
  return invoke<ProxyStatus>('proxy_start', { port });
}

export async function stopProxy(): Promise<ProxyStatus> {
  if (!inTauri()) {
    mockProxy = { running: false, port: mockProxy.port ?? 18080 };
    return { ...mockProxy };
  }
  return invoke<ProxyStatus>('proxy_stop');
}

export async function getSpend(): Promise<SpendSummary> {
  if (!inTauri()) return mockSpend;
  try {
    const raw = await invoke<Record<string, unknown>>('get_spend', {});
    const total = Number(raw.total_usd ?? raw.spend_usd ?? 0);
    return {
      ...mockSpend,
      session_usd: total,
      daily_usd: total,
      by_model: Array.isArray(raw.by_model) ? (raw.by_model as { model: string; usd: number }[]) : [],
    };
  } catch {
    return { ...mockSpend, session_usd: 0, daily_usd: 0, by_model: [] };
  }
}

export async function getHistory(): Promise<SnapshotItem[]> {
  if (!inTauri()) return mockSnapshots;
  try {
    const raw = await invoke<Record<string, unknown>>('get_history', { limit: 25 });
    const list = (raw.snapshots ?? raw.items ?? []) as Record<string, unknown>[];
    return list.map((s) => ({
      id: String(s.id ?? ''),
      label: String(s.label ?? 'snapshot'),
      created_at: String(s.created_at ?? ''),
      files_changed: Number(s.files_changed ?? s.file_count ?? 0),
      bytes: Number(s.bytes ?? s.total_bytes ?? 0),
      backend: String(s.backend ?? s.cow_backend ?? 'auto'),
    }));
  } catch {
    return [];
  }
}

export async function getSnapshotDiff(snapshotId: string): Promise<string> {
  if (!inTauri()) return mockDiffText;
  try {
    const raw = await invoke<Record<string, unknown>>('get_snapshot_diff', { snapshotId });
    return String(raw.diff ?? JSON.stringify(raw, null, 2));
  } catch (e) {
    return String(e);
  }
}

export async function runUndo(snapshotId: string, dryRun: boolean): Promise<{ ok: boolean; output: string }> {
  if (!inTauri()) {
    return { ok: true, output: dryRun ? `Dry-run: would restore ${snapshotId}` : `Restored ${snapshotId}` };
  }
  return invoke<{ ok: boolean; output: string }>('run_undo', { snapshotId, dryRun });
}

export async function getAuditEvents(): Promise<AuditEventRow[]> {
  if (!inTauri()) return mockAuditEvents;
  try {
    const rows = await invoke<Record<string, unknown>[]>('get_logs', { errorsOnly: false });
    return rows.slice(0, 12).map((r) => ({
      ts: String(r.ts ?? '').slice(11, 19) || '--:--:--',
      harness: String(r.component ?? 'proxy'),
      action: String(r.event ?? r.message ?? 'event'),
      model: String((r.fields as Record<string, unknown> | undefined)?.model ?? '—'),
      tokens: Number((r.fields as Record<string, unknown> | undefined)?.tokens ?? 0),
      cost_usd: Number((r.fields as Record<string, unknown> | undefined)?.cost_usd ?? 0),
      status: r.severity === 'error' ? 'blocked' : r.severity === 'warn' ? 'warned' : 'allowed',
    }));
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
  if (!inTauri()) return mockCliStatus;
  return invoke<CliInstallStatus>('get_cli_install_status');
}

export async function installCliSymlink(): Promise<CliInstallStatus> {
  if (!inTauri()) return { ...mockCliStatus, installed: true, in_path: true };
  return invoke<CliInstallStatus>('install_cli_symlink');
}
