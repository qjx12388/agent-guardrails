package harness

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/agent-guardrails/aguard/internal/config"
	"github.com/agent-guardrails/aguard/internal/setup"
)

const (
	StatusConfigured    = "configured"
	StatusPartial       = "partial"
	StatusNotConfigured = "not_configured"
	StatusNotInstalled  = "not_installed"
)

// DetectOptions parameterizes local harness discovery for deterministic tests.
type DetectOptions struct {
	HomeDir    string
	RepoRoot   string
	GOOS       string
	PathEnv    string
	AppsDir    string
	Shell      string
	ProxyPort  int
	LookPath   func(string) (string, error)
	RunVersion func(string, ...string) string
}

// HarnessInfo describes one AI coding harness and its guardrail integration status.
type HarnessInfo struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Category        string   `json:"category"` // cli_agent|ide_agent|editor_extension
	Installed       bool     `json:"installed"`
	BinaryPath      string   `json:"binary_path,omitempty"`
	AppBundlePath   string   `json:"app_bundle_path,omitempty"`
	Version         string   `json:"version,omitempty"`
	ConfigPath      string   `json:"config_path,omitempty"`
	ConfigExists    bool     `json:"config_exists"`
	Status          string   `json:"status"` // configured|partial|not_configured|not_installed
	IntegrationMode string   `json:"integration_mode"`
	Capabilities    []string `json:"capabilities"`
	BackupPath      string   `json:"backup_path,omitempty"`
	Notes           []string `json:"notes,omitempty"`
}

// DetectReport is the versioned JSON payload returned by `aguard harness detect --json`.
type DetectReport struct {
	SchemaVersion   string        `json:"schema_version"`
	Platform        string        `json:"platform"`
	ProxyPort       int           `json:"proxy_port"`
	DetectedCount   int           `json:"detected_count"`
	ConfiguredCount int           `json:"configured_count"`
	Harnesses       []HarnessInfo `json:"harnesses"`
}

type harnessSpec struct {
	id              string
	name            string
	category        string
	binaries        []string
	extraBinPaths   func(home string) []string
	appBundles      []string
	configPath      func(home, repo, shell string) string
	altConfigPaths  func(home, repo string) []string
	extGlob         func(home string) string
	integrationMode string
	capabilities    []string
	versionArgs     []string
	configuredCheck func(home, repo, shell, configPath string) string
	backupPath      func(home, repo, shell, configPath string) string
	notes           []string
}

func resolveShellName(optShell string) string {
	s := strings.ToLower(strings.TrimSpace(optShell))
	if s == "" {
		base := strings.ToLower(filepath.Base(os.Getenv("SHELL")))
		if strings.Contains(base, "bash") {
			return "bash"
		}
		if strings.Contains(base, "pwsh") || strings.Contains(base, "powershell") {
			return "powershell"
		}
		return "zsh"
	}
	if s == "pwsh" {
		return "powershell"
	}
	return s
}

func shellRCPath(home, shell string) string {
	switch shell {
	case "bash":
		return filepath.Join(home, ".bashrc")
	case "powershell":
		if prof := strings.TrimSpace(os.Getenv("PROFILE")); prof != "" {
			return prof
		}
		return filepath.Join(home, "Documents", "PowerShell", "Microsoft.PowerShell_profile.ps1")
	default:
		return filepath.Join(home, ".zshrc")
	}
}

func envFilePath(home, id string) string {
	return filepath.Join(home, ".aguard", id+"-proxy.env")
}

func fenceStart(id string) string {
	if id == "codex" {
		return "# >>> aguard codex >>>"
	}
	return "# >>> aguard " + id + " >>>"
}

func fenceEnd(id string) string {
	if id == "codex" {
		return "# <<< aguard codex <<<"
	}
	return "# <<< aguard " + id + " <<<"
}

