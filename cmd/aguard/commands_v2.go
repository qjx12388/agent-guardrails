package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/agent-guardrails/aguard/internal/canary"
	"github.com/agent-guardrails/aguard/internal/config"
	"github.com/agent-guardrails/aguard/internal/pricing"
	"github.com/agent-guardrails/aguard/internal/snapshot"
	"github.com/agent-guardrails/aguard/internal/store"
)

func cmdCanary(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: aguard canary <run|diff|list> [flags]")
		return 2
	}
	switch args[0] {
	case "run":
		return cmdCanaryRun(args[1:])
	case "diff":
		return cmdCanaryDiff(args[1:])
	case "list":
		return cmdCanaryList(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "aguard canary: unknown subcommand %q (expected run|diff|list)\n", args[0])
		return 2
	}
}

func cmdCanaryRun(args []string) int {
	fs := flag.NewFlagSet("canary run", flag.ContinueOnError)
	suitePath := fs.String("f", "aguard-canary.yaml", "path to canary YAML suite")
	format := fs.String("format", "table", "output format: table|json|junit|md")
	budgetOverride := fs.String("budget-max-usd", "", "override suite budget_max_usd")
	quiet := fs.Bool("quiet", false, "suppress stderr warnings")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	suite, err := canary.LoadSuite(*suitePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard canary run: %v\n", err)
		return 2
	}
	if *budgetOverride != "" {
		nd, err := pricing.ParseUSDToNano(*budgetOverride)
		if err != nil || nd <= 0 {
			fmt.Fprintf(os.Stderr, "aguard canary run: invalid --budget-max-usd %q\n", *budgetOverride)
			return 2
		}
		suite.BudgetMaxUSD = *budgetOverride
		suite.BudgetMaxND = nd
	}

	cwd, _ := os.Getwd()
	repoRoot, _ := snapshot.DetectRepoRoot(cwd)
	env, code := openRuntime(repoRoot)
	if code != 0 {
		return code
	}
	defer env.store.Close()

	rep, err := canary.Run(canary.RunOptions{
		Suite:    suite,
		Config:   env.cfg,
		Store:    env.store,
		Pricing:  env.pricing,
		RepoRoot: repoRoot,
		Quiet:    *quiet,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard canary run: %v\n", err)
		return 1
	}

	out, err := canary.RenderRun(rep, *format)
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard canary run: %v\n", err)
		return 2
	}
	fmt.Print(out)
	return rep.ExitCode()
}

func cmdCanaryDiff(args []string) int {
	// Parse flags before or after positional <run1> <run2> cleanly.
	fs := flag.NewFlagSet("canary diff", flag.ContinueOnError)
	format := fs.String("format", "table", "output format: table|json|md")
	var posArgs []string
	var flagArgs []string
	for i := 0; i < len(args); i++ {
		if strings.HasPrefix(args[i], "-") {
			flagArgs = append(flagArgs, args[i])
			if !strings.Contains(args[i], "=") && (args[i] == "-format" || args[i] == "--format") && i+1 < len(args) {
				i++
				flagArgs = append(flagArgs, args[i])
			}
		} else {
			posArgs = append(posArgs, args[i])
		}
	}
	if err := fs.Parse(flagArgs); err != nil {
		return 2
	}
	if len(posArgs) != 2 {
		fmt.Fprintln(os.Stderr, "usage: aguard canary diff <run1> <run2> [--format table|json|md]")
		return 2
	}

	env, code := openRuntime("")
	if code != 0 {
		return code
	}
	defer env.store.Close()

	r1, err := env.store.GetCanaryRun(posArgs[0])
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard canary diff: run1 %q: %v\n", posArgs[0], err)
		return 1
	}
	r2, err := env.store.GetCanaryRun(posArgs[1])
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard canary diff: run2 %q: %v\n", posArgs[1], err)
		return 1
	}
	c1, err := env.store.GetCanaryCaseResults(r1.ID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard canary diff: %v\n", err)
		return 1
	}
	c2, err := env.store.GetCanaryCaseResults(r2.ID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard canary diff: %v\n", err)
		return 1
	}

	diff := canary.DiffRuns(r1, c1, r2, c2)
	out, err := canary.RenderDiff(diff, *format)
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard canary diff: %v\n", err)
		return 2
	}
	fmt.Print(out)
	if diff.Regressions > 0 {
		return 1
	}
	return 0
}

