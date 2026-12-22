package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/agent-guardrails/aguard/internal/config"
	"github.com/agent-guardrails/aguard/internal/diagnostics"
	"github.com/agent-guardrails/aguard/internal/id"
	"github.com/agent-guardrails/aguard/internal/setup"
	"github.com/agent-guardrails/aguard/internal/snapshot"
)

func cmdSetup(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: aguard setup <claude-code|codex|cursor> [flags]")
		return 2
	}
	tool := strings.ToLower(strings.TrimSpace(args[0]))
	fs := flag.NewFlagSet("setup "+tool, flag.ContinueOnError)
	scope := fs.String("scope", "user", "claude-code scope: user|project")
	shell := fs.String("shell", "", "codex shell rc: zsh|bash|powershell (default from $SHELL)")
	port := fs.Int("port", config.DefaultProxyPort, "cursor loopback proxy port")
	withTask := fs.Bool("with-task", false, "cursor: write/remove .vscode/tasks.json pre-turn snapshot task")
	maxSession := fs.String("max-session-usd", config.DefaultMaxSessionUSD, "codex-safe() session USD cap")
	maxDay := fs.String("max-day-usd", config.DefaultMaxDayUSD, "codex-safe() day USD cap")
	dryRun := fs.Bool("dry-run", false, "preview changes without touching disk")
	uninstall := fs.Bool("uninstall", false, "remove only aguard-owned entries")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}

	cwd, _ := os.Getwd()
	repoRoot, _ := snapshot.DetectRepoRoot(cwd)
	opts := setup.Options{
		Scope:         *scope,
		Shell:         *shell,
		Port:          *port,
		WithTask:      *withTask,
		DryRun:        *dryRun,
		Uninstall:     *uninstall,
		RepoRoot:      repoRoot,
		MaxSessionUSD: *maxSession,
		MaxDayUSD:     *maxDay,
	}

	var (
		res *setup.Result
		err error
	)
	switch tool {
	case "claude-code":
		res, err = setup.SetupClaudeCode(opts)
	case "codex":
		res, err = setup.SetupCodex(opts)
	case "cursor":
		res, err = setup.SetupCursor(opts)
	default:
		fmt.Fprintf(os.Stderr, "aguard setup: unknown tool %q (expected claude-code, codex, or cursor)\n", tool)
		return 2
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard setup %s: %v\n", tool, err)
		return 1
	}

	shouldCheckDoctor := !*dryRun && !*uninstall && (res.Action == "installed" || res.Action == "updated" || res.Action == "already_installed")
	var doctorHealthy *bool
	var doctorChecks map[string]any
	if shouldCheckDoctor {
		h, checks := collectDoctor(false)
		doctorHealthy = &h
		doctorChecks = checks
	}

	if *asJSON {
		out := map[string]any{"schema_version": "1", "setup": res}
		if doctorHealthy != nil {
			out["doctor"] = map[string]any{"healthy": *doctorHealthy, "checks": doctorChecks}
		}
		b, _ := json.MarshalIndent(out, "", "  ")
		fmt.Println(string(b))
		return 0
	}

	mode := ""
	if res.DryRun {
		mode = " [dry-run]"
	}
	fmt.Printf("aguard setup %s%s: %s\n", res.Tool, mode, res.Action)
	for _, f := range res.Files {
		fmt.Printf("  file   : %s\n", f)
	}
	if res.Backup != "" {
		fmt.Printf("  backup : %s\n", res.Backup)
	}
	for _, n := range res.Notes {
		fmt.Printf("  note   : %s\n", n)
	}
	if res.DryRun && res.Diff != "" {
		fmt.Printf("--- preview ---\n%s", res.Diff)
	}
	if doctorHealthy != nil {
		fmt.Println()
		printDoctorSummary(*doctorHealthy, doctorChecks)
	}
	return 0
}

type headerSliceFlag []string

func (h *headerSliceFlag) String() string { return strings.Join(*h, ", ") }
func (h *headerSliceFlag) Set(v string) error {
	*h = append(*h, v)
	return nil
}

