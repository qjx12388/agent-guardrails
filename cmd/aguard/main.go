package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/agent-guardrails/aguard/internal/config"
	"github.com/agent-guardrails/aguard/internal/pricing"
	"github.com/agent-guardrails/aguard/internal/router"
	"github.com/agent-guardrails/aguard/internal/store"
)

var version = "1.1.1"

func main() {
	os.Exit(runCLI(os.Args[1:]))
}

func runCLI(args []string) int {
	if len(args) == 0 {
		printUsage()
		return 2
	}
	cmd := args[0]
	rest := args[1:]

	switch cmd {
	case "help", "-h", "--help":
		printUsage()
		return 0
	case "version", "--version":
		fmt.Printf("aguard %s\n", version)
		return 0
	case "init":
		return cmdInit(rest)
	case "proxy":
		return cmdProxy(rest)
	case "run":
		return cmdRun(rest)
	case "snapshot":
		return cmdSnapshot(rest)
	case "spend":
		return cmdSpend(rest)
	case "audit":
		return cmdAudit(rest)
	case "history":
		return cmdHistory(rest)
	case "diff":
		return cmdDiff(rest)
	case "undo":
		return cmdUndo(rest)
	case "gc":
		return cmdGC(rest)
	case "logs":
		return cmdLogs(rest)
	case "doctor":
		return cmdDoctor(rest)
	case "canary":
		return cmdCanary(rest)
	case "pricing":
		return cmdPricing(rest)
	case "hooks":
		return cmdHooks(rest)
	case "setup":
		return cmdSetup(rest)
	case "harness":
		return cmdHarness(rest)
	case "mcp":
		return cmdMCP(rest)
	case "policy":
		return cmdPolicy(rest)
	case "db":
		return cmdDB(rest)
	case "sync":
		return cmdSync(rest)
	default:
		fmt.Fprintf(os.Stderr, "aguard: unknown command %q\n\n", cmd)
		printUsage()
		return 2
	}
}

func printUsage() {
	fmt.Fprintf(os.Stderr, `aguard — local-first AI coding-agent spend firewall & CoW /undo wrapper (v%s)

Usage:
  aguard init [--with-ignore]
  aguard setup claude-code|codex|cursor [--scope user|project] [--shell zsh|bash|powershell] [--port N] [--with-task] [--dry-run] [--uninstall]
  aguard harness detect|status|configure [<id>... | --all-detected] [--dry-run] [--uninstall] [--port N] [--json]
  aguard proxy start|stop|status [flags]
  aguard run [flags] -- <cmd> [args...]
  aguard snapshot [--label <trigger>] [--repo <path>] [--cow-backend <auto|apfs_clonefile|reflink|refs_clone|cas>] [--workers N] [--no-stat-cache] [--keep]
  aguard policy export|verify|apply|show [flags]
  aguard db status|verify|backup [--out <path>] [--json]
  aguard sync [--dry-run] [--endpoint <url>] [--org <id>] [--member <id>] [--since <dur>] [--pull-bundle <url>] [--canary-webhook <url>] [--json]
  aguard spend [--today | --session <id> | --since <dur>] [--json]
  aguard audit --input <csv|json|session:id|ledger> [--provider <p>] [--format table|json|markdown] [flags]
  aguard history [--limit N] [--all] [--repo <path>] [--json]
  aguard diff [snapshot-id] [--path <glob>] [--stat] [--max-lines N] [--json]
  aguard undo [snapshot-id] [--dry-run] [--path <glob>] [--yes] [--repo <path>]
  aguard gc [--apply] [--json]
  aguard logs [--session <id>] [--errors-only] [--component <c>] [--tail] [--json]
  aguard doctor [--check-mcp] [--json]
  aguard mcp probe (--stdio <cmd> | --url <http(s)://...>) [--header 'Name: Value'] [--probe-oauth] [--timeout 10s] [--json]
  aguard canary run [-f aguard-canary.yaml] [--format table|json|junit|md] [--budget-max-usd <usd>]
  aguard canary diff <run1> <run2> [--format table|json|md]
  aguard canary list [--limit N] [--json]
  aguard pricing show [--json]
  aguard pricing update (--file <path> | --url <https-url>) [--verify-sig] [--sig-file <path>] [--sig-url <https-url>] [--pubkey <key_id:base64>]
  aguard hooks print [--tool claude-code|codex|cursor|all]
  aguard version

Exit codes:
  0   success
  1   runtime / I/O / canary assertion or regression failure
  2   invalid arguments or insecure configuration (e.g. non-loopback host)
  42  spend circuit breaker tripped
  43  runaway loop detector tripped
`, version)
}

type runtimeEnv struct {
	cfg      *config.Config
	warnings []string
	pricing  *pricing.Table
	store    *store.Store
}

func openRuntime(repoRoot string) (*runtimeEnv, int) {
	cfg, warnings, err := config.Load(repoRoot)
	if err != nil {
		code := 1
		msg := err.Error()
		if strings.Contains(msg, "non-loopback") || strings.Contains(msg, "insecure") || strings.Contains(msg, "invalid ") {
			code = 2
		}
		fmt.Fprintf(os.Stderr, "aguard: config error: %v\n", err)
		return nil, code
	}
	for _, w := range warnings {
		fmt.Fprintf(os.Stderr, "[aguard] %s\n", w)
	}
	if err := config.EnsureHome(cfg.HomeDir); err != nil {
		fmt.Fprintf(os.Stderr, "aguard: %v\n", err)
		return nil, 1
	}
	tbl, err := pricing.LoadFile(cfg.PricingPath())
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard: pricing error: %v\n", err)
		return nil, 1
	}
	if err := router.Validate(cfg.Routing, tbl); err != nil {
		fmt.Fprintf(os.Stderr, "aguard: routing config error: %v\n", err)
		return nil, 2
	}
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard: store error: %v\n", err)
		return nil, 1
	}
	_ = st.RecordPricingVersionIfAbsent(tbl.Version, tbl.EffectiveDate, tbl.SourcePath)
	return &runtimeEnv{cfg: cfg, warnings: warnings, pricing: tbl, store: st}, 0
}

func parseSinceDuration(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	// Support "30d", "7d", or Go durations like "24h", "30m".
	if strings.HasSuffix(s, "d") {
		var days int
		if _, err := fmt.Sscanf(s, "%dd", &days); err == nil && days >= 0 {
			return time.Now().UTC().Add(-time.Duration(days) * 24 * time.Hour).Format(time.RFC3339Nano), nil
		}
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return "", fmt.Errorf("invalid --since duration %q (use e.g. 24h, 30m, 7d)", s)
	}
	return time.Now().UTC().Add(-d).Format(time.RFC3339Nano), nil
}

func dirSizeBytes(path string) int64 {
	var total int64
	_ = filepath.WalkDir(path, func(_ string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

func formatBytes(n int64) string {
	switch {
	case n >= 1024*1024*1024:
		return fmt.Sprintf("%.2f GB", float64(n)/(1024*1024*1024))
	case n >= 1024*1024:
		return fmt.Sprintf("%.2f MB", float64(n)/(1024*1024))
	case n >= 1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%d B", n)
	}
}
