import { createHash } from "node:crypto";
import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";
import initSqlJs from "sql.js";
import { describe, expect, it } from "vitest";
import {
  formatStatusBarText,
  parseConfigCaps,
  readGuardState,
} from "../src/stateReader";
import { executeUndoAfterConfirm } from "../src/undoFlow";

function sha256(buf: Buffer): string {
  return createHash("sha256").update(buf).digest("hex");
}

async function createTempFixtureHome(withWal = false): Promise<{ home: string; dbPath: string }> {
  const home = fs.mkdtempSync(path.join(os.tmpdir(), "aguard-ext-test-"));
  const dbPath = path.join(home, "state.db");
  const SQL = await initSqlJs();
  const db = new SQL.Database();
  const today = new Date().toISOString().slice(0, 10);

  db.run(`
    CREATE TABLE snapshots (
      id TEXT PRIMARY KEY, repo_hash TEXT, repo_path TEXT, session_id TEXT,
      trigger TEXT, cow_backend TEXT, storage_path TEXT, tree_sha256 TEXT,
      file_count INTEGER, apparent_bytes INTEGER, created_at TEXT, keep INTEGER, status TEXT
    );
    CREATE TABLE sessions (
      id TEXT PRIMARY KEY, repo_hash TEXT, repo_path TEXT, command_name TEXT,
      started_at TEXT, total_cost_nd INTEGER, breaker_state TEXT
    );
    CREATE TABLE api_calls (
      id TEXT PRIMARY KEY, session_id TEXT, day_bucket TEXT, ts TEXT,
      provider TEXT, model TEXT, requested_model TEXT, routed_reason TEXT,
      cost_nd INTEGER, usage_source TEXT, blocked_reason TEXT
    );
    INSERT INTO snapshots VALUES ('snap_abc', 'rh', '/repo', 's1', 'pre-run', 'apfs_clonefile', 'p', 'sha', 42, 1000, '${today}T10:00:00Z', 0, 'ready');
    INSERT INTO sessions VALUES ('s1', 'rh', '/repo', 'claude', '${today}T10:00:00Z', 1880000000, 'ok');
    INSERT INTO api_calls VALUES ('c1', 's1', '${today}', '${today}T10:01:00Z', 'anthropic', 'claude-sonnet-4-6', 'claude-opus-4-6', 'budget_ratio_80pct', 1200000000, 'exact', NULL);
    INSERT INTO api_calls VALUES ('c2', 's1', '${today}', '${today}T10:02:00Z', 'openai', 'gpt-4o-mini', 'gpt-4o-mini', NULL, 680000000, 'exact', NULL);
  `);

  const exported = Buffer.from(db.export());
  db.close();
  fs.writeFileSync(dbPath, exported);
  fs.writeFileSync(
    path.join(home, "config.yaml"),
    'max_day_usd: "25.00"\nmax_session_usd: "10.00"\nwarn_ratio: 0.80\n'
  );
  if (withWal) {
    fs.writeFileSync(`${dbPath}-wal`, Buffer.from("wal-frame-bytes"));
  }
  return { home, dbPath };
}