func cmdCanaryList(args []string) int {
	fs := flag.NewFlagSet("canary list", flag.ContinueOnError)
	limit := fs.Int("limit", 20, "max runs to display")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	env, code := openRuntime("")
	if code != 0 {
		return code
	}
	defer env.store.Close()

	runs, err := env.store.ListCanaryRuns(*limit)
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard canary list: %v\n", err)
		return 1
	}
	if *asJSON {
		if runs == nil {
			runs = []store.CanaryRun{}
		}
		b, _ := json.MarshalIndent(map[string]any{
			"schema_version": "1",
			"runs":           runs,
		}, "", "  ")
		fmt.Println(string(b))
		return 0
	}
	if len(runs) == 0 {
		fmt.Println("No canary runs recorded.")
		return 0
	}
	fmt.Printf("%-31s %-20s %-22s %-15s %5s %5s %10s\n", "RUN_ID", "CREATED_AT", "MODEL", "STATUS", "PASS", "FAIL", "COST_USD")
	for _, r := range runs {
		ts := r.CreatedAt
		if len(ts) > 19 {
			ts = ts[:19]
		}
		fmt.Printf("%-31s %-20s %-22s %-15s %5d %5d %10s\n",
			r.ID, ts, r.Model, r.Status, r.PassCount, r.FailCount, pricing.FormatNano(r.CostND))
	}
	return 0
}

func cmdPricing(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: aguard pricing <show|update> [flags]")
		return 2
	}
	switch args[0] {
	case "show":
		return cmdPricingShow(args[1:])
	case "update":
		return cmdPricingUpdate(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "aguard pricing: unknown subcommand %q (expected show|update)\n", args[0])
		return 2
	}
}

