import { execFile } from "node:child_process";
import { promisify } from "node:util";

const execFileAsync = promisify(execFile);

export interface UndoActionItem {
  rel_path: string;
  action: string;
}

export interface UndoPreview {
  targetSnapshotId: string;
  restored: number;
  recreated: number;
  deleted: number;
  actions: UndoActionItem[];
}

export interface UndoResult extends UndoPreview {
  preUndoSnapshotId?: string;
  applied: boolean;
  cancelled?: boolean;
}

export type ExecFn = (file: string, args: string[], cwd?: string) => Promise<string>;

async function defaultExec(file: string, args: string[], cwd?: string): Promise<string> {
  const { stdout } = await execFileAsync(file, args, {
    cwd,
    timeout: 15_000,
    maxBuffer: 4 * 1024 * 1024,
  });
  return stdout;
}

export async function runUndoDryRun(
  binaryPath: string,
  cwd: string,
  snapshotId?: string,
  execFn: ExecFn = defaultExec
): Promise<UndoPreview> {
  const args = ["undo"];
  if (snapshotId && snapshotId.trim() !== "") {
    args.push(snapshotId.trim());
  }
  args.push("--dry-run", "--json");
  const raw = await execFn(binaryPath, args, cwd);
  const parsed = JSON.parse(raw) as {
    target_snapshot_id?: string;
    restored?: number;
    recreated?: number;
    deleted?: number;
    actions?: UndoActionItem[];
  };
  return {
    targetSnapshotId: parsed.target_snapshot_id ?? "",
    restored: Number(parsed.restored ?? 0),
    recreated: Number(parsed.recreated ?? 0),
    deleted: Number(parsed.deleted ?? 0),
    actions: Array.isArray(parsed.actions) ? parsed.actions : [],
  };
}

/**
 * Safety-first /undo flow:
 * 1. ALWAYS executes `aguard undo --dry-run --json` first.
 * 2. Shows exact preview counts to the user via confirmFn.
 * 3. Runs `aguard undo --yes --json` ONLY if confirmFn returns true.
 */
export async function executeUndoAfterConfirm(
  binaryPath: string,
  cwd: string,
  confirmFn: (preview: UndoPreview) => Promise<boolean>,
  snapshotId?: string,
  execFn: ExecFn = defaultExec
): Promise<UndoResult> {
  const preview = await runUndoDryRun(binaryPath, cwd, snapshotId, execFn);
  const ok = await confirmFn(preview);
  if (!ok) {
    return { ...preview, applied: false, cancelled: true };
  }
  const args = ["undo"];
  if (preview.targetSnapshotId) {
    args.push(preview.targetSnapshotId);
  }
  args.push("--yes", "--json");
  const raw = await execFn(binaryPath, args, cwd);
  const parsed = JSON.parse(raw) as {
    target_snapshot_id?: string;
    pre_undo_snapshot_id?: string;
    restored?: number;
    recreated?: number;
    deleted?: number;
    actions?: UndoActionItem[];
  };
  return {
    targetSnapshotId: parsed.target_snapshot_id ?? preview.targetSnapshotId,
    preUndoSnapshotId: parsed.pre_undo_snapshot_id,
    restored: Number(parsed.restored ?? preview.restored),
    recreated: Number(parsed.recreated ?? preview.recreated),
    deleted: Number(parsed.deleted ?? preview.deleted),
    actions: Array.isArray(parsed.actions) ? parsed.actions : preview.actions,
    applied: true,
  };
}