describe("vscode-aguard read-only state reader & safety-first undo", () => {
  it("reads state.db via pure-WASM sql.js with zero writes and formats status bar", async () => {
    const { home, dbPath } = await createTempFixtureHome(false);
    try {
      const beforeBuf = fs.readFileSync(dbPath);
      const beforeHash = sha256(beforeBuf);
      const beforeMtime = fs.statSync(dbPath).mtimeMs;

      const state = await readGuardState({
        binaryPath: "aguard",
        homePath: home,
        readMode: "auto",
      });

      expect(state.source).toBe("wasm");
      expect(state.todaySpendND).toBe(1_880_000_000);
      expect(state.maxDayND).toBe(25_000_000_000);
      expect(state.breakerState).toBe("ok");
      expect(state.routedCallsToday).toBe(1);
      expect(state.byProviderModel).toHaveLength(2);
      expect(state.latestSnapshot?.id).toBe("snap_abc");
      expect(formatStatusBarText(state)).toBe("$1.88/$25.00 | ok");

      // Guarantee 0 writes to state.db.
      const afterBuf = fs.readFileSync(dbPath);
      expect(sha256(afterBuf)).toBe(beforeHash);
      expect(fs.statSync(dbPath).mtimeMs).toBe(beforeMtime);
    } finally {
      fs.rmSync(home, { recursive: true, force: true });
    }
  });

  it("falls back to CLI gracefully when active WAL frames exist", async () => {
    const { home } = await createTempFixtureHome(true);
    try {
      const calls: string[][] = [];
      const state = await readGuardState({
        binaryPath: "/usr/local/bin/aguard",
        homePath: home,
        readMode: "auto",
        execFn: async (_file, args) => {
          calls.push(args);
          if (args[0] === "spend") {
            return JSON.stringify({
              total_cost_nd: 2_500_000_000,
              breakdown: [{ provider: "openai", model: "gpt-5", calls: 3, cost_nd: 2_500_000_000 }],
              breaker_events: [],
            });
          }
          return JSON.stringify({
            schema_version: "1",
            snapshots: [
              { ID: "snap_wal", CreatedAt: "2026-12-22T00:00:00Z", Trigger: "pre-turn", CowBackend: "cas", FileCount: 9 },
            ],
          });
        },
      });
      expect(state.source).toBe("cli");
      expect(state.todaySpendND).toBe(2_500_000_000);
      expect(state.latestSnapshot?.id).toBe("snap_wal");
      expect(calls[0]).toEqual(["spend", "--today", "--json"]);
      expect(calls[1]).toEqual(["history", "--limit", "1", "--json"]);
    } finally {
      fs.rmSync(home, { recursive: true, force: true });
    }
  });

  it("retries torn/corrupt DB and falls back to CLI cleanly", async () => {
    const home = fs.mkdtempSync(path.join(os.tmpdir(), "aguard-ext-corrupt-"));
    try {
      fs.writeFileSync(path.join(home, "state.db"), Buffer.from("not-a-sqlite-header"));
      const state = await readGuardState({
        binaryPath: "aguard",
        homePath: home,
        readMode: "auto",
        execFn: async (_f, args) =>
          args[0] === "spend" ? JSON.stringify({ total_cost_nd: 100_000_000, breakdown: [] }) : "[]",
      });
      expect(state.source).toBe("cli");
      expect(state.warning).toContain("wasm read fallback to CLI");
    } finally {
      fs.rmSync(home, { recursive: true, force: true });
    }
  });

  it("always runs undo --dry-run before confirmation and aborts without --yes on cancel", async () => {
    const invoked: string[][] = [];
    const mockExec = async (_file: string, args: string[]) => {
      invoked.push(args);
      if (args.includes("--dry-run")) {
        return JSON.stringify({
          target_snapshot_id: "snap_123",
          restored: 2,
          recreated: 1,
          deleted: 1,
          actions: [{ rel_path: "a.ts", action: "restore" }],
        });
      }
      return JSON.stringify({
        target_snapshot_id: "snap_123",
        pre_undo_snapshot_id: "snap_pre",
        restored: 2,
        recreated: 1,
        deleted: 1,
        actions: [],
      });
    };

    const cancelled = await executeUndoAfterConfirm("aguard", "/repo", async () => false, undefined, mockExec);
    expect(cancelled.applied).toBe(false);
    expect(cancelled.cancelled).toBe(true);
    expect(invoked).toEqual([["undo", "--dry-run", "--json"]]);

    invoked.length = 0;
    const confirmed = await executeUndoAfterConfirm("aguard", "/repo", async (p) => {
      expect(p.targetSnapshotId).toBe("snap_123");
      expect(p.deleted).toBe(1);
      return true;
    }, undefined, mockExec);
    expect(confirmed.applied).toBe(true);
    expect(confirmed.preUndoSnapshotId).toBe("snap_pre");
    expect(invoked).toEqual([
      ["undo", "--dry-run", "--json"],
      ["undo", "snap_123", "--yes", "--json"],
    ]);
  });

  it("parses config caps and contains zero outbound network or native SQLite deps", () => {
    const caps = parseConfigCaps('max_day_usd: "42.50"\nmax_session_usd: "7.25"\nwarn_ratio: 0.75\n');
    expect(caps.maxDayND).toBe(42_500_000_000);
    expect(caps.maxSessionND).toBe(7_250_000_000);
    expect(caps.warnRatio).toBe(0.75);

    const root = path.resolve(__dirname, "..");
    const pkg = JSON.parse(fs.readFileSync(path.join(root, "package.json"), "utf8")) as {
      dependencies?: Record<string, string>;
      devDependencies?: Record<string, string>;
    };
    const depNames = [
      ...Object.keys(pkg.dependencies ?? {}),
      ...Object.keys(pkg.devDependencies ?? {}),
    ].join(" ").toLowerCase();
    expect(depNames).not.toContain("better-sqlite3");
    expect(depNames).not.toContain("telemetry");
    expect(depNames).not.toContain("sentry");
    expect(depNames).not.toContain("axios");
    expect(depNames).not.toContain("posthog");

    for (const file of ["src/extension.ts", "src/stateReader.ts", "src/undoFlow.ts"]) {
      const code = fs.readFileSync(path.join(root, file), "utf8");
      expect(code).not.toMatch(/https?:\/\//i);
      expect(code).not.toMatch(/\bfetch\s*\(/);
      expect(code).not.toContain("better-sqlite3");
    }
  });
});