func fileContains(path, substr string) bool {
	if path == "" {
		return false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return strings.Contains(string(data), substr)
}

func fileExists(path string) bool {
	if path == "" {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}

func dirExists(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func existingBackup(targetPath string) string {
	if targetPath == "" {
		return ""
	}
	bak := targetPath + setup.BackupSuffix
	if fileExists(bak) {
		return bak
	}
	return ""
}

func defaultVersionProbe(binPath string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	if len(args) == 0 {
		args = []string{"--version"}
	}
	cmd := exec.CommandContext(ctx, binPath, args...)
	out, err := cmd.Output()
	if err != nil && len(out) == 0 {
		return ""
	}
	line := strings.TrimSpace(string(out))
	if idx := strings.IndexByte(line, '\n'); idx >= 0 {
		line = strings.TrimSpace(line[:idx])
	}
	if len(line) > 80 {
		line = line[:80]
	}
	return line
}

func allSpecs() []harnessSpec {
	return []harnessSpec{
		{
			id:       "claude-code",
			name:     "Claude Code",
			category: "cli_agent",
			binaries: []string{"claude"},
			extraBinPaths: func(home string) []string {
				return []string{
					filepath.Join(home, ".local", "bin", "claude"),
					filepath.Join(home, ".npm-global", "bin", "claude"),
					"/opt/homebrew/bin/claude",
					"/usr/local/bin/claude",
				}
			},
			configPath:      func(home, _, _ string) string { return filepath.Join(home, ".claude", "settings.json") },
			integrationMode: "hooks_and_proxy",
			capabilities:    []string{"pre_turn_snapshot", "spend_proxy", "mcp_diagnostics"},
			configuredCheck: func(home, repo, _, cfg string) string {
				if fileContains(cfg, setup.PreTurnCommand) {
					return StatusConfigured
				}
				if repo != "" && fileContains(filepath.Join(repo, ".claude", "settings.json"), setup.PreTurnCommand) {
					return StatusConfigured
				}
				return StatusNotConfigured
			},
			backupPath: func(_, _, _, cfg string) string { return existingBackup(cfg) },
		},
		{
			id:       "codex",
			name:     "Codex CLI",
			category: "cli_agent",
			binaries: []string{"codex"},
			extraBinPaths: func(home string) []string {
				return []string{
					filepath.Join(home, ".local", "bin", "codex"),
					"/opt/homebrew/bin/codex",
					"/usr/local/bin/codex",
				}
			},
			configPath:      func(home, _, _ string) string { return filepath.Join(home, ".codex", "config.toml") },
			integrationMode: "shell_wrapper",
			capabilities:    []string{"pre_turn_snapshot", "spend_proxy", "budget_caps"},
			configuredCheck: func(home, _, shell, _ string) string {
				if fileContains(shellRCPath(home, shell), fenceStart("codex")) {
					return StatusConfigured
				}
				return StatusNotConfigured
			},
			backupPath: func(home, _, shell, _ string) string { return existingBackup(shellRCPath(home, shell)) },
		},
		{
			id:       "cursor",
			name:     "Cursor",
			category: "ide_agent",
			binaries: []string{"cursor"},
			extraBinPaths: func(home string) []string {
				return []string{
					filepath.Join(home, ".local", "bin", "cursor"),
					"/usr/local/bin/cursor",
				}
			},
			appBundles:      []string{"Cursor.app"},
			configPath:      func(home, _, _ string) string { return filepath.Join(home, ".cursor", "mcp.json") },
			integrationMode: "mcp_and_proxy",
			capabilities:    []string{"spend_proxy", "pre_turn_snapshot", "billing_audit"},
			configuredCheck: func(home, repo, _, _ string) string {
				hasEnv := fileContains(envFilePath(home, "cursor"), "AGUARD_MANAGED=cursor")
				hasTask := repo != "" && fileContains(filepath.Join(repo, ".vscode", "tasks.json"), "aguard: pre-turn snapshot")
				if hasEnv || hasTask {
					return StatusConfigured
				}
				return StatusNotConfigured
			},
			backupPath: func(_, repo, _, _ string) string {
				if repo != "" {
					if b := existingBackup(filepath.Join(repo, ".vscode", "tasks.json")); b != "" {
						return b
					}
				}
				return ""
			},
			notes: []string{"Bundled Cursor Pro credits bypass *_BASE_URL overrides; use aguard audit for receipt reconciliation."},
		},
		{
			id:       "opencode",
			name:     "OpenCode",
			category: "cli_agent",
			binaries: []string{"opencode"},
			extraBinPaths: func(home string) []string {
				return []string{
					filepath.Join(home, ".opencode", "bin", "opencode"),
					filepath.Join(home, ".local", "bin", "opencode"),
					"/opt/homebrew/bin/opencode",
					"/usr/local/bin/opencode",
				}
			},
			configPath:      func(home, _, _ string) string { return filepath.Join(home, ".config", "opencode", "opencode.json") },
			integrationMode: "shell_wrapper",
			capabilities:    []string{"pre_turn_snapshot", "spend_proxy", "budget_caps"},
			configuredCheck: func(home, _, shell, _ string) string {
				if fileContains(shellRCPath(home, shell), fenceStart("opencode")) {
					return StatusConfigured
				}
				return StatusNotConfigured
			},
			backupPath: func(home, _, shell, _ string) string { return existingBackup(shellRCPath(home, shell)) },
		},
		{
			id:       "kimi-code",
			name:     "Kimi Code",
			category: "cli_agent",
			binaries: []string{"kimi"},
			extraBinPaths: func(home string) []string {
				return []string{
					filepath.Join(home, ".kimi-code", "bin", "kimi"),
					filepath.Join(home, ".local", "bin", "kimi"),
					"/opt/homebrew/bin/kimi",
					"/usr/local/bin/kimi",
				}
			},
			configPath:      func(home, _, _ string) string { return filepath.Join(home, ".kimi", "config.toml") },
			integrationMode: "shell_wrapper",
			capabilities:    []string{"pre_turn_snapshot", "spend_proxy", "budget_caps"},
			configuredCheck: func(home, _, shell, _ string) string {
				if fileContains(shellRCPath(home, shell), fenceStart("kimi-code")) {
					return StatusConfigured
				}
				return StatusNotConfigured
			},
			backupPath: func(home, _, shell, _ string) string { return existingBackup(shellRCPath(home, shell)) },
		},
		{
			id:       "gemini-cli",
			name:     "Gemini CLI",
			category: "cli_agent",
			binaries: []string{"gemini"},
			extraBinPaths: func(home string) []string {
				return []string{
					filepath.Join(home, ".local", "bin", "gemini"),
					"/opt/homebrew/bin/gemini",
					"/usr/local/bin/gemini",
				}
			},
			configPath:      func(home, _, _ string) string { return filepath.Join(home, ".gemini", "settings.json") },
			integrationMode: "shell_wrapper",
			capabilities:    []string{"pre_turn_snapshot", "spend_proxy", "budget_caps"},
			configuredCheck: func(home, _, shell, _ string) string {
				if fileContains(shellRCPath(home, shell), fenceStart("gemini-cli")) {
					return StatusConfigured
				}
				return StatusNotConfigured
			},
			backupPath: func(home, _, shell, _ string) string { return existingBackup(shellRCPath(home, shell)) },
		},
		{
			id:       "antigravity-cli",
			name:     "Antigravity CLI",
			category: "cli_agent",
			binaries: []string{"agy"},
			extraBinPaths: func(home string) []string {
				return []string{
					filepath.Join(home, ".local", "bin", "agy"),
					filepath.Join(home, ".gemini", "antigravity-cli", "bin", "agy"),
					"/opt/homebrew/bin/agy",
					"/usr/local/bin/agy",
				}
			},
			appBundles: []string{"Antigravity.app"},
			configPath: func(home, _, _ string) string {
				return filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
			},
			altConfigPaths: func(home, _ string) []string {
				return []string{
					filepath.Join(home, ".gemini", "config", "config.json"),
					filepath.Join(home, ".gemini", "config", "mcp_config.json"),
				}
			},
			integrationMode: "shell_wrapper",
			capabilities:    []string{"pre_turn_snapshot", "spend_proxy", "budget_caps"},
			configuredCheck: func(home, _, shell, _ string) string {
				if fileContains(shellRCPath(home, shell), fenceStart("antigravity-cli")) {
					return StatusConfigured
				}
				return StatusNotConfigured
			},
			backupPath: func(home, _, shell, _ string) string { return existingBackup(shellRCPath(home, shell)) },
			notes:      []string{"Account-authenticated Antigravity sessions may bypass *_BASE_URL spend metering; use agy-safe for pre-turn CoW /undo snapshots and CLI wrapping."},
		},
		{
			id:         "windsurf",
			name:       "Windsurf",
			category:   "ide_agent",
			binaries:   []string{"windsurf"},
			appBundles: []string{"Windsurf.app"},
			configPath: func(home, _, _ string) string {
				return filepath.Join(home, ".codeium", "windsurf", "mcp_config.json")
			},
			integrationMode: "proxy_env",
			capabilities:    []string{"spend_proxy", "mcp_diagnostics"},
			configuredCheck: func(home, _, _, _ string) string {
				if fileContains(envFilePath(home, "windsurf"), "AGUARD_MANAGED=windsurf") {
					return StatusConfigured
				}
				return StatusNotConfigured
			},
			backupPath: func(home, _, _, _ string) string { return existingBackup(envFilePath(home, "windsurf")) },
		},
		{
			id:       "aider",
			name:     "Aider",
			category: "cli_agent",
			binaries: []string{"aider"},
			extraBinPaths: func(home string) []string {
				return []string{
					filepath.Join(home, ".local", "bin", "aider"),
					"/opt/homebrew/bin/aider",
					"/usr/local/bin/aider",
				}
			},
			configPath:      func(home, _, _ string) string { return filepath.Join(home, ".aider.conf.yml") },
			integrationMode: "shell_wrapper",
			capabilities:    []string{"pre_turn_snapshot", "spend_proxy", "budget_caps"},
			configuredCheck: func(home, _, shell, _ string) string {
				if fileContains(shellRCPath(home, shell), fenceStart("aider")) {
					return StatusConfigured
				}
				return StatusNotConfigured
			},
			backupPath: func(home, _, shell, _ string) string { return existingBackup(shellRCPath(home, shell)) },
		},
		{
			id:       "cline",
			name:     "Cline / Continue",
			category: "editor_extension",
			configPath: func(home, _, _ string) string {
				return filepath.Join(home, ".continue", "config.yaml")
			},
			extGlob: func(home string) string {
				return filepath.Join(home, ".vscode", "extensions", "saoudrizwan.claude-dev-*")
			},
			altConfigPaths: func(home, _ string) []string {
				return []string{filepath.Join(home, ".continue", "config.json")}
			},
			integrationMode: "proxy_env",
			capabilities:    []string{"spend_proxy", "billing_audit"},
			configuredCheck: func(home, _, _, _ string) string {
				if fileContains(envFilePath(home, "cline"), "AGUARD_MANAGED=cline") {
					return StatusConfigured
				}
				return StatusNotConfigured
			},
			backupPath: func(home, _, _, _ string) string { return existingBackup(envFilePath(home, "cline")) },
		},
		{
			id:       "goose",
			name:     "Goose",
			category: "cli_agent",
			binaries: []string{"goose"},
			extraBinPaths: func(home string) []string {
				return []string{
					filepath.Join(home, ".local", "bin", "goose"),
					"/opt/homebrew/bin/goose",
					"/usr/local/bin/goose",
				}
			},
			configPath:      func(home, _, _ string) string { return filepath.Join(home, ".config", "goose", "config.yaml") },
			integrationMode: "shell_wrapper",
			capabilities:    []string{"pre_turn_snapshot", "spend_proxy", "budget_caps"},
			configuredCheck: func(home, _, shell, _ string) string {
				if fileContains(shellRCPath(home, shell), fenceStart("goose")) {
					return StatusConfigured
				}
				return StatusNotConfigured
			},
			backupPath: func(home, _, shell, _ string) string { return existingBackup(shellRCPath(home, shell)) },
		},
	}
}

// Detect scans the host read-only for all supported AI coding harnesses.
func Detect(opts DetectOptions) (*DetectReport, error) {
	home := opts.HomeDir
	if home == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		home = h
	}
	goos := opts.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	shell := resolveShellName(opts.Shell)
	port := opts.ProxyPort
	if port <= 0 {
		port = config.DefaultProxyPort
	}
	appsDir := opts.AppsDir
	if appsDir == "" && goos == "darwin" {
		appsDir = "/Applications"
	}
	lookPath := opts.LookPath
	if lookPath == nil {
		if opts.PathEnv != "" {
			lookPath = func(bin string) (string, error) {
				for _, dir := range filepath.SplitList(opts.PathEnv) {
					cand := filepath.Join(dir, bin)
					if info, err := os.Stat(cand); err == nil && !info.IsDir() {
						return cand, nil
					}
				}
				return "", exec.ErrNotFound
			}
		} else {
			lookPath = exec.LookPath
		}
	}
	runVer := opts.RunVersion
	if runVer == nil {
		runVer = defaultVersionProbe
	}

	report := &DetectReport{
		SchemaVersion: "1",
		Platform:      goos,
		ProxyPort:     port,
		Harnesses:     make([]HarnessInfo, 0, len(allSpecs())),
	}

	for _, sp := range allSpecs() {
		info := HarnessInfo{
			ID:              sp.id,
			Name:            sp.name,
			Category:        sp.category,
			IntegrationMode: sp.integrationMode,
			Capabilities:    append([]string(nil), sp.capabilities...),
			Status:          StatusNotInstalled,
			Notes:           append([]string(nil), sp.notes...),
		}

		// Locate CLI binary on PATH first, then known user install locations.
		for _, b := range sp.binaries {
			if found, err := lookPath(b); err == nil && found != "" {
				info.BinaryPath = found
				break
			}
		}
		if info.BinaryPath == "" && sp.extraBinPaths != nil && opts.PathEnv == "" && opts.LookPath == nil {
			for _, cand := range sp.extraBinPaths(home) {
				if st, err := os.Stat(cand); err == nil && !st.IsDir() {
					info.BinaryPath = cand
					break
				}
			}
		} else if info.BinaryPath == "" && sp.extraBinPaths != nil && opts.HomeDir != "" {
			// When HomeDir is explicitly overridden (e.g. unit tests), still check home-relative paths only.
			for _, cand := range sp.extraBinPaths(home) {
				if strings.HasPrefix(cand, home) {
					if st, err := os.Stat(cand); err == nil && !st.IsDir() {
						info.BinaryPath = cand
						break
					}
				}
			}
		}

		// Locate macOS app bundle if applicable.
		if appsDir != "" {
			for _, bundle := range sp.appBundles {
				cand := filepath.Join(appsDir, bundle)
				if dirExists(cand) {
					info.AppBundlePath = cand
					break
				}
				userCand := filepath.Join(home, "Applications", bundle)
				if dirExists(userCand) {
					info.AppBundlePath = userCand
					break
				}
			}
		}

		// Config path and existence check.
		cfgPath := sp.configPath(home, opts.RepoRoot, shell)
		info.ConfigPath = cfgPath
		info.ConfigExists = fileExists(cfgPath)
		if !info.ConfigExists && sp.altConfigPaths != nil {
			for _, alt := range sp.altConfigPaths(home, opts.RepoRoot) {
				if fileExists(alt) {
					info.ConfigPath = alt
					info.ConfigExists = true
					break
				}
			}
		}

		// Extension glob detection (e.g. VS Code Cline extension).
		extFound := false
		if sp.extGlob != nil {
			if matches, err := filepath.Glob(sp.extGlob(home)); err == nil && len(matches) > 0 {
				extFound = true
			}
		}

		info.Installed = info.BinaryPath != "" || info.AppBundlePath != "" || info.ConfigExists || extFound
		if info.BinaryPath != "" {
			info.Version = runVer(info.BinaryPath, sp.versionArgs...)
		}

		if info.Installed {
			report.DetectedCount++
			info.Status = sp.configuredCheck(home, opts.RepoRoot, shell, info.ConfigPath)
			if info.Status == StatusConfigured {
				report.ConfiguredCount++
			}
			info.BackupPath = sp.backupPath(home, opts.RepoRoot, shell, info.ConfigPath)
		}

		report.Harnesses = append(report.Harnesses, info)
	}

	return report, nil
}
