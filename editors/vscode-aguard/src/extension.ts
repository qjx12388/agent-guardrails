import * as path from "node:path";
import * as vscode from "vscode";
import {
  formatStatusBarText,
  formatUSD,
  readGuardState,
  type BreakerState,
  type GuardState,
} from "./stateReader";
import { executeUndoAfterConfirm, type UndoPreview } from "./undoFlow";

let statusItem: vscode.StatusBarItem;
let timer: ReturnType<typeof setInterval> | undefined;
let lastState: GuardState | null = null;
let lastAlertedBreaker: BreakerState = "ok";

function getConfig() {
  const cfg = vscode.workspace.getConfiguration("aguard");
  return {
    binaryPath: cfg.get<string>("binaryPath", "aguard"),
    homePath: cfg.get<string>("homePath", ""),
    readMode: cfg.get<"auto" | "wasm" | "cli">("readMode", "auto"),
    pollIntervalSeconds: Math.max(2, cfg.get<number>("pollIntervalSeconds", 5)),
    showBreakerAlerts: cfg.get<boolean>("showBreakerAlerts", true),
  };
}

function getWorkspaceRoot(): string {
  const folder = vscode.workspace.workspaceFolders?.[0];
  return folder ? folder.uri.fsPath : process.cwd();
}

function applyStatusBar(state: GuardState): void {
  statusItem.text = `$(shield) ${formatStatusBarText(state)}`;
  statusItem.tooltip = [
    `aguard (${state.source})`,
    `Today: ${formatUSD(state.todaySpendND)} / ${formatUSD(state.maxDayND)}`,
    `State: ${state.breakerState}`,
    state.routedCallsToday > 0 ? `Routed fallback calls today: ${state.routedCallsToday}` : "",
    state.latestSnapshot ? `Latest snapshot: ${state.latestSnapshot.id} (${state.latestSnapshot.trigger})` : "",
    "Click for spend summary & /undo",
  ]
    .filter(Boolean)
    .join("\n");

  if (state.breakerState === "budget_trip" || state.breakerState === "loop_trip") {
    statusItem.backgroundColor = new vscode.ThemeColor("statusBarItem.errorBackground");
  } else if (state.breakerState === "warn") {
    statusItem.backgroundColor = new vscode.ThemeColor("statusBarItem.warningBackground");
  } else {
    statusItem.backgroundColor = undefined;
  }
}

async function refresh(context: vscode.ExtensionContext): Promise<void> {
  const cfg = getConfig();
  try {
    const state = await readGuardState({
      binaryPath: cfg.binaryPath,
      homePath: cfg.homePath,
      cwd: getWorkspaceRoot(),
      readMode: cfg.readMode,
      wasmBinaryPath: path.join(context.extensionPath, "dist", "sql-wasm.wasm"),
    });
    lastState = state;
    applyStatusBar(state);

    if (
      cfg.showBreakerAlerts &&
      state.breakerState !== lastAlertedBreaker &&
      (state.breakerState === "warn" ||
        state.breakerState === "budget_trip" ||
        state.breakerState === "loop_trip")
    ) {
      lastAlertedBreaker = state.breakerState;
      const msg = `aguard breaker state: ${state.breakerState} (${formatUSD(state.todaySpendND)}/${formatUSD(state.maxDayND)} today)`;
      if (state.breakerState === "warn") {
        void vscode.window.showWarningMessage(msg);
      } else {
        void vscode.window.showErrorMessage(msg);
      }
    } else if (state.breakerState === "ok") {
      lastAlertedBreaker = "ok";
    }
  } catch (err) {
    statusItem.text = "$(shield) aguard | err";
    statusItem.tooltip = `aguard read error: ${err instanceof Error ? err.message : String(err)}`;
  }
}

function startPolling(context: vscode.ExtensionContext): void {
  if (timer) {
    clearInterval(timer);
    timer = undefined;
  }
  const intervalMS = getConfig().pollIntervalSeconds * 1000;
  timer = setInterval(() => {
    // Pause polling when window is unfocused to keep idle CPU <0.1%.
    if (!vscode.window.state.focused) {
      return;
    }
    void refresh(context);
  }, intervalMS);
}

