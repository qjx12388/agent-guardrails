package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/agent-guardrails/aguard/internal/config"
	"github.com/agent-guardrails/aguard/internal/pricing"
	"github.com/agent-guardrails/aguard/internal/redact"
	"github.com/agent-guardrails/aguard/internal/setup"
)

// ConfigureOptions drives safe reversible configuration across one or more harnesses.
type ConfigureOptions struct {
	IDs           []string
	AllDetected   bool
	DryRun        bool
	Uninstall     bool
	Scope         string // claude-code: user|project
	Shell         string // zsh|bash|powershell
	Port          int
	RepoRoot      string
	HomeDir       string
	MaxSessionUSD string
	MaxDayUSD     string
	DetectOpts    *DetectOptions
}

// ConfigureReport is the versioned JSON payload returned by `aguard harness configure --json`.
type ConfigureReport struct {
	SchemaVersion string         `json:"schema_version"`
	DryRun        bool           `json:"dry_run"`
	Uninstall     bool           `json:"uninstall"`
	Results       []setup.Result `json:"results"`
	Summary       map[string]int `json:"summary"`
}

func resolveHome(optHome string) (string, error) {
	if optHome != "" {
		return filepath.Clean(optHome), nil
	}
	return os.UserHomeDir()
}

func targetPerm(path string) os.FileMode {
	info, err := os.Stat(path)
	if err != nil {
		return 0o600
	}
	perm := info.Mode().Perm()
	if perm&0o002 != 0 {
		return 0o600
	}
	return perm
}

func backupOnce(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	bakPath := path + setup.BackupSuffix
	if _, err := os.Stat(bakPath); err == nil {
		return bakPath, nil
	}
	if err := config.WriteAtomic(bakPath, data, 0o600); err != nil {
		return "", fmt.Errorf("write backup %s: %w", bakPath, err)
	}
	return bakPath, nil
}

func isKnownHarness(id string) bool {
	for _, sp := range allSpecs() {
		if sp.id == id {
			return true
		}
	}
	return false
}

// Configure applies or uninstalls aguard integration for the requested harnesses.
// Every Diff preview is strictly passed through redact.Text before returning.
func Configure(opts ConfigureOptions) (*ConfigureReport, error) {
	home, err := resolveHome(opts.HomeDir)
	if err != nil {
		return nil, err
	}
	port := opts.Port
	if port <= 0 {
		port = config.DefaultProxyPort
	}
	if port > 65535 {
		return nil, fmt.Errorf("invalid --port %d (must be 1..65535)", port)
	}
	shell := resolveShellName(opts.Shell)
	maxSess := strings.TrimSpace(opts.MaxSessionUSD)
	if maxSess == "" {
		maxSess = config.DefaultMaxSessionUSD
	}
	maxDay := strings.TrimSpace(opts.MaxDayUSD)
	if maxDay == "" {
		maxDay = config.DefaultMaxDayUSD
	}
	if _, err := pricing.ParseUSDToNano(maxSess); err != nil {
		return nil, fmt.Errorf("invalid --max-session-usd %q: %w", maxSess, err)
	}
	if _, err := pricing.ParseUSDToNano(maxDay); err != nil {
		return nil, fmt.Errorf("invalid --max-day-usd %q: %w", maxDay, err)
	}

	targetIDs := make([]string, 0, len(opts.IDs))
	if opts.AllDetected {
		dOpts := DetectOptions{
			HomeDir:   home,
			RepoRoot:  opts.RepoRoot,
			Shell:     shell,
			ProxyPort: port,
		}
		if opts.DetectOpts != nil {
			dOpts = *opts.DetectOpts
			if dOpts.HomeDir == "" {
				dOpts.HomeDir = home
			}
			if dOpts.ProxyPort == 0 {
				dOpts.ProxyPort = port
			}
			if dOpts.Shell == "" {
				dOpts.Shell = shell
			}
		}
		det, err := Detect(dOpts)
		if err != nil {
			return nil, err
		}
		for _, h := range det.Harnesses {
			if h.Installed {
				targetIDs = append(targetIDs, h.ID)
			}
		}
	} else {
		for _, raw := range opts.IDs {
			id := strings.ToLower(strings.TrimSpace(raw))
			if id != "" {
				targetIDs = append(targetIDs, id)
			}
		}
	}
	if len(targetIDs) == 0 && !opts.AllDetected {
		return nil, fmt.Errorf("specify at least one harness ID or --all-detected")
	}
	for _, id := range targetIDs {
		if !isKnownHarness(id) {
			return nil, fmt.Errorf("unknown harness %q", id)
		}
	}

	scope := opts.Scope
	if scope == "" {
		scope = "user"
	}

	report := &ConfigureReport{
		SchemaVersion: "1",
		DryRun:        opts.DryRun,
		Uninstall:     opts.Uninstall,
		Results:       make([]setup.Result, 0, len(targetIDs)),
		Summary:       map[string]int{},
	}

	baseSetup := setup.Options{
		Scope:         scope,
		Shell:         shell,
		Port:          port,
		DryRun:        opts.DryRun,
		Uninstall:     opts.Uninstall,
		RepoRoot:      opts.RepoRoot,
		HomeDir:       home,
		MaxSessionUSD: maxSess,
		MaxDayUSD:     maxDay,
	}

	for _, id := range targetIDs {
		res, err := configureOne(id, home, shell, port, maxSess, maxDay, opts.DryRun, opts.Uninstall, baseSetup)
		if err != nil {
			return nil, err
		}
		res.Diff = redact.Text(res.Diff)
		report.Results = append(report.Results, *res)
		report.Summary[res.Action]++
	}
	return report, nil
}