func cmdMCP(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: aguard mcp probe (--stdio <cmd> | --url <http(s)://...>) [--header 'Name: Value'] [--probe-oauth] [--timeout 10s] [--json]")
		return 2
	}
	if args[0] != "probe" {
		fmt.Fprintf(os.Stderr, "aguard mcp: unknown subcommand %q (expected probe)\n", args[0])
		return 2
	}
	fs := flag.NewFlagSet("mcp probe", flag.ContinueOnError)
	stdioCmd := fs.String("stdio", "", "stdio MCP server command line")
	urlStr := fs.String("url", "", "HTTP/HTTPS MCP server URL")
	var headers headerSliceFlag
	fs.Var(&headers, "header", "HTTP request header 'Name: Value' (repeatable; always redacted in logs/output)")
	probeOAuth := fs.Bool("probe-oauth", false, "also fetch /.well-known/oauth-authorization-server")
	timeout := fs.Duration("timeout", diagnostics.DefaultMCPTimeout, "probe timeout (hard cap 10s)")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if (strings.TrimSpace(*stdioCmd) == "" && strings.TrimSpace(*urlStr) == "") ||
		(strings.TrimSpace(*stdioCmd) != "" && strings.TrimSpace(*urlStr) != "") {
		fmt.Fprintln(os.Stderr, "usage: aguard mcp probe (--stdio <cmd> | --url <http(s)://...>) [flags]")
		return 2
	}

	res := diagnostics.ProbeMCP(context.Background(), diagnostics.MCPProbeOptions{
		Stdio:      *stdioCmd,
		URL:        *urlStr,
		Headers:    headers,
		ProbeOAuth: *probeOAuth,
		Timeout:    *timeout,
	})

	// Capture strictly redacted mcp_diagnostic JSONL event in AGUARD_HOME if available.
	if home, err := config.Home(); err == nil {
		logsDir := config.Defaults(home).LogsDir()
		if logger, lerr := diagnostics.Open(logsDir, "mcp-"+id.Short("p_")); lerr == nil {
			sev := "info"
			if !res.OK {
				sev = "error"
			}
			msg := fmt.Sprintf("MCP %s probe ok=%v", res.Mode, res.OK)
			if res.MatchedPattern != "" {
				msg = fmt.Sprintf("MCP %s probe matched %s", res.Mode, res.MatchedPattern)
			} else if res.Error != "" {
				msg = res.Error
			}
			logger.Log("mcp_diagnostic", sev, "mcp", msg, map[string]any{
				"mode":             res.Mode,
				"target":           res.Target,
				"ok":               res.OK,
				"status_code":      res.StatusCode,
				"exit_code":        res.ExitCode,
				"signal":           res.Signal,
				"duration_ms":      res.DurationMS,
				"protocol_version": res.ProtocolVersion,
				"www_authenticate": res.WWWAuthenticate,
				"matched_pattern":  res.MatchedPattern,
				"hint":             res.Hint,
				"stderr_tail":      res.StderrTail,
			})
			_ = logger.Close()
		}
	}

	if *asJSON {
		b, _ := json.MarshalIndent(res, "", "  ")
		fmt.Println(string(b))
		if !res.OK {
			return 1
		}
		return 0
	}

	fmt.Printf("aguard mcp probe (%s): ok=%v duration=%dms target=%s\n", res.Mode, res.OK, res.DurationMS, res.Target)
	if res.StatusCode != 0 {
		fmt.Printf("  http_status : %d (%s)\n", res.StatusCode, res.ContentType)
	}
	if res.ExitCode != 0 || res.Signal != "" {
		fmt.Printf("  exit        : code=%d signal=%s\n", res.ExitCode, res.Signal)
	}
	if res.ProtocolVersion != "" {
		fmt.Printf("  protocol    : %s\n", res.ProtocolVersion)
	}
	if res.WWWAuthenticate != "" {
		fmt.Printf("  www_auth    : %s\n", res.WWWAuthenticate)
	}
	if res.MatchedPattern != "" {
		fmt.Printf("  pattern     : %s\n", res.MatchedPattern)
	}
	if res.Hint != "" {
		fmt.Printf("  hint        : %s\n", res.Hint)
	}
	if res.Error != "" {
		fmt.Printf("  error       : %s\n", res.Error)
	}
	if res.StderrTail != "" {
		fmt.Printf("  stderr_tail : %s\n", strings.TrimSpace(res.StderrTail))
	}
	if !res.OK {
		return 1
	}
	return 0
}
