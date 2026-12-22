package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/agent-guardrails/aguard/internal/audit"
	"github.com/agent-guardrails/aguard/internal/config"
	"github.com/agent-guardrails/aguard/internal/diagnostics"
	"github.com/agent-guardrails/aguard/internal/pricing"
	"github.com/agent-guardrails/aguard/internal/snapshot"
	"github.com/agent-guardrails/aguard/internal/store"
)

func cmdSpend(args []string) int {
	fs := flag.NewFlagSet("spend", flag.ContinueOnError)
	today := fs.Bool("today", false, "show spend for today's UTC/configured day bucket")
	session := fs.String("session", "", "filter by session ID")
	since := fs.String("since", "", "filter by relative duration (e.g. 24h, 7d)")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	env, code := openRuntime("")
	if code != 0 {
		return code
	}
	defer env.store.Close()

	filter := store.SpendFilter{SessionID: *session}
	if *today {
		loc := time.UTC
		if env.cfg.DayResetTZ != "" && !strings.EqualFold(env.cfg.DayResetTZ, "UTC") {
			if l, err := time.LoadLocation(env.cfg.DayResetTZ); err == nil {
				loc = l
			}
		}
		filter.DayBucket = time.Now().In(loc).Format("2006-01-02")
	}
	if *since != "" {
		sinceTS, err := parseSinceDuration(*since)
		if err != nil {
			fmt.Fprintf(os.Stderr, "aguard spend: %v\n", err)
			return 2
		}
		filter.SinceTS = sinceTS
	}

	rep, err := env.store.SpendSummary(filter)
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard spend: %v\n", err)
		return 1
	}
	if *asJSON {
		b, _ := json.MarshalIndent(rep, "", "  ")
		fmt.Println(string(b))
		return 0
	}

	fmt.Printf("Spend Summary (calls=%d, blocked=%d, estimated=%d, fallback_rate=%d)\n",
		rep.TotalCalls, rep.BlockedCalls, rep.EstimatedCalls, rep.FallbackCalls)
	fmt.Printf("  total_usd         : %s\n", pricing.FormatNano(rep.TotalCostND))
	fmt.Printf("  input_tokens      : %d\n", rep.InputTokens)
	fmt.Printf("  output_tokens     : %d\n", rep.OutputTokens)
	fmt.Printf("  cache_read_tokens : %d\n", rep.CacheReadTokens)
	fmt.Printf("  cache_write_tokens: %d\n", rep.CacheWriteTokens)
	fmt.Printf("  reasoning_tokens  : %d\n", rep.ReasoningTokens)
	if len(rep.Breakdown) > 0 {
		fmt.Printf("\nBy Provider / Model:\n")
		fmt.Printf("  %-11s %-24s %6s %10s %10s %12s\n", "PROVIDER", "MODEL", "CALLS", "IN_TOK", "OUT_TOK", "COST_USD")
		for _, b := range rep.Breakdown {
			fmt.Printf("  %-11s %-24s %6d %10d %10d %12s\n",
				b.Provider, b.Model, b.Calls, b.InputTokens, b.OutputTokens, pricing.FormatNano(b.CostND))
		}
	}
	if len(rep.BreakerEvents) > 0 {
		fmt.Printf("\nCircuit-Breaker Events (%d):\n", len(rep.BreakerEvents))
		for _, ev := range rep.BreakerEvents {
			ts := ev.TS
			if len(ts) > 19 {
				ts = ts[:19]
			}
			fmt.Printf("  %s  session=%s  reason=%s  model=%s\n", ts, ev.SessionID, ev.BlockedReason.String, ev.Model)
		}
	}
	return 0
}

