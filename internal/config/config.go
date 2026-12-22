package config

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/agent-guardrails/aguard/internal/pricing"
	"github.com/agent-guardrails/aguard/internal/router"
	"gopkg.in/yaml.v3"
)

const (
	DefaultHost               = "127.0.0.1"
	DefaultProxyPort          = 18080
	DefaultMaxPromptUSD       = "2.00"
	DefaultMaxSessionUSD      = "10.00"
	DefaultMaxDayUSD          = "25.00"
	DefaultWarnRatio          = 0.80
	DefaultDayResetTZ         = "UTC"
	DefaultLoopRepeat         = 3
	DefaultLoopRepeatWindowS  = 60
	DefaultMaxRPM             = 40
	DefaultNoProgressCalls    = 12
	DefaultNoProgressUSD      = "3.00"
	DefaultMaxOutputTokens    = 4096
	DefaultMaxFiles           = 50000
	DefaultMaxRepoMB          = 2048
	DefaultRetentionDays      = 14
	DefaultMaxSnapshots       = 50
	DefaultMaxStorageMB       = 5120
	DefaultMaxLogDays         = 30
	DefaultAbortGraceS        = 2
	DefaultSyncTokenEnv       = "AGUARD_SYNC_TOKEN"
)

// SyncConfig controls strictly opt-in, metadata-only Team Governance sync (Track A).
// Enabled defaults to false; local .aguard.yaml or pulled bundles can NEVER enable sync
// or raise tighter local limits.
type SyncConfig struct {
	Enabled          *bool  `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	Endpoint         string `yaml:"endpoint,omitempty" json:"endpoint,omitempty"`
	OrgID            string `yaml:"org_id,omitempty" json:"org_id,omitempty"`
	MemberID         string `yaml:"member_id,omitempty" json:"member_id,omitempty"`
	IncludeRepoHash  *bool  `yaml:"include_repo_hash,omitempty" json:"include_repo_hash,omitempty"`
	TokenEnv         string `yaml:"token_env,omitempty" json:"token_env,omitempty"`
	BundleURL        string `yaml:"bundle_url,omitempty" json:"bundle_url,omitempty"`
	CanaryWebhookURL string `yaml:"canary_webhook_url,omitempty" json:"canary_webhook_url,omitempty"`
}

// MCPServerConfig defines an optional opt-in MCP probe target for `aguard doctor --check-mcp`.
type MCPServerConfig struct {
	Name    string            `yaml:"name"`
	Stdio   string            `yaml:"stdio,omitempty"`
	URL     string            `yaml:"url,omitempty"`
	Headers map[string]string `yaml:"headers,omitempty"`
	Timeout string            `yaml:"timeout,omitempty"`
}

// Config holds effective runtime settings after merging defaults, global config,
// and non-widening repo-local .aguard.yaml.
type Config struct {
	HomeDir string `yaml:"-"`

	Host string `yaml:"host"`
	Port int    `yaml:"port"`

	MaxPromptUSD  string  `yaml:"max_prompt_usd"`
	MaxSessionUSD string  `yaml:"max_session_usd"`
	MaxDayUSD     string  `yaml:"max_day_usd"`
	WarnRatio     float64 `yaml:"warn_ratio"`
	DayResetTZ    string  `yaml:"day_reset_tz"`

	LoopDetect          *bool  `yaml:"loop_detect,omitempty"`
	LoopRepeatThreshold int    `yaml:"loop_repeat_threshold"`
	LoopRepeatWindowS   int    `yaml:"loop_repeat_window_s"`
	MaxRPM              int    `yaml:"max_rpm"`
	NoProgressCalls     int    `yaml:"no_progress_calls"`
	NoProgressUSD       string `yaml:"no_progress_usd"`

	OnUnknownModel            string `yaml:"on_unknown_model"`
	RecordPrompts             *bool  `yaml:"record_prompts,omitempty"`
	InjectUsage               *bool  `yaml:"inject_usage,omitempty"`
	DefaultMaxOutputTokens    int64  `yaml:"default_max_output_tokens"`
	MirrorGoogleGeminiBaseURL *bool  `yaml:"mirror_google_gemini_base_url,omitempty"`
	KillOnTrip                *bool  `yaml:"kill_on_trip,omitempty"`
	AbortGraceS               int    `yaml:"abort_grace_s"`
	RedactArgs                *bool  `yaml:"redact_args,omitempty"`

	CowBackend          string            `yaml:"cow_backend"`
	SnapshotWorkers     int               `yaml:"snapshot_workers"`
	MaxFiles            int               `yaml:"max_files"`
	MaxRepoMB           int64             `yaml:"max_repo_mb"`
	Exclude             []string          `yaml:"exclude,omitempty"`
	RetentionDays       int               `yaml:"retention_days"`
	MaxSnapshotsPerRepo int               `yaml:"max_snapshots_per_repo"`
	MaxStorageMB        int64             `yaml:"max_storage_mb"`
	MaxLogDays          int               `yaml:"max_log_days"`
	MCPServers          []MCPServerConfig `yaml:"mcp_servers,omitempty"`
	Routing             router.Config     `yaml:"routing,omitempty"`
	Sync                SyncConfig        `yaml:"sync,omitempty"`

	// Derived exact nanodollar caps (populated by Finalize).
	MaxPromptND  int64 `yaml:"-"`
	MaxSessionND int64 `yaml:"-"`
	MaxDayND     int64 `yaml:"-"`
	NoProgressND int64 `yaml:"-"`
}

func boolPtr(b bool) *bool { return &b }

// BoolOr returns the dereferenced bool value or fallback if nil.
func BoolOr(p *bool, fallback bool) bool {
	if p == nil {
		return fallback
	}
	return *p
}

// Home resolves AGUARD_HOME or ~/.agent-guardrails.
func Home() (string, error) {
	if env := strings.TrimSpace(os.Getenv("AGUARD_HOME")); env != "" {
		return filepath.Clean(env), nil
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(h, ".agent-guardrails"), nil
}

func (c *Config) ConfigPath() string     { return filepath.Join(c.HomeDir, "config.yaml") }
func (c *Config) PricingPath() string    { return filepath.Join(c.HomeDir, "pricing.yaml") }
func (c *Config) DBPath() string         { return filepath.Join(c.HomeDir, "state.db") }
func (c *Config) SnapshotsDir() string   { return filepath.Join(c.HomeDir, "snapshots") }
func (c *Config) ObjectsDir() string     { return filepath.Join(c.HomeDir, "objects") }
func (c *Config) LogsDir() string        { return filepath.Join(c.HomeDir, "logs", "sessions") }
func (c *Config) ProxyPIDPath() string   { return filepath.Join(c.HomeDir, "proxy.pid") }
func (c *Config) ProxyStatePath() string { return filepath.Join(c.HomeDir, "proxy.json") }

// Defaults returns a Config populated with built-in safe defaults.
func Defaults(homeDir string) *Config {
	c := &Config{
		HomeDir:                   homeDir,
		Host:                      DefaultHost,
		Port:                      0,
		MaxPromptUSD:              DefaultMaxPromptUSD,
		MaxSessionUSD:             DefaultMaxSessionUSD,
		MaxDayUSD:                 DefaultMaxDayUSD,
		WarnRatio:                 DefaultWarnRatio,
		DayResetTZ:                DefaultDayResetTZ,
		LoopDetect:                boolPtr(true),
		LoopRepeatThreshold:       DefaultLoopRepeat,
		LoopRepeatWindowS:         DefaultLoopRepeatWindowS,
		MaxRPM:                    DefaultMaxRPM,
		NoProgressCalls:           DefaultNoProgressCalls,
		NoProgressUSD:             DefaultNoProgressUSD,
		OnUnknownModel:            "warn",
		RecordPrompts:             boolPtr(false),
		InjectUsage:               boolPtr(true),
		DefaultMaxOutputTokens:    DefaultMaxOutputTokens,
		MirrorGoogleGeminiBaseURL: boolPtr(true),
		KillOnTrip:                boolPtr(true),
		AbortGraceS:               DefaultAbortGraceS,
		RedactArgs:                boolPtr(true),
		CowBackend:                "auto",
		MaxFiles:                  DefaultMaxFiles,
		MaxRepoMB:                 DefaultMaxRepoMB,
		RetentionDays:             DefaultRetentionDays,
		MaxSnapshotsPerRepo:       DefaultMaxSnapshots,
		MaxStorageMB:              DefaultMaxStorageMB,
		MaxLogDays:                DefaultMaxLogDays,
		Routing:                   router.Config{Enabled: boolPtr(false)},
		Sync: SyncConfig{
			Enabled:         boolPtr(false),
			IncludeRepoHash: boolPtr(false),
			TokenEnv:        DefaultSyncTokenEnv,
		},
	}
	_ = c.Finalize()
	return c
}

// ValidateLoopback refuses non-loopback bind addresses (0.0.0.0, LAN IPs, ::).
func ValidateLoopback(host string) error {
	h := strings.TrimSpace(host)
	if h == "" {
		return nil
	}
	if strings.EqualFold(h, "localhost") {
		return nil
	}
	ip := net.ParseIP(h)
	if ip == nil {
		return fmt.Errorf("insecure or invalid proxy host %q: must be loopback (127.0.0.1, ::1, or localhost)", host)
	}
	if !ip.IsLoopback() {
		return fmt.Errorf("refusing non-loopback proxy host %q: v0.1 binds strictly to loopback (127.0.0.1)", host)
	}
	return nil
}

// EnsureHome creates the ~/.agent-guardrails hierarchy with 0700 (POSIX) / owner-only DACL (Windows).
func EnsureHome(homeDir string) error {
	dirs := []string{
		homeDir,
		filepath.Join(homeDir, "snapshots"),
		filepath.Join(homeDir, "objects"),
		filepath.Join(homeDir, "logs"),
		filepath.Join(homeDir, "logs", "sessions"),
	}
	for _, d := range dirs {
		if err := ensureSecureDir(d); err != nil {
			return err
		}
	}
	return nil
}

// WriteAtomic writes data to a temp file in the same directory, applies secure perms/DACL, and renames atomically.
func WriteAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".aguard-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = MakeWritable(path)
		if err2 := os.Rename(tmpName, path); err2 != nil {
			return err2
		}
	}
	if perm&0o077 == 0 {
		_ = ensureSecureFile(path, perm)
	}
	cleanup = false
	return nil
}

// Load merges built-in defaults, global $AGUARD_HOME/config.yaml, and
// repo-local <repoRoot>/.aguard.yaml (with strict non-widening cap clamping).
func Load(repoRoot string) (*Config, []string, error) {
	home, err := Home()
	if err != nil {
		return nil, nil, err
	}
	cfg := Defaults(home)
	var warnings []string

	if data, err := os.ReadFile(cfg.ConfigPath()); err == nil {
		if err := mergeYAML(cfg, data); err != nil {
			return nil, nil, fmt.Errorf("parse global config %s: %w", cfg.ConfigPath(), err)
		}
	} else if !os.IsNotExist(err) {
		return nil, nil, fmt.Errorf("read global config %s: %w", cfg.ConfigPath(), err)
	}

	if err := cfg.Finalize(); err != nil {
		return nil, nil, err
	}

	// Repo-local .aguard.yaml: non-widening caps & security invariants only.
	if repoRoot != "" {
		repoCfgPath := filepath.Join(repoRoot, ".aguard.yaml")
		if data, err := os.ReadFile(repoCfgPath); err == nil {
			repoWarnings, err := applyRepoConfig(cfg, data, repoCfgPath)
			if err != nil {
				return nil, nil, err
			}
			warnings = append(warnings, repoWarnings...)
		} else if !os.IsNotExist(err) {
			return nil, nil, fmt.Errorf("read repo config %s: %w", repoCfgPath, err)
		}
	}

	if err := cfg.Finalize(); err != nil {
		return nil, nil, err
	}
	return cfg, warnings, nil
}

func mergeYAML(cfg *Config, data []byte) error {
	var raw Config
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return err
	}
	if raw.Host != "" {
		cfg.Host = raw.Host
	}
	if raw.Port != 0 {
		cfg.Port = raw.Port
	}
	if raw.MaxPromptUSD != "" {
		cfg.MaxPromptUSD = raw.MaxPromptUSD
	}
	if raw.MaxSessionUSD != "" {
		cfg.MaxSessionUSD = raw.MaxSessionUSD
	}
	if raw.MaxDayUSD != "" {
		cfg.MaxDayUSD = raw.MaxDayUSD
	}
	if raw.WarnRatio > 0 && raw.WarnRatio <= 1 {
		cfg.WarnRatio = raw.WarnRatio
	}
	if raw.DayResetTZ != "" {
		cfg.DayResetTZ = raw.DayResetTZ
	}
	if raw.LoopDetect != nil {
		cfg.LoopDetect = raw.LoopDetect
	}
	if raw.LoopRepeatThreshold > 0 {
		cfg.LoopRepeatThreshold = raw.LoopRepeatThreshold
	}
	if raw.LoopRepeatWindowS > 0 {
		cfg.LoopRepeatWindowS = raw.LoopRepeatWindowS
	}
	if raw.MaxRPM > 0 {
		cfg.MaxRPM = raw.MaxRPM
	}
	if raw.NoProgressCalls > 0 {
		cfg.NoProgressCalls = raw.NoProgressCalls
	}
	if raw.NoProgressUSD != "" {
		cfg.NoProgressUSD = raw.NoProgressUSD
	}
	if raw.OnUnknownModel != "" {
		cfg.OnUnknownModel = strings.ToLower(raw.OnUnknownModel)
	}
	if raw.RecordPrompts != nil {
		cfg.RecordPrompts = raw.RecordPrompts
	}
	if raw.InjectUsage != nil {
		cfg.InjectUsage = raw.InjectUsage
	}
	if raw.DefaultMaxOutputTokens > 0 {
		cfg.DefaultMaxOutputTokens = raw.DefaultMaxOutputTokens
	}
	if raw.MirrorGoogleGeminiBaseURL != nil {
		cfg.MirrorGoogleGeminiBaseURL = raw.MirrorGoogleGeminiBaseURL
	}
	if raw.KillOnTrip != nil {
		cfg.KillOnTrip = raw.KillOnTrip
	}
	if raw.AbortGraceS > 0 {
		cfg.AbortGraceS = raw.AbortGraceS
	}
	if raw.RedactArgs != nil {
		cfg.RedactArgs = raw.RedactArgs
	}
	if raw.CowBackend != "" {
		cfg.CowBackend = strings.ToLower(raw.CowBackend)
	}
	if raw.SnapshotWorkers > 0 {
		cfg.SnapshotWorkers = raw.SnapshotWorkers
	}
	if raw.MaxFiles > 0 {
		cfg.MaxFiles = raw.MaxFiles
	}
	if raw.MaxRepoMB > 0 {
		cfg.MaxRepoMB = raw.MaxRepoMB
	}
	if len(raw.Exclude) > 0 {
		cfg.Exclude = append(cfg.Exclude, raw.Exclude...)
	}
	if raw.RetentionDays > 0 {
		cfg.RetentionDays = raw.RetentionDays
	}
	if raw.MaxSnapshotsPerRepo > 0 {
		cfg.MaxSnapshotsPerRepo = raw.MaxSnapshotsPerRepo
	}
	if raw.MaxStorageMB > 0 {
		cfg.MaxStorageMB = raw.MaxStorageMB
	}
	if raw.MaxLogDays > 0 {
		cfg.MaxLogDays = raw.MaxLogDays
	}
	if len(raw.MCPServers) > 0 {
		cfg.MCPServers = append(cfg.MCPServers, raw.MCPServers...)
	}
	if raw.Routing.Enabled != nil {
		cfg.Routing.Enabled = raw.Routing.Enabled
	}
	if len(raw.Routing.Rules) > 0 {
		cfg.Routing.Rules = append([]router.Rule(nil), raw.Routing.Rules...)
	}
	if raw.Sync.Enabled != nil {
		cfg.Sync.Enabled = raw.Sync.Enabled
	}
	if raw.Sync.Endpoint != "" {
		cfg.Sync.Endpoint = raw.Sync.Endpoint
	}
	if raw.Sync.OrgID != "" {
		cfg.Sync.OrgID = raw.Sync.OrgID
	}
	if raw.Sync.MemberID != "" {
		cfg.Sync.MemberID = raw.Sync.MemberID
	}
	if raw.Sync.IncludeRepoHash != nil {
		cfg.Sync.IncludeRepoHash = raw.Sync.IncludeRepoHash
	}
	if raw.Sync.TokenEnv != "" {
		cfg.Sync.TokenEnv = raw.Sync.TokenEnv
	}
	if raw.Sync.BundleURL != "" {
		cfg.Sync.BundleURL = raw.Sync.BundleURL
	}
	if raw.Sync.CanaryWebhookURL != "" {
		cfg.Sync.CanaryWebhookURL = raw.Sync.CanaryWebhookURL
	}
	return nil
}

func applyRepoConfig(global *Config, data []byte, path string) ([]string, error) {
	var raw Config
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse repo config %s: %w", path, err)
	}
	var warnings []string

	clampCap := func(name, repoVal string, globalND int64, dstUSD *string, dstND *int64) error {
		if strings.TrimSpace(repoVal) == "" {
			return nil
		}
		repoND, err := pricing.ParseUSDToNano(repoVal)
		if err != nil {
			return fmt.Errorf("repo config %s invalid %s: %w", path, name, err)
		}
		if repoND < 0 {
			return fmt.Errorf("repo config %s negative %s", path, name)
		}
		if repoND > globalND {
			warnings = append(warnings, fmt.Sprintf("config_cap_clamped: %s requested %s=%s above global ceiling %s; clamped to %s",
				path, name, repoVal, pricing.FormatNano(globalND), pricing.FormatNano(globalND)))
			return nil
		}
		*dstUSD = repoVal
		*dstND = repoND
		return nil
	}

	if err := clampCap("max_prompt_usd", raw.MaxPromptUSD, global.MaxPromptND, &global.MaxPromptUSD, &global.MaxPromptND); err != nil {
		return nil, err
	}
	if err := clampCap("max_session_usd", raw.MaxSessionUSD, global.MaxSessionND, &global.MaxSessionUSD, &global.MaxSessionND); err != nil {
		return nil, err
	}
	if err := clampCap("max_day_usd", raw.MaxDayUSD, global.MaxDayND, &global.MaxDayUSD, &global.MaxDayND); err != nil {
		return nil, err
	}
	if raw.LoopDetect != nil && !*raw.LoopDetect {
		warnings = append(warnings, fmt.Sprintf("config_cap_clamped: %s cannot disable loop_detect; ignored", path))
	}
	if raw.RecordPrompts != nil && *raw.RecordPrompts && !BoolOr(global.RecordPrompts, false) {
		warnings = append(warnings, fmt.Sprintf("config_cap_clamped: %s cannot enable record_prompts; ignored", path))
	}
	if raw.RedactArgs != nil && !*raw.RedactArgs {
		warnings = append(warnings, fmt.Sprintf("config_cap_clamped: %s cannot disable redact_args; ignored", path))
	}
	if raw.Host != "" && raw.Host != global.Host {
		warnings = append(warnings, fmt.Sprintf("config_cap_clamped: %s cannot override proxy host; ignored", path))
	}
	if raw.WarnRatio > 0 && raw.WarnRatio < global.WarnRatio {
		global.WarnRatio = raw.WarnRatio
	}
	if raw.MaxRPM > 0 && raw.MaxRPM < global.MaxRPM {
		global.MaxRPM = raw.MaxRPM
	}
	if raw.LoopRepeatThreshold > 0 && raw.LoopRepeatThreshold < global.LoopRepeatThreshold {
		global.LoopRepeatThreshold = raw.LoopRepeatThreshold
	}
	if raw.NoProgressCalls > 0 && raw.NoProgressCalls < global.NoProgressCalls {
		global.NoProgressCalls = raw.NoProgressCalls
	}
	if raw.NoProgressUSD != "" {
		if nd, err := pricing.ParseUSDToNano(raw.NoProgressUSD); err == nil && nd > 0 && nd < global.NoProgressND {
			global.NoProgressUSD = raw.NoProgressUSD
			global.NoProgressND = nd
		}
	}
	if len(raw.Exclude) > 0 {
		global.Exclude = append(global.Exclude, raw.Exclude...)
	}
	if raw.MaxFiles > 0 && raw.MaxFiles < global.MaxFiles {
		global.MaxFiles = raw.MaxFiles
	}
	if raw.MaxRepoMB > 0 && raw.MaxRepoMB < global.MaxRepoMB {
		global.MaxRepoMB = raw.MaxRepoMB
	}
	if len(raw.MCPServers) > 0 {
		global.MCPServers = append(global.MCPServers, raw.MCPServers...)
	}
	if raw.Routing.Enabled != nil || len(raw.Routing.Rules) > 0 {
		mergedRouting, rw := router.MergeNonWidening(global.Routing, raw.Routing, path)
		global.Routing = mergedRouting
		warnings = append(warnings, rw...)
	}
	if raw.Sync.Enabled != nil && *raw.Sync.Enabled && !BoolOr(global.Sync.Enabled, false) {
		warnings = append(warnings, fmt.Sprintf("config_cap_clamped: %s cannot enable sync.enabled; ignored", path))
	}
	if raw.Sync.IncludeRepoHash != nil && *raw.Sync.IncludeRepoHash && !BoolOr(global.Sync.IncludeRepoHash, false) {
		warnings = append(warnings, fmt.Sprintf("config_cap_clamped: %s cannot enable sync.include_repo_hash; ignored", path))
	}
	if raw.Sync.Endpoint != "" && raw.Sync.Endpoint != global.Sync.Endpoint {
		warnings = append(warnings, fmt.Sprintf("config_cap_clamped: %s cannot override sync.endpoint; ignored", path))
	}
	if raw.Sync.BundleURL != "" && raw.Sync.BundleURL != global.Sync.BundleURL {
		warnings = append(warnings, fmt.Sprintf("config_cap_clamped: %s cannot override sync.bundle_url; ignored", path))
	}
	if raw.Sync.CanaryWebhookURL != "" && raw.Sync.CanaryWebhookURL != global.Sync.CanaryWebhookURL {
		warnings = append(warnings, fmt.Sprintf("config_cap_clamped: %s cannot override sync.canary_webhook_url; ignored", path))
	}
	if raw.Sync.TokenEnv != "" && raw.Sync.TokenEnv != global.Sync.TokenEnv {
		warnings = append(warnings, fmt.Sprintf("config_cap_clamped: %s cannot override sync.token_env; ignored", path))
	}
	return warnings, nil
}

// Finalize parses USD strings to nanodollars and validates host/mode invariants.
func (c *Config) Finalize() error {
	if err := ValidateLoopback(c.Host); err != nil {
		return err
	}
	var err error
	if c.MaxPromptND, err = pricing.ParseUSDToNano(c.MaxPromptUSD); err != nil || c.MaxPromptND < 0 {
		return fmt.Errorf("invalid max_prompt_usd %q", c.MaxPromptUSD)
	}
	if c.MaxSessionND, err = pricing.ParseUSDToNano(c.MaxSessionUSD); err != nil || c.MaxSessionND < 0 {
		return fmt.Errorf("invalid max_session_usd %q", c.MaxSessionUSD)
	}
	if c.MaxDayND, err = pricing.ParseUSDToNano(c.MaxDayUSD); err != nil || c.MaxDayND < 0 {
		return fmt.Errorf("invalid max_day_usd %q", c.MaxDayUSD)
	}
	if c.NoProgressND, err = pricing.ParseUSDToNano(c.NoProgressUSD); err != nil || c.NoProgressND < 0 {
		return fmt.Errorf("invalid no_progress_usd %q", c.NoProgressUSD)
	}
	switch c.OnUnknownModel {
	case "warn", "block":
	default:
		return fmt.Errorf("invalid on_unknown_model %q (must be warn or block)", c.OnUnknownModel)
	}
	switch c.CowBackend {
	case "", "auto", "apfs_clonefile", "reflink", "refs_clone", "cas":
		if c.CowBackend == "" {
			c.CowBackend = "auto"
		}
	default:
		return fmt.Errorf("invalid cow_backend %q (must be auto, apfs_clonefile, reflink, refs_clone, or cas)", c.CowBackend)
	}
	if err := router.Validate(c.Routing, nil); err != nil {
		return err
	}
	return nil
}

// MarshalDefaultYAML renders a documented default config.yaml.
func MarshalDefaultYAML(c *Config) ([]byte, error) {
	return yaml.Marshal(c)
}