func cmdPricingShow(args []string) int {
	fs := flag.NewFlagSet("pricing show", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	home, err := config.Home()
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard pricing show: %v\n", err)
		return 1
	}
	cfg := config.Defaults(home)
	tbl, err := pricing.LoadFile(cfg.PricingPath())
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard pricing show: %v\n", err)
		return 1
	}
	ageDays, _ := tbl.AgeDays(time.Now().UTC())
	names := tbl.ListModels()

	type modelOut struct {
		Model                string `json:"model"`
		Provider             string `json:"provider"`
		InputPer1MND         int64  `json:"input_per_1m_nd"`
		OutputPer1MND        int64  `json:"output_per_1m_nd"`
		CacheReadPer1MND     int64  `json:"cache_read_per_1m_nd"`
		CacheWritePer1MND    int64  `json:"cache_write_per_1m_nd"`
		ReasoningPer1MND     int64  `json:"reasoning_per_1m_nd"`
		InputPer1M           string `json:"input_per_1m"`
		OutputPer1M          string `json:"output_per_1m"`
		CacheReadPer1M       string `json:"cache_read_per_1m"`
		CacheWritePer1M      string `json:"cache_write_per_1m"`
		ReasoningPer1M       string `json:"reasoning_per_1m"`
		LongContextThreshold int64  `json:"long_context_threshold,omitempty"`
	}

	models := make([]modelOut, 0, len(names))
	for _, name := range names {
		r, _ := tbl.Lookup("", name)
		models = append(models, modelOut{
			Model:                r.Model,
			Provider:             r.Provider,
			InputPer1MND:         r.InputPer1MND,
			OutputPer1MND:        r.OutputPer1MND,
			CacheReadPer1MND:     r.CacheReadPer1MND,
			CacheWritePer1MND:    r.CacheWritePer1MND,
			ReasoningPer1MND:     r.ReasoningPer1MND,
			InputPer1M:           pricing.FormatNano(r.InputPer1MND),
			OutputPer1M:          pricing.FormatNano(r.OutputPer1MND),
			CacheReadPer1M:       pricing.FormatNano(r.CacheReadPer1MND),
			CacheWritePer1M:      pricing.FormatNano(r.CacheWritePer1MND),
			ReasoningPer1M:       pricing.FormatNano(r.ReasoningPer1MND),
			LongContextThreshold: r.LongContextThreshold,
		})
	}

	if *asJSON {
		b, _ := json.MarshalIndent(map[string]any{
			"schema_version": "1",
			"version":        tbl.Version,
			"effective_date": tbl.EffectiveDate,
			"source_path":    tbl.SourcePath,
			"age_days":       ageDays,
			"stale_warning":  ageDays > 45,
			"models":         models,
		}, "", "  ")
		fmt.Println(string(b))
		return 0
	}

	fmt.Printf("Pricing Table v=%s effective=%s age=%dd stale=%v\n",
		tbl.Version, tbl.EffectiveDate, ageDays, ageDays > 45)
	fmt.Printf("  source: %s\n\n", tbl.SourcePath)
	fmt.Printf("%-22s %-10s %10s %10s %11s %11s %10s\n",
		"MODEL", "PROVIDER", "IN/1M", "OUT/1M", "CACHE_R/1M", "CACHE_W/1M", "REASON/1M")
	for _, m := range models {
		fmt.Printf("%-22s %-10s %10s %10s %11s %11s %10s\n",
			m.Model, m.Provider, m.InputPer1M, m.OutputPer1M, m.CacheReadPer1M, m.CacheWritePer1M, m.ReasoningPer1M)
	}
	return 0
}

func cmdPricingUpdate(args []string) int {
	fs := flag.NewFlagSet("pricing update", flag.ContinueOnError)
	filePath := fs.String("file", "", "local pricing YAML file path")
	urlStr := fs.String("url", "", "opt-in HTTPS URL to fetch pricing YAML")
	verifySig := fs.Bool("verify-sig", false, "verify detached Ed25519 signature (<file|url>.sig)")
	sigFile := fs.String("sig-file", "", "detached signature file override")
	sigURL := fs.String("sig-url", "", "detached signature HTTPS URL override")
	pubKey := fs.String("pubkey", "", "public key override (<key_id>:<base64>)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if (*filePath == "" && *urlStr == "") || (*filePath != "" && *urlStr != "") {
		fmt.Fprintln(os.Stderr, "usage: aguard pricing update (--file <path> | --url <https-url>) [--verify-sig] [--sig-file <path>] [--sig-url <https-url>] [--pubkey <key_id:base64>]")
		return 2
	}
	if *sigURL != "" {
		if _, vErr := pricing.ValidateHTTPSURL(*sigURL); vErr != nil {
			fmt.Fprintf(os.Stderr, "aguard pricing update: %v\n", vErr)
			return 2
		}
	}

	env, code := openRuntime("")
	if code != 0 {
		return code
	}
	defer env.store.Close()

	opts := pricing.UpdateOptions{
		VerifySig:      *verifySig,
		SigFile:        *sigFile,
		SigURL:         *sigURL,
		PubKeyOverride: *pubKey,
	}

	var (
		meta   *pricing.UpdateMeta
		source string
		err    error
	)
	if *filePath != "" {
		source = *filePath
		meta, err = pricing.UpdateFromFileVerified(*filePath, env.cfg.PricingPath(), opts)
	} else {
		source = *urlStr
		if _, vErr := pricing.ValidateHTTPSURL(*urlStr); vErr != nil {
			fmt.Fprintf(os.Stderr, "aguard pricing update: %v\n", vErr)
			return 2
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		meta, err = pricing.UpdateFromURLVerified(ctx, *urlStr, env.cfg.PricingPath(), opts)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard pricing update: %v\n", err)
		return 1
	}
	if err := env.store.RecordPricingVersionVerified(meta.Table.Version, meta.Table.EffectiveDate, source, meta.SigVerified, meta.KeyID, meta.SHA256); err != nil {
		fmt.Fprintf(os.Stderr, "aguard pricing update: record version: %v\n", err)
		return 1
	}
	fmt.Printf("Updated pricing table: version=%s effective=%s models=%d sig_verified=%v key_id=%s path=%s\n",
		meta.Table.Version, meta.Table.EffectiveDate, len(meta.Table.Models), meta.SigVerified, meta.KeyID, env.cfg.PricingPath())
	return 0
}

func cmdHooks(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: aguard hooks print [--tool claude-code|codex|cursor]")
		return 2
	}
	if args[0] != "print" {
		fmt.Fprintf(os.Stderr, "aguard hooks: unknown subcommand %q (expected print)\n", args[0])
		return 2
	}
	fs := flag.NewFlagSet("hooks print", flag.ContinueOnError)
	tool := fs.String("tool", "all", "target tool: claude-code|codex|cursor|all")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}

	switch strings.ToLower(strings.TrimSpace(*tool)) {
	case "claude-code":
		fmt.Print(claudeCodeHookSnippet)
	case "codex":
		fmt.Print(codexHookSnippet)
	case "cursor":
		fmt.Print(cursorHookSnippet)
	case "all", "":
		fmt.Print(claudeCodeHookSnippet + "\n" + codexHookSnippet + "\n" + cursorHookSnippet)
	default:
		fmt.Fprintf(os.Stderr, "aguard hooks print: unknown --tool %q (expected claude-code, codex, cursor, or all)\n", *tool)
		return 2
	}
	return 0
}