func cmdAudit(args []string) int {
	fs := flag.NewFlagSet("audit", flag.ContinueOnError)
	input := fs.String("input", "", "CSV/JSON file path, session:<id>, or ledger")
	provider := fs.String("provider", "", "default provider (openai|anthropic|gemini)")
	format := fs.String("format", "table", "output format: table|json|markdown")
	since := fs.String("since", "", "filter native ledger by duration (e.g. 30d)")
	pricingVersion := fs.String("pricing-version", "", "pricing YAML file path override")
	subUSD := fs.String("subscription-usd", "", "compare direct API equivalent against flat subscription USD")
	colModel := fs.String("col-model", "", "CSV/JSON model column name")
	colInput := fs.String("col-input", "", "CSV/JSON input tokens column name")
	colOutput := fs.String("col-output", "", "CSV/JSON output tokens column name")
	colCacheRead := fs.String("col-cache-read", "", "CSV/JSON cache read tokens column name")
	colCacheWrite := fs.String("col-cache-write", "", "CSV/JSON cache write tokens column name")
	colReasoning := fs.String("col-reasoning", "", "CSV/JSON reasoning tokens column name")
	colBilled := fs.String("col-billed-usd", "", "CSV/JSON billed USD column name")
	colTS := fs.String("col-timestamp", "", "CSV/JSON timestamp column name")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	env, code := openRuntime("")
	if code != 0 {
		return code
	}
	defer env.store.Close()

	tbl := env.pricing
	if *pricingVersion != "" {
		if _, err := os.Stat(*pricingVersion); err == nil {
			custom, err := pricing.LoadFile(*pricingVersion)
			if err != nil {
				fmt.Fprintf(os.Stderr, "aguard audit: %v\n", err)
				return 2
			}
			tbl = custom
		} else if *pricingVersion != tbl.Version {
			fmt.Fprintf(os.Stderr, "aguard audit: pricing version %q not found locally (loaded: %s)\n", *pricingVersion, tbl.Version)
			return 2
		}
	}

	sinceTS := ""
	if *since != "" {
		var err error
		sinceTS, err = parseSinceDuration(*since)
		if err != nil {
			fmt.Fprintf(os.Stderr, "aguard audit: %v\n", err)
			return 2
		}
	}

	in := *input
	if in == "" && *since != "" {
		in = "ledger"
	}
	rep, err := audit.Run(audit.Options{
		Input:           in,
		Provider:        *provider,
		Pricing:         tbl,
		ColModel:        *colModel,
		ColInput:        *colInput,
		ColOutput:       *colOutput,
		ColCacheRead:    *colCacheRead,
		ColCacheWrite:   *colCacheWrite,
		ColReasoning:    *colReasoning,
		ColBilledUSD:    *colBilled,
		ColTimestamp:    *colTS,
		SubscriptionUSD: *subUSD,
		Store:           env.store,
		SinceTS:         sinceTS,
	})
	if err != nil {
		var ie *audit.InputError
		if errors.As(err, &ie) {
			fmt.Fprintf(os.Stderr, "aguard audit: %v\n", ie.Msg)
			return 2
		}
		fmt.Fprintf(os.Stderr, "aguard audit: %v\n", err)
		return 1
	}

	out, err := audit.Render(rep, *format)
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard audit: %v\n", err)
		return 1
	}
	fmt.Print(out)
	return 0
}

func cmdLogs(args []string) int {
	fs := flag.NewFlagSet("logs", flag.ContinueOnError)
	session := fs.String("session", "", "filter to session ID")
	errorsOnly := fs.Bool("errors-only", false, "show only error/warn events")
	component := fs.String("component", "", "filter by component (wrapper|proxy|snapshot|breaker|child|mcp)")
	tail := fs.Int("tail", 0, "show only last N matching events")
	asJSON := fs.Bool("json", false, "output raw JSONL")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	home, err := config.Home()
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard logs: %v\n", err)
		return 1
	}
	logsDir := config.Defaults(home).LogsDir()

	var files []string
	if *session != "" {
		files = []string{filepath.Join(logsDir, *session+".jsonl")}
	} else {
		entries, err := os.ReadDir(logsDir)
		if err != nil {
			if os.IsNotExist(err) {
				fmt.Println("No session logs found.")
				return 0
			}
			fmt.Fprintf(os.Stderr, "aguard logs: %v\n", err)
			return 1
		}
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".jsonl") {
				files = append(files, filepath.Join(logsDir, e.Name()))
			}
		}
		sort.Strings(files)
	}

	type matchedLine struct {
		raw string
		ev  diagnostics.Event
	}
	var matched []matchedLine
	for _, fp := range files {
		f, err := os.Open(fp)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for sc.Scan() {
			line := sc.Text()
			var ev diagnostics.Event
			if err := json.Unmarshal([]byte(line), &ev); err != nil {
				continue
			}
			if *errorsOnly && ev.Severity != "error" && ev.Severity != "warn" {
				continue
			}
			if *component != "" && !strings.EqualFold(ev.Component, *component) {
				continue
			}
			matched = append(matched, matchedLine{raw: line, ev: ev})
		}
		_ = f.Close()
	}

	if *tail > 0 && len(matched) > *tail {
		matched = matched[len(matched)-*tail:]
	}
	for _, m := range matched {
		if *asJSON {
			fmt.Println(m.raw)
			continue
		}
		ts := m.ev.TS
		if len(ts) > 19 {
			ts = ts[:19]
		}
		fmt.Printf("%s [%-5s] %-8s %-16s %s\n", ts, strings.ToUpper(m.ev.Severity), m.ev.Component, m.ev.EventType, m.ev.Message)
	}
	return 0
}

