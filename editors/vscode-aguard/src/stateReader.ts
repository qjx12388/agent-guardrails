import { execFile } from "node:child_process";
import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";
import { promisify } from "node:util";
import initSqlJs, { type SqlJsStatic } from "sql.js";

const execFileAsync = promisify(execFile);
const NANO_PER_USD = 1_000_000_000;

export type BreakerState = "ok" | "warn" | "budget_trip" | "loop_trip" | "uninit";

export interface SpendBreakdownItem {
  provider: string;
  model: string;
  calls: number;
  costND: number;
}

export interface SnapshotSummary {
  id: string;
  createdAt: string;
  trigger: string;
  cowBackend: string;
  fileCount: number;
}

export interface GuardState {
  source: "wasm" | "cli" | "none";
  todaySpendND: number;
  maxDayND: number;
  sessionSpendND: number;
  maxSessionND: number;
  breakerState: BreakerState;
  byProviderModel: SpendBreakdownItem[];
  latestSnapshot: SnapshotSummary | null;
  routedCallsToday: number;
  lastUpdatedISO: string;
  warning?: string;
}

export interface ReadOptions {
  binaryPath: string;
  homePath?: string;
  cwd?: string;
  readMode?: "auto" | "wasm" | "cli";
  wasmBinaryPath?: string;
  execFn?: (file: string, args: string[], cwd?: string) => Promise<string>;
}

let sqlPromise: Promise<SqlJsStatic> | null = null;

function getSql(wasmBinaryPath?: string): Promise<SqlJsStatic> {
  if (!sqlPromise) {
    sqlPromise = initSqlJs(
      wasmBinaryPath ? { locateFile: () => wasmBinaryPath } : undefined
    );
  }
  return sqlPromise;
}

export function resolveAguardHome(override?: string): string {
  if (override && override.trim() !== "") {
    return path.resolve(override.trim());
  }
  const envHome = process.env.AGUARD_HOME?.trim();
  if (envHome) {
    return path.resolve(envHome);
  }
  return path.join(os.homedir(), ".agent-guardrails");
}

export function formatUSD(nanoDollars: number): string {
  const val = nanoDollars / NANO_PER_USD;
  return `$${val.toFixed(2)}`;
}