const claudeCodeHookSnippet = `# === Claude Code: pre-turn CoW snapshot hook ===
# Add to ~/.claude/settings.json (or project .claude/settings.json):
{
  "hooks": {
    "UserPromptSubmit": [
      {
        "matcher": "",
        "hooks": [
          {
            "type": "command",
            "command": "aguard snapshot --label pre-turn"
          }
        ]
      }
    ]
  }
}

# Launch Claude Code under spend firewall + pre-run snapshot:
aguard run --max-session-usd 10.00 --max-day-usd 25.00 -- claude
`

const codexHookSnippet = `# === Codex CLI: pre-turn CoW snapshot helper & wrapper ===
# Run a manual pre-turn snapshot before destructive edits:
aguard snapshot --label pre-turn

# Or add a shell wrapper to ~/.zshrc / ~/.bashrc:
codex-safe() {
  aguard snapshot --label pre-turn && \
  aguard run --max-session-usd 10.00 --max-day-usd 25.00 -- codex "$@"
}
`

const cursorHookSnippet = `# === Cursor (BYOK loopback proxy) + pre-turn snapshot setup ===
# 1. Start the standalone loopback metering proxy:
aguard proxy start --port 18080 --max-session-usd 10.00 --max-day-usd 25.00

# 2. In Cursor Settings -> Models -> API Keys (BYOK mode):
#    - Enable "Override OpenAI Base URL":    http://127.0.0.1:18080/openai/v1
#    - Enable "Override Anthropic Base URL": http://127.0.0.1:18080/anthropic
#    - Keep your own API key in Cursor (aguard never logs auth headers).
#    Note: Bundled Cursor Pro credits bypass custom Base URLs; use ` + "`aguard audit`" + ` for CSV exports.

# 3. Optional pre-turn snapshot task (.vscode/tasks.json):
{
  "version": "2.0.0",
  "tasks": [
    {
      "label": "aguard: pre-turn snapshot",
      "type": "shell",
      "command": "aguard snapshot --label pre-turn",
      "problemMatcher": []
    }
  ]
}
`