func cmdDoctor(args []string) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "output JSON")
	checkMCP := fs.Bool("check-mcp", false, "opt-in: probe mcp_servers listed in config.yaml / .aguard.yaml")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	healthy, checks := collectDoctor(*checkMCP)
	if *asJSON {
		b, _ := json.MarshalIndent(map[string]any{"healthy": healthy, "checks": checks}, "", "  ")
		fmt.Println(string(b))
		if !healthy {
			return 1
		}
		return 0
	}
	printDoctorSummary(healthy, checks)
	if !healthy {
		return 1
	}
	return 0
}

func collectDoctor(checkMCP bool) (bool, map[string]any) {
	cwd, _ := os.Getwd()
	repoRoot, _ := snapshot.DetectRepoRoot(cwd)
	home, err := config.Home()
	if err != nil {
		return false, map[string]any{"home": map[string]any{"ok": false, "error": err.Error()}}
	}
	cfg, warnings, cfgErr := config.Load(repoRoot)
	if cfg == nil {
		cfg = config.Defaults(home)
	}

	checks := make(map[string]any)
	healthy := true

	// 1. Loopback config check.
	if cfgErr != nil {
		checks["config"] = map[string]any{"ok": false, "error": cfgErr.Error()}
		healthy = false
	} else {
		checks["config"] = map[string]any{"ok": true, "host": cfg.Host, "warnings": warnings}
	}

	// 2. Permissions check.
	homePerm := ""
	homeOK := false
	if info, err := os.Stat(home); err == nil {
		homePerm = fmt.Sprintf("%04o", info.Mode().Perm())
		homeOK = info.Mode().Perm()&0o077 == 0
	} else {
		homePerm = "not_initialized"
		homeOK = true // OK before init
	}
	checks["permissions"] = map[string]any{"home": home, "mode": homePerm, "ok": homeOK}

	// 3. CoW backend check.
	cowBackend, sameVol, fsType, cowErr := snapshot.DetectNativeCoW(repoRoot, home)
	checks["cow"] = map[string]any{
		"backend":     cowBackend,
		"same_volume": sameVol,
		"fs_type":     fsType,
		"repo_root":   repoRoot,
		"ok":          cowErr == nil,
	}

	// 4. Loopback bind probe.
	loopOK := false
	if ln, err := net.Listen("tcp", "127.0.0.1:0"); err == nil {
		loopOK = true
		_ = ln.Close()
	} else {
		healthy = false
	}
	checks["loopback_bind"] = map[string]any{"ok": loopOK}

	// 5. SQLite WAL health check (also read pricing provenance metadata if initialized).
	var activePV *store.PricingVersion
	if _, err := os.Stat(cfg.DBPath()); err == nil {
		st, err := store.Open(cfg.DBPath())
		if err != nil {
			checks["sqlite"] = map[string]any{"ok": false, "error": err.Error()}
			healthy = false
		} else {
			jm, _ := st.JournalMode()
			sv, _ := st.SchemaVersion()
			if pvs, perr := st.ListPricingVersions(); perr == nil && len(pvs) > 0 {
				pv := pvs[0]
				activePV = &pv
			}
			_ = st.Close()
			checks["sqlite"] = map[string]any{"ok": true, "path": cfg.DBPath(), "journal_mode": jm, "schema_version": sv}
		}
	} else {
		checks["sqlite"] = map[string]any{"ok": true, "path": cfg.DBPath(), "status": "not_initialized"}
	}

	// 6. Pricing table age & signature metadata.
	tbl, pErr := pricing.LoadFile(cfg.PricingPath())
	if pErr != nil {
		checks["pricing"] = map[string]any{"ok": false, "error": pErr.Error()}
		healthy = false
	} else {
		ageDays, _ := tbl.AgeDays(time.Now().UTC())
		pm := map[string]any{
			"ok":             true,
			"version":        tbl.Version,
			"effective_date": tbl.EffectiveDate,
			"source":         tbl.SourcePath,
			"age_days":       ageDays,
			"stale_warning":  ageDays > 45,
			"models":         len(tbl.Models),
			"sig_verified":   false,
			"key_id":         "",
			"sha256":         "",
		}
		if activePV != nil && activePV.Version == tbl.Version {
			pm["sig_verified"] = activePV.SigVerified
			pm["key_id"] = activePV.KeyID
			pm["sha256"] = activePV.SHA256
		}
		checks["pricing"] = pm
	}

	// 7. Known coding-agent binary detection & base URL env note.
	detected := map[string]string{}
	for _, bin := range []string{"claude", "codex", "cursor"} {
		if p, err := exec.LookPath(bin); err == nil {
			detected[bin] = p
		}
	}
	checks["agents"] = map[string]any{
		"detected":          detected,
		"env_override_note": "aguard meters API-key traffic via OPENAI_BASE_URL, ANTHROPIC_BASE_URL, GEMINI_API_BASE / GOOGLE_GEMINI_BASE_URL; closed bundled-subscription apps may bypass *_BASE_URL",
	}

	// 8. Opt-in MCP probes (never runs unless --check-mcp explicitly passed).
	if checkMCP {
		results := make([]*diagnostics.MCPProbeResult, 0, len(cfg.MCPServers))
		for _, srv := range cfg.MCPServers {
			var headers []string
			for k, v := range srv.Headers {
				headers = append(headers, k+": "+v)
			}
			var to time.Duration
			if srv.Timeout != "" {
				to, _ = time.ParseDuration(srv.Timeout)
			}
			pr := diagnostics.ProbeMCP(context.Background(), diagnostics.MCPProbeOptions{
				Name:    srv.Name,
				Stdio:   srv.Stdio,
				URL:     srv.URL,
				Headers: headers,
				Timeout: to,
			})
			if !pr.OK {
				healthy = false
			}
			results = append(results, pr)
		}
		checks["mcp"] = map[string]any{"checked": true, "servers": results}
	}

	return healthy, checks
}