func configureOne(
	id, home, shell string,
	port int,
	maxSess, maxDay string,
	dryRun, uninstall bool,
	baseSetup setup.Options,
) (*setup.Result, error) {
	switch id {
	case "claude-code":
		return setup.SetupClaudeCode(baseSetup)
	case "codex":
		return setup.SetupCodex(baseSetup)
	case "cursor":
		return configureProxyEnv(id, home, port, dryRun, uninstall,
			[]string{
				"Bundled Cursor Pro credits bypass *_BASE_URL overrides; use `aguard audit --input billing.csv` for receipt reconciliation.",
				"In Cursor Settings -> Models -> Override OpenAI/Anthropic Base URL with the loopback URLs above.",
			})
	case "opencode":
		return configureShellWrapper(id, "opencode", "opencode-safe", home, shell, port, maxSess, maxDay, dryRun, uninstall)
	case "kimi-code":
		return configureShellWrapper(id, "kimi", "kimi-safe", home, shell, port, maxSess, maxDay, dryRun, uninstall)
	case "gemini-cli":
		return configureShellWrapper(id, "gemini", "gemini-safe", home, shell, port, maxSess, maxDay, dryRun, uninstall)
	case "antigravity-cli":
		return configureShellWrapper(id, "agy", "agy-safe", home, shell, port, maxSess, maxDay, dryRun, uninstall)
	case "aider":
		return configureShellWrapper(id, "aider", "aider-safe", home, shell, port, maxSess, maxDay, dryRun, uninstall)
	case "goose":
		return configureShellWrapper(id, "goose", "goose-safe", home, shell, port, maxSess, maxDay, dryRun, uninstall)
	case "windsurf":
		return configureProxyEnv(id, home, port, dryRun, uninstall,
			[]string{
				"Source ~/.aguard/windsurf-proxy.env or configure Windsurf custom provider base URLs to 127.0.0.1.",
			})
	case "cline":
		return configureProxyEnv(id, home, port, dryRun, uninstall,
			[]string{
				"Set Cline / Continue API Base URL to http://127.0.0.1:<port>/openai/v1 or /anthropic.",
			})
	default:
		return nil, fmt.Errorf("unknown harness %q", id)
	}
}

func configureShellWrapper(
	id, binName, fnName, home, shell string,
	port int,
	maxSess, maxDay string,
	dryRun, uninstall bool,
) (*setup.Result, error) {
	rcPath := shellRCPath(home, shell)
	start := fenceStart(id)
	end := fenceEnd(id)

	var block string
	if shell == "powershell" {
		block = fmt.Sprintf("%s\nfunction %s {\n  %s\n  if ($LASTEXITCODE -eq 0) {\n    $env:NO_PROXY = \"127.0.0.1,localhost,::1\"\n    aguard run --port %d --max-session-usd %s --max-day-usd %s -- %s @args\n  }\n}\n%s\n",
			start, fnName, setup.PreTurnCommand, port, maxSess, maxDay, binName, end)
	} else {
		block = fmt.Sprintf("%s\n%s() {\n  %s && \\\n  NO_PROXY=\"127.0.0.1,localhost,::1\" aguard run --port %d --max-session-usd %s --max-day-usd %s -- %s \"$@\"\n}\n%s\n",
			start, fnName, setup.PreTurnCommand, port, maxSess, maxDay, binName, end)
	}

	res := &setup.Result{
		Tool:   id,
		Files:  []string{rcPath},
		DryRun: dryRun,
	}

	raw, err := os.ReadFile(rcPath)
	fileExists := err == nil
	if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("read %s: %w", rcPath, err)
	}
	orig := string(raw)

	startIdx := strings.Index(orig, start)
	endIdx := -1
	if startIdx >= 0 {
		if relEnd := strings.Index(orig[startIdx:], end); relEnd >= 0 {
			endIdx = startIdx + relEnd + len(end)
			if endIdx < len(orig) && orig[endIdx] == '\n' {
				endIdx++
			}
		} else {
			return nil, fmt.Errorf("found %q without matching %q in %s; refusing to edit", start, end, rcPath)
		}
	}

	if uninstall {
		if !fileExists || startIdx < 0 {
			res.Action = "not_found"
			return res, nil
		}
		prefix := orig[:startIdx]
		suffix := orig[endIdx:]
		if strings.HasSuffix(prefix, "\n\n") && (suffix == "" || strings.HasPrefix(suffix, "\n")) {
			prefix = prefix[:len(prefix)-1]
		} else if prefix == "\n" {
			prefix = ""
		}
		updated := prefix + suffix
		res.Action = "uninstalled"
		res.Diff = unifiedPreview(rcPath, orig, updated)
		if dryRun {
			return res, nil
		}
		bak, err := backupOnce(rcPath)
		if err != nil {
			return nil, err
		}
		res.Backup = bak
		if err := config.WriteAtomic(rcPath, []byte(updated), targetPerm(rcPath)); err != nil {
			return nil, fmt.Errorf("write %s: %w", rcPath, err)
		}
		return res, nil
	}

	var updated string
	if startIdx >= 0 {
		if orig[startIdx:endIdx] == block {
			res.Action = "already_installed"
			res.Notes = append(res.Notes, fmt.Sprintf("fenced %s() block already present in %s", fnName, rcPath))
			return res, nil
		}
		updated = orig[:startIdx] + block + orig[endIdx:]
		res.Action = "updated"
	} else {
		switch {
		case orig == "":
			updated = block
		case strings.HasSuffix(orig, "\n\n"):
			updated = orig + block
		case strings.HasSuffix(orig, "\n"):
			updated = orig + "\n" + block
		default:
			updated = orig + "\n\n" + block
		}
		res.Action = "installed"
	}

	res.Diff = unifiedPreview(rcPath, orig, updated)
	res.Notes = append(res.Notes,
		fmt.Sprintf("reload shell: source %s", rcPath),
		fmt.Sprintf("run `%s` instead of `%s` for pre-turn snapshots + spend caps", fnName, binName),
	)
	if dryRun {
		return res, nil
	}
	if fileExists {
		bak, err := backupOnce(rcPath)
		if err != nil {
			return nil, err
		}
		res.Backup = bak
	}
	perm := targetPerm(rcPath)
	if !fileExists {
		perm = 0o600
	}
	if err := config.WriteAtomic(rcPath, []byte(updated), perm); err != nil {
		return nil, fmt.Errorf("write %s: %w", rcPath, err)
	}
	return res, nil
}

