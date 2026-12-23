import type {
  AuditEventRow,
  CliInstallStatus,
  ConfigureReport,
  DetectReport,
  SnapshotItem,
  SpendSummary,
} from './types';

export const mockDetectReport: DetectReport = {
  schema_version: '1',
  platform: 'darwin',
  proxy_port: 18080,
  detected_count: 6,
  configured_count: 1,
  harnesses: [
    {
      id: 'claude-code',
      name: 'Claude Code',
      category: 'cli_agent',
      installed: true,
      binary_path: '/Users/dev/.local/bin/claude',
      version: '2.1.318 (Claude Code)',
      config_path: '~/.claude/settings.json',
      config_exists: true,
      status: 'configured',
      integration_mode: 'hooks_and_proxy',
      capabilities: ['pre_turn_snapshot', 'spend_proxy', 'mcp_diagnostics'],
      backup_path: '~/.claude/settings.json.aguard.bak',
    },
    {
      id: 'codex',
      name: 'Codex CLI',
      category: 'cli_agent',
      installed: true,
      binary_path: '/Users/dev/.local/bin/codex',
      version: 'codex-cli 0.177.3',
      config_path: '~/.codex/config.toml',
      config_exists: true,
      status: 'not_configured',
      integration_mode: 'shell_wrapper',
      capabilities: ['pre_turn_snapshot', 'spend_proxy', 'budget_caps'],
    },
    {
      id: 'opencode',
      name: 'OpenCode',
      category: 'cli_agent',
      installed: true,
      binary_path: '/Users/dev/.opencode/bin/opencode',
      version: '1.18.29',
      config_path: '~/.config/opencode/opencode.json',
      config_exists: true,
      status: 'not_configured',
      integration_mode: 'shell_wrapper',
      capabilities: ['pre_turn_snapshot', 'spend_proxy', 'budget_caps'],
    },
    {
      id: 'kimi-code',
      name: 'Kimi Code',
      category: 'cli_agent',
      installed: true,
      binary_path: '/Users/dev/.kimi-code/bin/kimi',
      version: '2.10.2',
      config_path: '~/.kimi/config.toml',
      config_exists: false,
      status: 'not_configured',
      integration_mode: 'shell_wrapper',
      capabilities: ['pre_turn_snapshot', 'spend_proxy', 'budget_caps'],
    },
    {
      id: 'cline',
      name: 'Cline / Continue',
      category: 'editor_extension',
      installed: true,
      config_path: '~/.continue/config.yaml',
      config_exists: true,
      status: 'not_configured',
      integration_mode: 'proxy_env',
      capabilities: ['spend_proxy', 'billing_audit'],
    },
    {
      id: 'cursor',
      name: 'Cursor',
      category: 'ide_agent',
      installed: false,
      config_path: '~/.cursor/mcp.json',
      config_exists: false,
      status: 'not_installed',
      integration_mode: 'mcp_and_proxy',
      capabilities: ['spend_proxy', 'pre_turn_snapshot', 'billing_audit'],
    },
    {
      id: 'gemini-cli',
      name: 'Gemini CLI',
      category: 'cli_agent',
      installed: false,
      config_path: '~/.gemini/settings.json',
      config_exists: false,
      status: 'not_installed',
      integration_mode: 'shell_wrapper',
      capabilities: ['pre_turn_snapshot', 'spend_proxy', 'budget_caps'],
    },
    {
      id: 'antigravity-cli',
      name: 'Antigravity CLI',
      category: 'cli_agent',
      installed: true,
      binary_path: '/Users/dev/.local/bin/agy',
      version: '1.6.2',
      config_path: '~/.gemini/antigravity-cli/settings.json',
      config_exists: true,
      status: 'not_configured',
      integration_mode: 'shell_wrapper',
      capabilities: ['pre_turn_snapshot', 'spend_proxy', 'budget_caps'],
      notes: ['Account-authenticated Antigravity sessions may bypass *_BASE_URL spend metering; use agy-safe for pre-turn CoW /undo snapshots and CLI wrapping.'],
    },
    {
      id: 'windsurf',
      name: 'Windsurf',
      category: 'ide_agent',
      installed: false,
      config_path: '~/.codeium/windsurf/mcp_config.json',
      config_exists: false,
      status: 'not_installed',
      integration_mode: 'proxy_env',
      capabilities: ['spend_proxy', 'mcp_diagnostics'],
    },
    {
      id: 'aider',
      name: 'Aider',
      category: 'cli_agent',
      installed: false,
      config_path: '~/.aider.conf.yml',
      config_exists: false,
      status: 'not_installed',
      integration_mode: 'shell_wrapper',
      capabilities: ['pre_turn_snapshot', 'spend_proxy', 'budget_caps'],
    },
    {
      id: 'goose',
      name: 'Goose',
      category: 'cli_agent',
      installed: false,
      config_path: '~/.config/goose/config.yaml',
      config_exists: false,
      status: 'not_installed',
      integration_mode: 'shell_wrapper',
      capabilities: ['pre_turn_snapshot', 'spend_proxy', 'budget_caps'],
    },
  ],
};

