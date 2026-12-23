package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/agent-guardrails/aguard/internal/config"
	"github.com/agent-guardrails/aguard/internal/harness"
	"github.com/agent-guardrails/aguard/internal/snapshot"
)

func cmdHarness(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: aguard harness <detect|status|configure> [flags]")
		return 2
	}
	sub := strings.ToLower(strings.TrimSpace(args[0]))
	switch sub {
	case "detect", "status":
		return cmdHarnessDetect(sub, args[1:])
	case "configure":
		return cmdHarnessConfigure(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "aguard harness: unknown subcommand %q (expected detect, status, or configure)\n", sub)
		return 2
	}
}

func cmdHarnessDetect(sub string, args []string) int {
	fs := flag.NewFlagSet("harness "+sub, flag.ContinueOnError)
	port := fs.Int("port", config.DefaultProxyPort, "loopback proxy port")
	shell := fs.String("shell", "", "shell rc to inspect: zsh|bash|powershell")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	cwd, _ := os.Getwd()
	repoRoot, _ := snapshot.DetectRepoRoot(cwd)
	rep, err := harness.Detect(harness.DetectOptions{
		RepoRoot:  repoRoot,
		Shell:     *shell,
		ProxyPort: *port,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard harness %s: %v\n", sub, err)
		return 1
	}
	if *asJSON {
		b, _ := json.MarshalIndent(rep, "", "  ")
		fmt.Println(string(b))
		return 0
	}

	fmt.Printf("aguard harness %s (%s): %d detected, %d configured (proxy :%d)\n",
		sub, rep.Platform, rep.DetectedCount, rep.ConfiguredCount, rep.ProxyPort)
	for _, h := range rep.Harnesses {
		state := h.Status
		if !h.Installed {
			state = "not_installed"
		}
		path := h.BinaryPath
		if path == "" {
			path = h.AppBundlePath
		}
		if path == "" {
			path = h.ConfigPath
		}
		fmt.Printf("  %-16s %-14s %-14s %s\n", h.ID, state, h.IntegrationMode, path)
	}
	return 0
}

func reorderFlagArgs(args []string, boolFlags, valueFlags map[string]bool) []string {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if boolFlags[a] {
			flags = append(flags, a)
			continue
		}
		if valueFlags[a] {
			flags = append(flags, a)
			if i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
			continue
		}
		if eq := strings.IndexByte(a, '='); eq > 0 && (valueFlags[a[:eq]] || boolFlags[a[:eq]]) {
			flags = append(flags, a)
			continue
		}
		pos = append(pos, a)
	}
	return append(flags, pos...)
}

func cmdHarnessConfigure(args []string) int {
	fs := flag.NewFlagSet("harness configure", flag.ContinueOnError)
	allDetected := fs.Bool("all-detected", false, "configure all detected harnesses")
	dryRun := fs.Bool("dry-run", false, "preview redacted diffs without modifying files")
	uninstall := fs.Bool("uninstall", false, "remove only aguard-owned configuration blocks")
	scope := fs.String("scope", "user", "claude-code scope: user|project")
	shell := fs.String("shell", "", "shell rc: zsh|bash|powershell")
	port := fs.Int("port", config.DefaultProxyPort, "loopback proxy port")
	maxSession := fs.String("max-session-usd", config.DefaultMaxSessionUSD, "wrapper session USD cap")
	maxDay := fs.String("max-day-usd", config.DefaultMaxDayUSD, "wrapper day USD cap")
	asJSON := fs.Bool("json", false, "output JSON")
	valueFlags := map[string]bool{
		"-scope": true, "--scope": true,
		"-shell": true, "--shell": true,
		"-port": true, "--port": true,
		"-max-session-usd": true, "--max-session-usd": true,
		"-max-day-usd": true, "--max-day-usd": true,
	}
	boolFlags := map[string]bool{
		"-all-detected": true, "--all-detected": true,
		"-dry-run": true, "--dry-run": true,
		"-uninstall": true, "--uninstall": true,
		"-json": true, "--json": true,
	}
	if err := fs.Parse(reorderFlagArgs(args, boolFlags, valueFlags)); err != nil {
		return 2
	}

	ids := fs.Args()
	if !*allDetected && len(ids) == 0 {
		fmt.Fprintln(os.Stderr, "usage: aguard harness configure (<id>... | --all-detected) [--dry-run] [--uninstall] [--json]")
		return 2
	}

	cwd, _ := os.Getwd()
	repoRoot, _ := snapshot.DetectRepoRoot(cwd)
	rep, err := harness.Configure(harness.ConfigureOptions{
		IDs:           ids,
		AllDetected:   *allDetected,
		DryRun:        *dryRun,
		Uninstall:     *uninstall,
		Scope:         *scope,
		Shell:         *shell,
		Port:          *port,
		RepoRoot:      repoRoot,
		MaxSessionUSD: *maxSession,
		MaxDayUSD:     *maxDay,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard harness configure: %v\n", err)
		return 1
	}

	if *asJSON {
		b, _ := json.MarshalIndent(rep, "", "  ")
		fmt.Println(string(b))
		return 0
	}

	mode := ""
	if rep.DryRun {
		mode = " [dry-run]"
	}
	if rep.Uninstall {
		mode += " [uninstall]"
	}
	fmt.Printf("aguard harness configure%s: %d result(s)\n", mode, len(rep.Results))
	for _, r := range rep.Results {
		fmt.Printf("  %-16s %s\n", r.Tool, r.Action)
		for _, f := range r.Files {
			fmt.Printf("    file   : %s\n", f)
		}
		if r.Backup != "" {
			fmt.Printf("    backup : %s\n", r.Backup)
		}
		if rep.DryRun && r.Diff != "" {
			fmt.Print(r.Diff)
		}
	}
	return 0
}
