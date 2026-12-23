export interface HarnessInfo {
  id: string;
  name: string;
  category: 'cli_agent' | 'ide_agent' | 'editor_extension';
  installed: boolean;
  binary_path?: string;
  app_bundle_path?: string;
  version?: string;
  config_path?: string;
  config_exists: boolean;
  status: 'configured' | 'partial' | 'not_configured' | 'not_installed';
  integration_mode: string;
  capabilities: string[];
  backup_path?: string;
  notes?: string[];
}

export interface DetectReport {
  schema_version: string;
  platform: string;
  proxy_port: number;
  detected_count: number;
  configured_count: number;
  harnesses: HarnessInfo[];
}

export interface SetupResult {
  tool: string;
  action: string;
  files?: string[];
  backup?: string;
  diff?: string;
  notes?: string[];
  dry_run: boolean;
}

export interface ConfigureReport {
  schema_version: string;
  dry_run: boolean;
  uninstall: boolean;
  results: SetupResult[];
  summary: Record<string, number>;
}

export interface ProxyStatus {
  running: boolean;
  port?: number;
  pid?: number;
  base_url?: string;
}

export interface CliInstallStatus {
  installed: boolean;
  target_path: string;
  source_path: string;
  in_path: boolean;
}

export interface SnapshotItem {
  id: string;
  label: string;
  created_at: string;
  files_changed: number;
  bytes: number;
  backend?: string;
  repo_path?: string;
}

export interface AuditEventRow {
  ts: string;
  harness: string;
  action: string;
  model: string;
  tokens: number;
  cost_usd: number;
  status: 'allowed' | 'warned' | 'blocked';
}

export interface SpendSummary {
  session_usd: number;
  session_cap_usd: number;
  daily_usd: number;
  daily_cap_usd: number;
  warn_ratio: number;
  loop_threshold: string;
  by_model: { model: string; usd: number }[];
}

export interface DoctorReport {
  healthy: boolean;
  checks: Record<string, unknown>;
}