export const mockSpend: SpendSummary = {
  session_usd: 1.42,
  session_cap_usd: 10.0,
  daily_usd: 8.15,
  daily_cap_usd: 25.0,
  warn_ratio: 0.8,
  loop_threshold: '3 calls / 60s',
  by_model: [
    { model: 'claude-sonnet-4-6', usd: 4.82 },
    { model: 'claude-opus-4-6', usd: 2.15 },
    { model: 'gpt-5-codex', usd: 0.94 },
    { model: 'kimi-k2', usd: 0.24 },
  ],
};

export const mockAuditEvents: AuditEventRow[] = [
  { ts: '14:32:08', harness: 'Claude Code', action: 'POST /v1/messages', model: 'claude-sonnet-4-6', tokens: 12480, cost_usd: 0.18, status: 'allowed' },
  { ts: '14:29:41', harness: 'Codex CLI', action: 'MCP tool.exec_shell', model: 'gpt-5-codex', tokens: 4120, cost_usd: 0.04, status: 'warned' },
  { ts: '14:24:15', harness: 'Claude Code', action: 'POST /v1/messages', model: 'claude-sonnet-4-6', tokens: 28940, cost_usd: 0.42, status: 'allowed' },
  { ts: '14:18:03', harness: 'OpenCode', action: 'POST /v1/chat/completions', model: 'deepseek-coder', tokens: 0, cost_usd: 0.0, status: 'blocked' },
  { ts: '14:11:52', harness: 'Kimi Code', action: 'CoW Snapshot /undo', model: 'kimi-k2', tokens: 8610, cost_usd: 0.11, status: 'allowed' },
  { ts: '14:05:27', harness: 'Claude Code', action: 'POST /v1/messages', model: 'claude-opus-4-6', tokens: 19320, cost_usd: 0.29, status: 'allowed' },
];

export const mockSnapshots: SnapshotItem[] = [
  { id: 'snap_01JQ8X', label: 'pre-turn claude-code', created_at: '14:32:04', files_changed: 3, bytes: 145408, backend: 'apfs_clonefile' },
  { id: 'snap_01JQ7M', label: 'pre-turn codex-cli', created_at: '14:28:51', files_changed: 1, bytes: 49152, backend: 'apfs_clonefile' },
  { id: 'snap_01JQ5R', label: 'pre-turn opencode', created_at: '14:17:39', files_changed: 7, bytes: 317440, backend: 'apfs_clonefile' },
  { id: 'snap_01JQ2A', label: 'manual checkpoint', created_at: '14:04:12', files_changed: 12, bytes: 1258291, backend: 'apfs_clonefile' },
];

export const mockDiffText = `--- src/auth/session.ts
+++ src/auth/session.ts
@@ -41,9 +41,11 @@ export async function verifySessionToken(token: string) {
   const payload = await jwtVerify(token, SECRET_KEY);
-  if (!payload.sub) return null;
-  return { userId: payload.sub, role: payload.role ?? "user" };
+  if (!payload.sub || !payload.jti) {
+    throw new SessionValidationError("Missing subject or token ID");
+  }
+  return { userId: payload.sub, jti: payload.jti, role: payload.role ?? "user" };
 }`;

export function mockConfigurePreview(ids: string[], dryRun: boolean, uninstall: boolean): ConfigureReport {
  return {
    schema_version: '1',
    dry_run: dryRun,
    uninstall,
    summary: { [uninstall ? 'uninstalled' : 'installed']: ids.length },
    results: ids.map((id) => {
      if (id === 'claude-code') {
        return {
          tool: id,
          action: uninstall ? 'uninstalled' : 'installed',
          files: ['~/.claude/settings.json'],
          backup: '~/.claude/settings.json.aguard.bak',
          dry_run: dryRun,
          diff: `--- ~/.claude/settings.json\n+++ ~/.claude/settings.json\n  "env": {\n    "ANTHROPIC_AUTH_TOKEN": "[REDACTED]",\n    "ANTHROPIC_BASE_URL": "http://127.0.0.1:18080/anthropic"\n  },\n+ "hooks": {\n+   "UserPromptSubmit": [\n+     { "matcher": "", "hooks": [{ "type": "command", "command": "aguard snapshot --label pre-turn" }] }\n+   ]\n+ }`,
        };
      }
      const bin = id === 'antigravity-cli' ? 'agy' : id.replace('-code', '');
      return {
        tool: id,
        action: uninstall ? 'uninstalled' : 'installed',
        files: [id === 'cline' ? '~/.aguard/cline-proxy.env' : '~/.zshrc'],
        backup: '~/.zshrc.aguard.bak',
        dry_run: dryRun,
        diff: uninstall
          ? `--- ~/.zshrc\n+++ ~/.zshrc\n- # >>> aguard ${id} >>>\n- ${bin}-safe() { aguard snapshot --label pre-turn && aguard run -- ${bin} "$@"; }\n- # <<< aguard ${id} <<<`
          : `--- ~/.zshrc\n+++ ~/.zshrc\n+ # >>> aguard ${id} >>>\n+ ${bin}-safe() {\n+   aguard snapshot --label pre-turn && \\\n+   NO_PROXY="127.0.0.1,localhost,::1" aguard run --port 18080 -- ${bin} "$@"\n+ }\n+ # <<< aguard ${id} <<<`,
      };
    }),
  };
}

export const mockCliStatus: CliInstallStatus = {
  installed: true,
  target_path: '/Users/dev/.local/bin/aguard',
  source_path: '/Applications/AgentGuardrails.app/Contents/MacOS/aguard',
  in_path: true,
};