func printDoctorSummary(healthy bool, checks map[string]any) {
	home, _ := config.Home()
	homePerm := ""
	homeOK := false
	if pm, ok := checks["permissions"].(map[string]any); ok {
		home, _ = pm["home"].(string)
		homePerm, _ = pm["mode"].(string)
		homeOK, _ = pm["ok"].(bool)
	}
	var cowBackend, fsType any
	var sameVol any
	if cm, ok := checks["cow"].(map[string]any); ok {
		cowBackend, fsType, sameVol = cm["backend"], cm["fs_type"], cm["same_volume"]
	}
	var loopOK, cfgHost any
	if lm, ok := checks["loopback_bind"].(map[string]any); ok {
		loopOK = lm["ok"]
	}
	if cfgm, ok := checks["config"].(map[string]any); ok {
		cfgHost = cfgm["host"]
	}

	fmt.Printf("aguard doctor (healthy=%v)\n", healthy)
	fmt.Printf("  home         : %s (mode=%s, ok=%v)\n", home, homePerm, homeOK)
	fmt.Printf("  cow_backend  : %s (fs=%s, same_volume=%v)\n", cowBackend, fsType, sameVol)
	fmt.Printf("  loopback     : ok=%v (host=%v)\n", loopOK, cfgHost)
	if pm, ok := checks["pricing"].(map[string]any); ok && pm["ok"] == true {
		fmt.Printf("  pricing      : v=%s effective=%s age=%dd models=%d stale=%v sig_verified=%v key_id=%s\n",
			pm["version"], pm["effective_date"], pm["age_days"], pm["models"], pm["stale_warning"],
			pm["sig_verified"], pm["key_id"])
	}
	if sm, ok := checks["sqlite"].(map[string]any); ok {
		fmt.Printf("  sqlite       : ok=%v journal=%v schema=v%v\n", sm["ok"], sm["journal_mode"], sm["schema_version"])
	}
	if am, ok := checks["agents"].(map[string]any); ok {
		fmt.Printf("  agents_found : %v\n", am["detected"])
	}
	if mm, ok := checks["mcp"].(map[string]any); ok {
		if srvs, ok := mm["servers"].([]*diagnostics.MCPProbeResult); ok {
			fmt.Printf("  mcp_probes   : %d checked\n", len(srvs))
			for _, pr := range srvs {
				fmt.Printf("    - %s (%s): ok=%v target=%s pattern=%s\n", pr.Name, pr.Mode, pr.OK, pr.Target, pr.MatchedPattern)
			}
		}
	}
	fmt.Printf("  note         : closed subscription apps may bypass *_BASE_URL (use `aguard audit` for CSV exports)\n")
}