async function showSpendSummary(context: vscode.ExtensionContext): Promise<void> {
  await refresh(context);
  const state = lastState;
  if (!state) {
    void vscode.window.showInformationMessage("aguard state is not initialized yet. Run `aguard init`.");
    return;
  }

  const items: Array<vscode.QuickPickItem & { action?: string }> = [
    {
      label: `$(dashboard) Today: ${formatUSD(state.todaySpendND)} / ${formatUSD(state.maxDayND)} (${state.breakerState})`,
      description: `source=${state.source}${state.routedCallsToday > 0 ? ` · routed=${state.routedCallsToday}` : ""}`,
    },
    { label: "Providers & Models", kind: vscode.QuickPickItemKind.Separator },
    ...(state.byProviderModel.length > 0
      ? state.byProviderModel.map((b) => ({
          label: `${b.provider} / ${b.model}`,
          description: `${formatUSD(b.costND)} · ${b.calls} call(s)`,
        }))
      : [{ label: "No API calls recorded today" }]),
    { label: "Actions", kind: vscode.QuickPickItemKind.Separator },
    {
      label: "$(history) /undo Last Snapshot (Dry-Run Preview)",
      description: state.latestSnapshot ? state.latestSnapshot.id : "Preview latest snapshot",
      action: "undo",
    },
    {
      label: "$(refresh) Refresh Spend Status",
      action: "refresh",
    },
  ];

  const picked = await vscode.window.showQuickPick(items, {
    title: "aguard — Spend & Safety Summary (read-only)",
    placeHolder: "Inspect spend by provider/model or run safe /undo",
  });
  if (picked?.action === "undo") {
    await vscode.commands.executeCommand("aguard.undoLastSnapshot");
  } else if (picked?.action === "refresh") {
    await refresh(context);
  }
}

async function undoLastSnapshot(context: vscode.ExtensionContext): Promise<void> {
  const cfg = getConfig();
  const cwd = getWorkspaceRoot();
  try {
    const res = await executeUndoAfterConfirm(
      cfg.binaryPath,
      cwd,
      async (preview: UndoPreview) => {
        const total = preview.restored + preview.recreated + preview.deleted;
        if (total === 0) {
          void vscode.window.showInformationMessage(
            `aguard /undo preview (${preview.targetSnapshotId}): workspace matches snapshot (0 changes).`
          );
          return false;
        }
        const detail = [
          `Target snapshot: ${preview.targetSnapshotId}`,
          `+ recreate: ${preview.recreated}  ~ restore: ${preview.restored}  - delete: ${preview.deleted}`,
          "",
          ...preview.actions.slice(0, 12).map((a) => `${a.action.padEnd(9)} ${a.rel_path}`),
          preview.actions.length > 12 ? `...and ${preview.actions.length - 12} more file(s)` : "",
          "",
          "Proceeding runs `aguard undo --yes` (creates a mandatory pre-undo safety snapshot first).",
        ]
          .filter(Boolean)
          .join("\n");
        const choice = await vscode.window.showWarningMessage(
          `Confirm aguard /undo (${preview.targetSnapshotId})`,
          { modal: true, detail },
          "Apply /undo"
        );
        return choice === "Apply /undo";
      }
    );
    if (res.applied) {
      void vscode.window.showInformationMessage(
        `aguard /undo complete (pre-undo safety snapshot: ${res.preUndoSnapshotId ?? "saved"}).`
      );
      await refresh(context);
    }
  } catch (err) {
    void vscode.window.showErrorMessage(
      `aguard /undo failed: ${err instanceof Error ? err.message : String(err)}`
    );
  }
}

export function activate(context: vscode.ExtensionContext): void {
  statusItem = vscode.window.createStatusBarItem(vscode.StatusBarAlignment.Left, 100);
  statusItem.command = "aguard.showSpendSummary";
  statusItem.text = "$(shield) aguard | ...";
  statusItem.show();

  context.subscriptions.push(
    statusItem,
    vscode.commands.registerCommand("aguard.showSpendSummary", () => showSpendSummary(context)),
    vscode.commands.registerCommand("aguard.undoLastSnapshot", () => undoLastSnapshot(context)),
    vscode.commands.registerCommand("aguard.refreshNow", () => refresh(context)),
    vscode.window.onDidChangeWindowState((st) => {
      if (st.focused) {
        void refresh(context);
      }
    }),
    vscode.workspace.onDidChangeConfiguration((e) => {
      if (e.affectsConfiguration("aguard")) {
        startPolling(context);
        void refresh(context);
      }
    }),
    {
      dispose: () => {
        if (timer) {
          clearInterval(timer);
          timer = undefined;
        }
      },
    }
  );

  void refresh(context);
  startPolling(context);
}

export function deactivate(): void {
  if (timer) {
    clearInterval(timer);
    timer = undefined;
  }
}