export function parseUSDToNano(raw: string): number {
  const cleaned = raw.trim().replace(/^\$/, "").replace(/["']/g, "");
  if (!cleaned) {
    return 0;
  }
  const num = Number(cleaned);
  if (!Number.isFinite(num) || num < 0) {
    return 0;
  }
  return Math.round(num * NANO_PER_USD);
}

export function parseConfigCaps(configYamlText: string): {
  maxDayND: number;
  maxSessionND: number;
  warnRatio: number;
} {
  let maxDayND = 25 * NANO_PER_USD;
  let maxSessionND = 10 * NANO_PER_USD;
  let warnRatio = 0.8;

  for (const line of configYamlText.split(/\r?\n/)) {
    const trimmed = line.trim();
    if (!trimmed || trimmed.startsWith("#")) {
      continue;
    }
    const dayMatch = trimmed.match(/^max_day_usd:\s*(.+)$/);
    if (dayMatch) {
      const parsed = parseUSDToNano(dayMatch[1]);
      if (parsed > 0) maxDayND = parsed;
      continue;
    }
    const sessMatch = trimmed.match(/^max_session_usd:\s*(.+)$/);
    if (sessMatch) {
      const parsed = parseUSDToNano(sessMatch[1]);
      if (parsed > 0) maxSessionND = parsed;
      continue;
    }
    const warnMatch = trimmed.match(/^warn_ratio:\s*([0-9.]+)/);
    if (warnMatch) {
      const ratio = Number(warnMatch[1]);
      if (Number.isFinite(ratio) && ratio > 0 && ratio <= 1) {
        warnRatio = ratio;
      }
    }
  }
  return { maxDayND, maxSessionND, warnRatio };
}

export function formatStatusBarText(state: GuardState): string {
  if (state.breakerState === "uninit" && state.source === "none") {
    return "aguard | uninit";
  }
  return `${formatUSD(state.todaySpendND)}/${formatUSD(state.maxDayND)} | ${state.breakerState}`;
}

function readCapsSafe(homeDir: string): { maxDayND: number; maxSessionND: number } {
  const cfgPath = path.join(homeDir, "config.yaml");
  try {
    const text = fs.readFileSync(cfgPath, "utf8");
    const parsed = parseConfigCaps(text);
    return { maxDayND: parsed.maxDayND, maxSessionND: parsed.maxSessionND };
  } catch {
    return { maxDayND: 25 * NANO_PER_USD, maxSessionND: 10 * NANO_PER_USD };
  }
}

function utcDayBucket(now = new Date()): string {
  return now.toISOString().slice(0, 10);
}

function hasActiveWAL(dbPath: string): boolean {
  const walPath = `${dbPath}-wal`;
  try {
    const st = fs.statSync(walPath);
    return st.size > 0;
  } catch {
    return false;
  }
}

async function sleep(ms: number): Promise<void> {
  await new Promise((resolve) => setTimeout(resolve, ms));
}

async function readViaWasm(
  dbPath: string,
  caps: { maxDayND: number; maxSessionND: number },
  wasmBinaryPath?: string
): Promise<GuardState> {
  const SQL = await getSql(wasmBinaryPath);
  let lastErr: unknown;

  for (let attempt = 0; attempt < 3; attempt++) {
    try {
      // Strictly read-only buffer load: zero write flags, zero locks acquired on state.db.
      const buf = fs.readFileSync(dbPath);
      const db = new SQL.Database(new Uint8Array(buf));
      try {
        const day = utcDayBucket();
        const dayRes = db.exec(
          `SELECT COALESCE(SUM(cost_nd), 0) FROM api_calls WHERE day_bucket = ? AND blocked_reason IS NULL AND usage_source IN ('exact','estimated')`,
          [day]
        );
        const todaySpendND = Number(dayRes[0]?.values[0]?.[0] ?? 0);

        let routedCallsToday = 0;
        try {
          const routedRes = db.exec(
            `SELECT COUNT(*) FROM api_calls WHERE day_bucket = ? AND routed_reason IS NOT NULL AND routed_reason != ''`,
            [day]
          );
          routedCallsToday = Number(routedRes[0]?.values[0]?.[0] ?? 0);
        } catch {
          // Schema v1-v3 compatibility: requested_model/routed_reason added in v4.
          routedCallsToday = 0;
        }

        const bdRes = db.exec(
          `SELECT provider, model, COUNT(*), COALESCE(SUM(cost_nd), 0)
           FROM api_calls
           WHERE day_bucket = ? AND blocked_reason IS NULL AND usage_source IN ('exact','estimated')
           GROUP BY provider, model
           ORDER BY SUM(cost_nd) DESC`,
          [day]
        );
        const byProviderModel: SpendBreakdownItem[] = (bdRes[0]?.values ?? []).map((row) => ({
          provider: String(row[0] ?? ""),
          model: String(row[1] ?? ""),
          calls: Number(row[2] ?? 0),
          costND: Number(row[3] ?? 0),
        }));

        const sessRes = db.exec(
          `SELECT total_cost_nd, breaker_state FROM sessions ORDER BY started_at DESC LIMIT 1`
        );
        const sessionSpendND = Number(sessRes[0]?.values[0]?.[0] ?? 0);
        const rawState = String(sessRes[0]?.values[0]?.[1] ?? "ok");
        const breakerState: BreakerState =
          rawState === "warn" || rawState === "budget_trip" || rawState === "loop_trip"
            ? rawState
            : "ok";

        const snapRes = db.exec(
          `SELECT id, created_at, trigger, cow_backend, file_count
           FROM snapshots WHERE status = 'ready' ORDER BY created_at DESC LIMIT 1`
        );
        let latestSnapshot: SnapshotSummary | null = null;
        if (snapRes[0]?.values?.[0]) {
          const r = snapRes[0].values[0];
          latestSnapshot = {
            id: String(r[0] ?? ""),
            createdAt: String(r[1] ?? ""),
            trigger: String(r[2] ?? ""),
            cowBackend: String(r[3] ?? ""),
            fileCount: Number(r[4] ?? 0),
          };
        }

        return {
          source: "wasm",
          todaySpendND,
          maxDayND: caps.maxDayND,
          sessionSpendND,
          maxSessionND: caps.maxSessionND,
          breakerState,
          byProviderModel,
          latestSnapshot,
          routedCallsToday,
          lastUpdatedISO: new Date().toISOString(),
        };
      } finally {
        db.close();
      }
    } catch (err) {
      lastErr = err;
      if (attempt < 2) {
        await sleep(50);
      }
    }
  }
  throw lastErr instanceof Error ? lastErr : new Error("failed to read state.db via sql.js");
}

async function defaultExec(file: string, args: string[], cwd?: string): Promise<string> {
  const { stdout } = await execFileAsync(file, args, {
    cwd,
    timeout: 5000,
    maxBuffer: 2 * 1024 * 1024,
  });
  return stdout;
}

async function readViaCLI(
  binaryPath: string,
  caps: { maxDayND: number; maxSessionND: number },
  cwd?: string,
  execFn: (file: string, args: string[], cwd?: string) => Promise<string> = defaultExec,
  warning?: string
): Promise<GuardState> {
  const spendRaw = await execFn(binaryPath, ["spend", "--today", "--json"], cwd);
  const spendJson = JSON.parse(spendRaw) as {
    total_cost_nd?: number;
    breaker_events?: Array<{ blocked_reason?: { String?: string } }>;
    breakdown?: Array<{ provider: string; model: string; calls: number; cost_nd: number }>;
  };

  let latestSnapshot: SnapshotSummary | null = null;
  try {
    const histRaw = await execFn(binaryPath, ["history", "--limit", "1", "--json"], cwd);
    type HistEntry = {
      ID?: string;
      id?: string;
      CreatedAt?: string;
      created_at?: string;
      Trigger?: string;
      trigger?: string;
      CowBackend?: string;
      cow_backend?: string;
      FileCount?: number;
      file_count?: number;
    };
    const parsed = JSON.parse(histRaw) as HistEntry[] | { snapshots?: HistEntry[] };
    const histJson = Array.isArray(parsed)
      ? parsed
      : Array.isArray(parsed?.snapshots)
        ? parsed.snapshots
        : [];
    if (histJson[0]) {
      const h = histJson[0];
      latestSnapshot = {
        id: h.ID ?? h.id ?? "",
        createdAt: h.CreatedAt ?? h.created_at ?? "",
        trigger: h.Trigger ?? h.trigger ?? "",
        cowBackend: h.CowBackend ?? h.cow_backend ?? "",
        fileCount: Number(h.FileCount ?? h.file_count ?? 0),
      };
    }
  } catch {
    latestSnapshot = null;
  }

  let breakerState: BreakerState = "ok";
  const events = spendJson.breaker_events ?? [];
  if (events.length > 0) {
    const reason = events[0]?.blocked_reason?.String ?? "";
    breakerState = reason === "loop_detected" ? "loop_trip" : "budget_trip";
  } else if (caps.maxDayND > 0 && Number(spendJson.total_cost_nd ?? 0) >= caps.maxDayND * 0.8) {
    breakerState = "warn";
  }

  return {
    source: "cli",
    todaySpendND: Number(spendJson.total_cost_nd ?? 0),
    maxDayND: caps.maxDayND,
    sessionSpendND: 0,
    maxSessionND: caps.maxSessionND,
    breakerState,
    byProviderModel: (spendJson.breakdown ?? []).map((b) => ({
      provider: b.provider,
      model: b.model,
      calls: b.calls,
      costND: b.cost_nd,
    })),
    latestSnapshot,
    routedCallsToday: 0,
    lastUpdatedISO: new Date().toISOString(),
    warning,
  };
}

export async function readGuardState(opts: ReadOptions): Promise<GuardState> {
  const homeDir = resolveAguardHome(opts.homePath);
  const dbPath = path.join(homeDir, "state.db");
  const caps = readCapsSafe(homeDir);
  const mode = opts.readMode ?? "auto";
  const execFn = opts.execFn ?? defaultExec;

  if (!fs.existsSync(dbPath) && mode !== "cli") {
    return {
      source: "none",
      todaySpendND: 0,
      maxDayND: caps.maxDayND,
      sessionSpendND: 0,
      maxSessionND: caps.maxSessionND,
      breakerState: "uninit",
      byProviderModel: [],
      latestSnapshot: null,
      routedCallsToday: 0,
      lastUpdatedISO: new Date().toISOString(),
    };
  }

  if (mode === "cli") {
    return readViaCLI(opts.binaryPath, caps, opts.cwd, execFn);
  }

  if (mode === "auto" && hasActiveWAL(dbPath)) {
    return readViaCLI(
      opts.binaryPath,
      caps,
      opts.cwd,
      execFn,
      "active WAL frames detected; delegated read to aguard CLI"
    );
  }

  try {
    return await readViaWasm(dbPath, caps, opts.wasmBinaryPath);
  } catch (err) {
    if (mode === "wasm") {
      throw err;
    }
    return readViaCLI(
      opts.binaryPath,
      caps,
      opts.cwd,
      execFn,
      `wasm read fallback to CLI: ${err instanceof Error ? err.message : String(err)}`
    );
  }
}