func configureProxyEnv(
	id, home string,
	port int,
	dryRun, uninstall bool,
	extraNotes []string,
) (*setup.Result, error) {
	path := envFilePath(home, id)
	res := &setup.Result{
		Tool:   id,
		Files:  []string{path},
		DryRun: dryRun,
	}

	raw, err := os.ReadFile(path)
	fileExists := err == nil
	if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	orig := string(raw)

	if uninstall {
		if !fileExists {
			res.Action = "not_found"
			return res, nil
		}
		res.Action = "uninstalled"
		res.Diff = unifiedPreview(path, orig, "")
		if dryRun {
			return res, nil
		}
		if _, err := backupOnce(path); err != nil {
			return nil, err
		}
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		return res, nil
	}

	content := fmt.Sprintf("# AGUARD_MANAGED=%s\n# Generated by aguard harness configure (loopback-only spend proxy)\nexport OPENAI_BASE_URL=\"http://127.0.0.1:%d/openai/v1\"\nexport ANTHROPIC_BASE_URL=\"http://127.0.0.1:%d/anthropic\"\nexport NO_PROXY=\"127.0.0.1,localhost,::1\"\nexport no_proxy=\"127.0.0.1,localhost,::1\"\n", id, port, port)
	if orig == content {
		res.Action = "already_installed"
		res.Notes = append(res.Notes, fmt.Sprintf("proxy env already up to date in %s", path))
		return res, nil
	}
	if fileExists {
		res.Action = "updated"
	} else {
		res.Action = "installed"
	}
	res.Diff = unifiedPreview(path, orig, content)
	res.Notes = append(res.Notes, fmt.Sprintf("source %s", path))
	res.Notes = append(res.Notes, extraNotes...)
	if dryRun {
		return res, nil
	}
	if fileExists {
		bak, err := backupOnce(path)
		if err != nil {
			return nil, err
		}
		res.Backup = bak
	}
	if err := config.WriteAtomic(path, []byte(content), 0o600); err != nil {
		return nil, fmt.Errorf("write %s: %w", path, err)
	}
	return res, nil
}

// unifiedPreview builds a compact human-readable diff snippet guaranteed not to expose raw secrets.
func unifiedPreview(path, before, after string) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("--- %s\n+++ %s\n", path, path))
	beforeLines := splitLinesNonEmpty(before)
	afterLines := splitLinesNonEmpty(after)
	beforeSet := make(map[string]int, len(beforeLines))
	for _, l := range beforeLines {
		beforeSet[l]++
	}
	afterSet := make(map[string]int, len(afterLines))
	for _, l := range afterLines {
		afterSet[l]++
	}
	for _, l := range beforeLines {
		if afterSet[l] > 0 {
			afterSet[l]--
		} else {
			b.WriteString("- " + l + "\n")
		}
	}
	for _, l := range afterLines {
		if beforeSet[l] > 0 {
			beforeSet[l]--
		} else {
			b.WriteString("+ " + l + "\n")
		}
	}
	return redact.Text(b.String())
}

func splitLinesNonEmpty(s string) []string {
	if s == "" {
		return nil
	}
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	return lines
}
