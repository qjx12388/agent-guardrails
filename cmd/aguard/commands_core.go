package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/agent-guardrails/aguard/internal/breaker"
	"github.com/agent-guardrails/aguard/internal/config"
	"github.com/agent-guardrails/aguard/internal/diagnostics"
	"github.com/agent-guardrails/aguard/internal/id"
	"github.com/agent-guardrails/aguard/internal/pricing"
	"github.com/agent-guardrails/aguard/internal/proxy"
	"github.com/agent-guardrails/aguard/internal/redact"
	"github.com/agent-guardrails/aguard/internal/snapshot"
	"github.com/agent-guardrails/aguard/internal/store"
)

func cmdInit(args []string) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	withIgnore := fs.Bool("with-ignore", false, "create a default .aguardignore in the current directory if absent")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	home, err := config.Home()
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard init: %v\n", err)
		return 1
	}
	if err := config.EnsureHome(home); err != nil {
		fmt.Fprintf(os.Stderr, "aguard init: %v\n", err)
		return 1
	}
	cfg := config.Defaults(home)
	if _, err := os.Stat(cfg.ConfigPath()); os.IsNotExist(err) {
		data, err := config.MarshalDefaultYAML(cfg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "aguard init: %v\n", err)
			return 1
		}
		if err := config.WriteAtomic(cfg.ConfigPath(), data, 0o600); err != nil {
			fmt.Fprintf(os.Stderr, "aguard init: write config.yaml: %v\n", err)
			return 1
		}
	}
	if _, err := os.Stat(cfg.PricingPath()); os.IsNotExist(err) {
		if err := config.WriteAtomic(cfg.PricingPath(), pricing.DefaultYAML, 0o600); err != nil {
			fmt.Fprintf(os.Stderr, "aguard init: write pricing.yaml: %v\n", err)
			return 1
		}
	}
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard init: open db: %v\n", err)
		return 1
	}
	tbl, err := pricing.LoadFile(cfg.PricingPath())
	if err == nil {
		_ = st.RecordPricingVersion(tbl.Version, tbl.EffectiveDate, tbl.SourcePath)
	}
	_ = st.Close()
	_ = os.Chmod(cfg.DBPath(), 0o600)

	if *withIgnore {
		igPath := filepath.Join(".", ".aguardignore")
		if _, err := os.Stat(igPath); os.IsNotExist(err) {
			content := "# .aguardignore — extra exclusions for aguard snapshots (gitignore syntax)\n.DS_Store\n*.log\n"
			if err := config.WriteAtomic(igPath, []byte(content), 0o644); err != nil {
				fmt.Fprintf(os.Stderr, "aguard init: write .aguardignore: %v\n", err)
				return 1
			}
		}
	}

	fmt.Printf("Initialized aguard home: %s\n", home)
	fmt.Printf("  config : %s\n", cfg.ConfigPath())
	fmt.Printf("  pricing: %s\n", cfg.PricingPath())
	fmt.Printf("  state  : %s\n", cfg.DBPath())
	return 0
}

type proxyState struct {
	PID       int    `json:"pid"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
	BaseURL   string `json:"base_url"`
	SessionID string `json:"session_id"`
	StartedAt string `json:"started_at"`
}

func cmdProxy(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: aguard proxy <start|stop|status> [flags]")
		return 2
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "start":
		return cmdProxyStart(rest)
	case "stop":
		return cmdProxyStop()
	case "status":
		return cmdProxyStatus(rest)
	default:
		fmt.Fprintf(os.Stderr, "aguard proxy: unknown subcommand %q (expected start|stop|status)\n", sub)
		return 2
	}
}

func cmdProxyStart(args []string) int {
	fs := flag.NewFlagSet("proxy start", flag.ContinueOnError)
	host := fs.String("host", "", "loopback bind host (default 127.0.0.1)")
	port := fs.Int("port", config.DefaultProxyPort, "port to bind (0 for ephemeral)")
	maxPrompt := fs.String("max-prompt-usd", "", "per-prompt USD cap")
	maxSession := fs.String("max-session-usd", "", "per-session USD cap")
	maxDay := fs.String("max-day-usd", "", "daily USD cap")
	maxRPM := fs.Int("max-rpm", 0, "loop detector RPM ceiling")
	noLoop := fs.Bool("no-loop-detect", false, "disable loop detection")
	noInject := fs.Bool("no-inject-usage", false, "do not inject stream_options.include_usage")
	recordPrompts := fs.Bool("record-prompts", false, "opt-in: log raw prompt bodies")
	onUnknown := fs.String("on-unknown-model", "", "warn|block")
	foreground := fs.Bool("foreground", false, "run in foreground instead of detaching")
	internalDaemon := fs.Bool("daemon-child", false, "internal flag")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	env, code := openRuntime("")
	if code != 0 {
		return code
	}
	defer env.store.Close()

	bindHost := env.cfg.Host
	if *host != "" {
		bindHost = *host
	}
	if err := config.ValidateLoopback(bindHost); err != nil {
		fmt.Fprintf(os.Stderr, "aguard proxy start: %v\n", err)
		return 2
	}

	// If not foreground and not already daemon child, spawn detached child.
	if !*foreground && !*internalDaemon {
		exe, err := os.Executable()
		if err != nil {
			fmt.Fprintf(os.Stderr, "aguard proxy start: %v\n", err)
			return 1
		}
		childArgs := []string{"proxy", "start", "--daemon-child", "--host", bindHost, "--port", strconv.Itoa(*port)}
		if *maxPrompt != "" {
			childArgs = append(childArgs, "--max-prompt-usd", *maxPrompt)
		}
		if *maxSession != "" {
			childArgs = append(childArgs, "--max-session-usd", *maxSession)
		}
		if *maxDay != "" {
			childArgs = append(childArgs, "--max-day-usd", *maxDay)
		}
		if *maxRPM > 0 {
			childArgs = append(childArgs, "--max-rpm", strconv.Itoa(*maxRPM))
		}
		if *noLoop {
			childArgs = append(childArgs, "--no-loop-detect")
		}
		if *noInject {
			childArgs = append(childArgs, "--no-inject-usage")
		}
		if *recordPrompts {
			childArgs = append(childArgs, "--record-prompts")
		}
		if *onUnknown != "" {
			childArgs = append(childArgs, "--on-unknown-model", *onUnknown)
		}
		// Remove stale state file.
		_ = os.Remove(env.cfg.ProxyStatePath())
		cmd := exec.Command(exe, childArgs...)
		cmd.Env = os.Environ()
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		devNull, _ := os.OpenFile(os.DevNull, os.O_RDWR, 0)
		if devNull != nil {
			cmd.Stdin = devNull
			cmd.Stdout = devNull
			cmd.Stderr = devNull
			defer devNull.Close()
		}
		if err := cmd.Start(); err != nil {
			fmt.Fprintf(os.Stderr, "aguard proxy start: spawn failed: %v\n", err)
			return 1
		}
		// Wait briefly for proxy.json to appear.
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if data, err := os.ReadFile(env.cfg.ProxyStatePath()); err == nil {
				var st proxyState
				if json.Unmarshal(data, &st) == nil && st.PID == cmd.Process.Pid {
					printProxyExports(st.BaseURL, st.SessionID, st.PID)
					return 0
				}
			}
			time.Sleep(50 * time.Millisecond)
		}
		fmt.Fprintln(os.Stderr, "aguard proxy start: timed out waiting for daemon health")
		return 1
	}

	if err := applyCapOverrides(env.cfg, *maxPrompt, *maxSession, *maxDay, *maxRPM, *onUnknown); err != nil {
		fmt.Fprintf(os.Stderr, "aguard proxy start: %v\n", err)
		return 2
	}

	sessID := id.Short("s_")
	logger, err := diagnostics.Open(env.cfg.LogsDir(), sessID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard proxy start: %v\n", err)
		return 1
	}
	defer logger.Close()

	cwd, _ := os.Getwd()
	_ = env.store.CreateSession(store.Session{
		ID:           sessID,
		RepoHash:     snapshot.RepoHash(cwd),
		RepoPath:     cwd,
		CommandName:  "proxy",
		StartedAt:    time.Now().UTC().Format(time.RFC3339Nano),
		MaxPromptND:  env.cfg.MaxPromptND,
		MaxSessionND: env.cfg.MaxSessionND,
		MaxDayND:     env.cfg.MaxDayND,
		BreakerState: "ok",
	})

	brk := breaker.New(breaker.Options{
		SessionID:              sessID,
		Store:                  env.store,
		Pricing:                env.pricing,
		Logger:                 logger,
		MaxPromptND:            env.cfg.MaxPromptND,
		MaxSessionND:           env.cfg.MaxSessionND,
		MaxDayND:               env.cfg.MaxDayND,
		WarnRatio:              env.cfg.WarnRatio,
		DayResetTZ:             env.cfg.DayResetTZ,
		LoopDetect:             !*noLoop && config.BoolOr(env.cfg.LoopDetect, true),
		LoopRepeatThreshold:    env.cfg.LoopRepeatThreshold,
		LoopRepeatWindow:       time.Duration(env.cfg.LoopRepeatWindowS) * time.Second,
		MaxRPM:                 env.cfg.MaxRPM,
		NoProgressCalls:        env.cfg.NoProgressCalls,
		NoProgressND:           env.cfg.NoProgressND,
		OnUnknownModel:         env.cfg.OnUnknownModel,
		DefaultMaxOutputTokens: env.cfg.DefaultMaxOutputTokens,
		OnWarn:                 func(msg string) { fmt.Fprintf(os.Stderr, "[aguard] %s\n", msg) },
	})

	srv, err := proxy.New(proxy.Options{
		Host:              bindHost,
		Port:              *port,
		SessionID:         sessID,
		Store:             env.store,
		Pricing:           env.pricing,
		Breaker:           brk,
		Logger:            logger,
		OpenAIUpstream:    os.Getenv("OPENAI_BASE_URL"),
		AnthropicUpstream: os.Getenv("ANTHROPIC_BASE_URL"),
		GeminiUpstream:    os.Getenv("GEMINI_API_BASE"),
		InjectUsage:       !*noInject && config.BoolOr(env.cfg.InjectUsage, true),
		RecordPrompts:     *recordPrompts || config.BoolOr(env.cfg.RecordPrompts, false),
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard proxy start: %v\n", err)
		return 2
	}
	if err := srv.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "aguard proxy start: %v\n", err)
		return 1
	}

	_, portStr := splitHostPort(srv.Addr())
	portNum, _ := strconv.Atoi(portStr)
	st := proxyState{
		PID:       os.Getpid(),
		Host:      bindHost,
		Port:      portNum,
		BaseURL:   srv.BaseURL(),
		SessionID: sessID,
		StartedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	stBytes, _ := json.MarshalIndent(st, "", "  ")
	_ = config.WriteAtomic(env.cfg.ProxyStatePath(), stBytes, 0o600)
	_ = config.WriteAtomic(env.cfg.ProxyPIDPath(), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600)

	logger.Log("session_start", "info", "proxy", "standalone proxy started", map[string]any{
		"addr": srv.Addr(), "pid": os.Getpid(), "pricing_version": env.pricing.Version,
	})
	if !*internalDaemon {
		printProxyExports(st.BaseURL, st.SessionID, st.PID)
	}

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = srv.Close(ctx)
	_ = os.Remove(env.cfg.ProxyStatePath())
	_ = os.Remove(env.cfg.ProxyPIDPath())
	_ = env.store.EndSession(sessID, 0, "SIGTERM", "")
	logger.Log("session_end", "info", "proxy", "standalone proxy stopped", map[string]any{"calls": srv.ProxiedCalls()})
	return 0
}

func printProxyExports(baseURL, sessID string, pid int) {
	fmt.Printf("aguard proxy running (pid=%d, session=%s)\n", pid, sessID)
	fmt.Printf("export OPENAI_BASE_URL=%s/openai/v1\n", baseURL)
	fmt.Printf("export ANTHROPIC_BASE_URL=%s/anthropic\n", baseURL)
	fmt.Printf("export GEMINI_API_BASE=%s/gemini\n", baseURL)
	fmt.Printf("export GOOGLE_GEMINI_BASE_URL=%s/gemini\n", baseURL)
	fmt.Printf("export AGUARD_SESSION_ID=%s\n", sessID)
}

func splitHostPort(addr string) (string, string) {
	if i := strings.LastIndexByte(addr, ':'); i >= 0 {
		return addr[:i], addr[i+1:]
	}
	return addr, ""
}

func cmdProxyStop() int {
	home, err := config.Home()
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard proxy stop: %v\n", err)
		return 1
	}
	cfg := config.Defaults(home)
	data, err := os.ReadFile(cfg.ProxyStatePath())
	if err != nil {
		if os.IsNotExist(err) {
			fmt.Println("aguard proxy is not running")
			return 0
		}
		fmt.Fprintf(os.Stderr, "aguard proxy stop: %v\n", err)
		return 1
	}
	var st proxyState
	if err := json.Unmarshal(data, &st); err != nil {
		_ = os.Remove(cfg.ProxyStatePath())
		return 1
	}
	if st.PID > 0 {
		if proc, err := os.FindProcess(st.PID); err == nil {
			_ = proc.Signal(syscall.SIGTERM)
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				if err := proc.Signal(syscall.Signal(0)); err != nil {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
		}
	}
	_ = os.Remove(cfg.ProxyStatePath())
	_ = os.Remove(cfg.ProxyPIDPath())
	fmt.Printf("Stopped aguard proxy (pid=%d)\n", st.PID)
	return 0
}

func cmdProxyStatus(args []string) int {
	fs := flag.NewFlagSet("proxy status", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	home, err := config.Home()
	if err != nil {
		return 1
	}
	cfg := config.Defaults(home)
	data, err := os.ReadFile(cfg.ProxyStatePath())
	if err != nil {
		if *asJSON {
			fmt.Println(`{"running":false}`)
		} else {
			fmt.Println("aguard proxy: stopped")
		}
		return 0
	}
	var st proxyState
	if err := json.Unmarshal(data, &st); err != nil {
		return 1
	}
	alive := false
	client := &http.Client{Timeout: 1 * time.Second}
	if resp, err := client.Get(st.BaseURL + "/_aguard/health"); err == nil {
		_ = resp.Body.Close()
		alive = resp.StatusCode == 200
	}
	if *asJSON {
		b, _ := json.MarshalIndent(map[string]any{
			"running":    alive,
			"pid":        st.PID,
			"base_url":   st.BaseURL,
			"session_id": st.SessionID,
			"started_at": st.StartedAt,
		}, "", "  ")
		fmt.Println(string(b))
		return 0
	}
	if alive {
		fmt.Printf("aguard proxy: running (pid=%d, url=%s, session=%s)\n", st.PID, st.BaseURL, st.SessionID)
	} else {
		fmt.Printf("aguard proxy: stale state (pid=%d not responding at %s)\n", st.PID, st.BaseURL)
	}
	return 0
}

func cmdRun(args []string) int {
	// Split flags before "--" from command after "--".
	sep := -1
	for i, a := range args {
		if a == "--" {
			sep = i
			break
		}
	}
	var flagArgs, cmdArgs []string
	if sep >= 0 {
		flagArgs = args[:sep]
		cmdArgs = args[sep+1:]
	} else {
		flagArgs = args
	}

	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	cwdFlag := fs.String("cwd", "", "workspace root directory (default current dir / git root)")
	hostFlag := fs.String("host", "", "loopback bind host (default 127.0.0.1)")
	portFlag := fs.Int("port", 0, "proxy port (default 0 ephemeral)")
	maxPrompt := fs.String("max-prompt-usd", "", "hard per-prompt USD cap")
	maxSession := fs.String("max-session-usd", "", "hard per-session USD cap")
	maxDay := fs.String("max-day-usd", "", "hard daily USD cap")
	maxRPM := fs.Int("max-rpm", 0, "runaway loop detector max requests/min")
	noLoop := fs.Bool("no-loop-detect", false, "disable runaway loop detection")
	noKill := fs.Bool("no-kill-on-trip", false, "return HTTP 429 only without killing child process group")
	abortGrace := fs.Duration("abort-grace", 0, "grace period before SIGTERM/SIGKILL on trip (default 2s)")
	cowBackend := fs.String("cow-backend", "", "snapshot backend: auto|apfs_clonefile|reflink|cas")
	workers := fs.Int("workers", 0, "parallel snapshot worker count (0 = auto)")
	noStatCache := fs.Bool("no-stat-cache", false, "force full SHA-256 re-hash on snapshots")
	snapshotMode := fs.String("snapshot-mode", "run", "snapshot mode: run|interval")
	snapshotInterval := fs.Duration("snapshot-interval", 60*time.Second, "checkpoint interval for --snapshot-mode=interval")
	allowUnsafe := fs.Bool("allow-unsafe-root", false, "allow snapshotting / or $HOME")
	includeGit := fs.Bool("include-git", false, "include .git metadata in snapshots")
	noSnapshot := fs.Bool("no-snapshot", false, "skip pre-run snapshot")
	noInject := fs.Bool("no-inject-usage", false, "do not inject OpenAI stream_options.include_usage")
	recordPrompts := fs.Bool("record-prompts", false, "opt-in: log raw prompt bodies")
	onUnknown := fs.String("on-unknown-model", "", "warn|block")
	captureStderr := fs.Bool("capture-stderr", true, "tee and classify child stderr for crash/MCP diagnostics")
	quiet := fs.Bool("quiet", false, "suppress live spend ticker on stderr")
	if err := fs.Parse(flagArgs); err != nil {
		return 2
	}
	if len(cmdArgs) == 0 {
		cmdArgs = fs.Args()
	}
	if len(cmdArgs) == 0 {
		fmt.Fprintln(os.Stderr, "aguard run: missing command (usage: aguard run [flags] -- <cmd> [args...])")
		return 2
	}

	repoRoot, err := snapshot.DetectRepoRoot(*cwdFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard run: %v\n", err)
		return 1
	}

	env, code := openRuntime(repoRoot)
	if code != 0 {
		return code
	}
	defer env.store.Close()

	if *hostFlag != "" {
		env.cfg.Host = *hostFlag
	}
	if err := config.ValidateLoopback(env.cfg.Host); err != nil {
		fmt.Fprintf(os.Stderr, "aguard run: %v\n", err)
		return 2
	}
	if err := applyCapOverrides(env.cfg, *maxPrompt, *maxSession, *maxDay, *maxRPM, *onUnknown); err != nil {
		fmt.Fprintf(os.Stderr, "aguard run: %v\n", err)
		return 2
	}
	if *cowBackend != "" {
		env.cfg.CowBackend = strings.ToLower(*cowBackend)
	}
	if *workers > 0 {
		env.cfg.SnapshotWorkers = *workers
	}
	if err := env.cfg.Finalize(); err != nil {
		fmt.Fprintf(os.Stderr, "aguard run: %v\n", err)
		return 2
	}

	// Warn (non-blocking) if storage exceeds max_storage_mb.
	if env.cfg.MaxStorageMB > 0 {
		used := dirSizeBytes(env.cfg.SnapshotsDir()) + dirSizeBytes(env.cfg.ObjectsDir())
		if used > env.cfg.MaxStorageMB*1024*1024 && !*quiet {
			fmt.Fprintf(os.Stderr, "[aguard] warning: storage %s exceeds max_storage_mb (%d MB); run `aguard gc --apply`\n",
				formatBytes(used), env.cfg.MaxStorageMB)
		}
	}

	sessID := id.Short("s_")
	logger, err := diagnostics.Open(env.cfg.LogsDir(), sessID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard run: %v\n", err)
		return 1
	}
	defer logger.Close()

	var preSnapID string
	var preSnapBackend string
	if !*noSnapshot {
		snapRes, err := snapshot.Create(snapshot.Options{
			RepoRoot:        repoRoot,
			HomeDir:         env.cfg.HomeDir,
			Store:           env.store,
			SessionID:       sessID,
			Trigger:         "pre-run",
			RequestedCoW:    env.cfg.CowBackend,
			Exclude:         env.cfg.Exclude,
			IncludeGit:      *includeGit,
			AllowUnsafeRoot: *allowUnsafe,
			MaxFiles:        env.cfg.MaxFiles,
			MaxRepoMB:       env.cfg.MaxRepoMB,
			Workers:         env.cfg.SnapshotWorkers,
			NoStatCache:     *noStatCache,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "aguard run: pre-run snapshot failed: %v\n", err)
			return 1
		}
		preSnapID = snapRes.Snapshot.ID
		preSnapBackend = snapRes.Snapshot.CowBackend
		for _, w := range snapRes.Warnings {
			logger.Log("snapshot_warn", "warn", "snapshot", w, nil)
			if !*quiet {
				fmt.Fprintf(os.Stderr, "[aguard] %s\n", w)
			}
		}
		logger.Log("snapshot_created", "info", "snapshot", "pre-run snapshot created", map[string]any{
			"snapshot_id": preSnapID,
			"backend":     preSnapBackend,
			"file_count":  snapRes.Snapshot.FileCount,
		})
	}

	var preSnapNull sql.NullString
	if preSnapID != "" {
		preSnapNull = sql.NullString{String: preSnapID, Valid: true}
	}
	cmdBase := filepath.Base(cmdArgs[0])
	if err := env.store.CreateSession(store.Session{
		ID:            sessID,
		RepoHash:      snapshot.RepoHash(repoRoot),
		RepoPath:      repoRoot,
		CommandName:   cmdBase,
		StartedAt:     time.Now().UTC().Format(time.RFC3339Nano),
		PreSnapshotID: preSnapNull,
		MaxPromptND:   env.cfg.MaxPromptND,
		MaxSessionND:  env.cfg.MaxSessionND,
		MaxDayND:      env.cfg.MaxDayND,
		BreakerState:  "ok",
	}); err != nil {
		fmt.Fprintf(os.Stderr, "aguard run: create session: %v\n", err)
		return 1
	}

	grace := time.Duration(env.cfg.AbortGraceS) * time.Second
	if *abortGrace > 0 {
		grace = *abortGrace
	}
	killOnTrip := !*noKill && config.BoolOr(env.cfg.KillOnTrip, true)

	var (
		tripExitCode atomic.Int32
		tripReason   atomic.Value
		childPID     atomic.Int64
		childDone    = make(chan struct{})
		killOnce     sync.Once
	)
	tripReason.Store("")

	killChildGroup := func() {
		killOnce.Do(func() {
			pid := int(childPID.Load())
			if pid <= 0 {
				return
			}
			pgid := -pid
			_ = syscall.Kill(pgid, syscall.SIGINT)
			select {
			case <-childDone:
				return
			case <-time.After(grace):
			}
			_ = syscall.Kill(pgid, syscall.SIGTERM)
			select {
			case <-childDone:
				return
			case <-time.After(grace):
			}
			_ = syscall.Kill(pgid, syscall.SIGKILL)
		})
	}

	brk := breaker.New(breaker.Options{
		SessionID:              sessID,
		Store:                  env.store,
		Pricing:                env.pricing,
		Logger:                 logger,
		MaxPromptND:            env.cfg.MaxPromptND,
		MaxSessionND:           env.cfg.MaxSessionND,
		MaxDayND:               env.cfg.MaxDayND,
		WarnRatio:              env.cfg.WarnRatio,
		DayResetTZ:             env.cfg.DayResetTZ,
		LoopDetect:             !*noLoop && config.BoolOr(env.cfg.LoopDetect, true),
		LoopRepeatThreshold:    env.cfg.LoopRepeatThreshold,
		LoopRepeatWindow:       time.Duration(env.cfg.LoopRepeatWindowS) * time.Second,
		MaxRPM:                 env.cfg.MaxRPM,
		NoProgressCalls:        env.cfg.NoProgressCalls,
		NoProgressND:           env.cfg.NoProgressND,
		OnUnknownModel:         env.cfg.OnUnknownModel,
		DefaultMaxOutputTokens: env.cfg.DefaultMaxOutputTokens,
		RepoRoot:               repoRoot,
		Exclude:                env.cfg.Exclude,
		OnWarn: func(msg string) {
			if !*quiet {
				fmt.Fprintf(os.Stderr, "[aguard] %s\n", msg)
			}
		},
		OnTrip: func(reason string, exitCode int, msg string) {
			tripReason.Store(reason)
			tripExitCode.Store(int32(exitCode))
			if !*quiet {
				fmt.Fprintf(os.Stderr, "[aguard] TRIP (%s): %s\n", reason, msg)
			}
			if killOnTrip {
				killChildGroup()
			}
		},
	})

	srv, err := proxy.New(proxy.Options{
		Host:              env.cfg.Host,
		Port:              *portFlag,
		SessionID:         sessID,
		Store:             env.store,
		Pricing:           env.pricing,
		Breaker:           brk,
		Logger:            logger,
		OpenAIUpstream:    os.Getenv("OPENAI_BASE_URL"),
		AnthropicUpstream: os.Getenv("ANTHROPIC_BASE_URL"),
		GeminiUpstream:    os.Getenv("GEMINI_API_BASE"),
		InjectUsage:       !*noInject && config.BoolOr(env.cfg.InjectUsage, true),
		RecordPrompts:     *recordPrompts || config.BoolOr(env.cfg.RecordPrompts, false),
		OnCallUpdate: func(u proxy.CallUpdate) {
			if *quiet || u.BlockedReason != "" {
				return
			}
			fmt.Fprintf(os.Stderr, "[aguard] session=%s cost=%s/%s day=%s/%s tok=%d/%d model=%s calls=%d\n",
				u.SessionID,
				pricing.FormatNano(u.SessionTotalND), pricing.FormatNano(env.cfg.MaxSessionND),
				pricing.FormatNano(u.DayTotalND), pricing.FormatNano(env.cfg.MaxDayND),
				u.InputTokens, u.OutputTokens, u.Model, u.TotalCalls,
			)
		},
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard run: %v\n", err)
		return 2
	}
	if err := srv.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "aguard run: %v\n", err)
		return 1
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Close(ctx)
	}()

	// Optional interval snapshot goroutine.
	stopInterval := make(chan struct{})
	if *snapshotMode == "interval" && !*noSnapshot && *snapshotInterval > 0 {
		go func() {
			t := time.NewTicker(*snapshotInterval)
			defer t.Stop()
			lastTree := ""
			for {
				select {
				case <-stopInterval:
					return
				case <-t.C:
					sr, err := snapshot.Create(snapshot.Options{
						RepoRoot: repoRoot, HomeDir: env.cfg.HomeDir, Store: env.store,
						SessionID: sessID, Trigger: "interval", RequestedCoW: env.cfg.CowBackend,
						Exclude: env.cfg.Exclude, IncludeGit: *includeGit,
						AllowUnsafeRoot: *allowUnsafe, MaxFiles: env.cfg.MaxFiles, MaxRepoMB: env.cfg.MaxRepoMB,
						Workers: env.cfg.SnapshotWorkers, NoStatCache: *noStatCache,
					})
					if err != nil {
						continue
					}
					if lastTree != "" && sr.Snapshot.TreeSHA256 == lastTree {
						_ = env.store.DeleteSnapshot(sr.Snapshot.ID)
						if sr.Snapshot.CowBackend != snapshot.BackendCAS {
							_ = os.RemoveAll(filepath.Dir(sr.Snapshot.StoragePath))
						}
						continue
					}
					lastTree = sr.Snapshot.TreeSHA256
				}
			}
		}()
	}

	childEnv := buildChildEnv(os.Environ(), srv.BaseURL(), sessID, config.BoolOr(env.cfg.MirrorGoogleGeminiBaseURL, true))
	injectedVars := []string{"OPENAI_BASE_URL", "ANTHROPIC_BASE_URL", "GEMINI_API_BASE", "AGUARD_SESSION_ID"}
	if config.BoolOr(env.cfg.MirrorGoogleGeminiBaseURL, true) {
		injectedVars = append(injectedVars, "GOOGLE_GEMINI_BASE_URL")
	}
	logger.Log("session_start", "info", "wrapper", "starting wrapped command", map[string]any{
		"command":         cmdBase,
		"args":            redact.Args(cmdArgs[1:]),
		"repo_hash":       snapshot.RepoHash(repoRoot),
		"cow_backend":     preSnapBackend,
		"pre_snapshot_id": preSnapID,
		"injected_env":    injectedVars,
		"proxy_url":       srv.BaseURL(),
	})

	cmd := exec.Command(cmdArgs[0], cmdArgs[1:]...)
	cmd.Dir = repoRoot
	cmd.Env = childEnv
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	stderrRing := diagnostics.NewRingBuffer(diagnostics.MaxRingBufferBytes)
	if *captureStderr {
		cmd.Stderr = io.MultiWriter(os.Stderr, stderrRing)
	} else {
		cmd.Stderr = os.Stderr
	}

	startTime := time.Now()
	if err := cmd.Start(); err != nil {
		close(childDone)
		close(stopInterval)
		logger.Log("child_exit", "error", "child", "failed to start command", map[string]any{
			"command": cmdBase, "error": redact.Text(err.Error()),
		})
		_ = env.store.EndSession(sessID, 1, "", "")
		fmt.Fprintf(os.Stderr, "aguard run: failed to start %s: %v\n", cmdArgs[0], err)
		return 1
	}
	if cmd.Process != nil {
		childPID.Store(int64(cmd.Process.Pid))
	}

	// Forward SIGINT/SIGTERM to child process group.
	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	sigDone := make(chan struct{})
	go func() {
		for {
			select {
			case sig := <-sigCh:
				if pid := int(childPID.Load()); pid > 0 {
					_ = syscall.Kill(-pid, sig.(syscall.Signal))
				}
			case <-sigDone:
				return
			}
		}
	}()

	waitErr := cmd.Wait()
	close(childDone)
	close(sigDone)
	signal.Stop(sigCh)
	close(stopInterval)

	durMS := time.Since(startTime).Milliseconds()
	exitCode := 0
	sigName := ""
	if waitErr != nil {
		var ee *exec.ExitError
		if errors.As(waitErr, &ee) {
			if ws, ok := ee.Sys().(syscall.WaitStatus); ok {
				if ws.Signaled() {
					sigName = ws.Signal().String()
					exitCode = 128 + int(ws.Signal())
				} else {
					exitCode = ws.ExitStatus()
				}
			} else {
				exitCode = ee.ExitCode()
			}
		} else {
			exitCode = 1
		}
	}

	stderrTail := ""
	if *captureStderr {
		stderrTail = stderrRing.Tail(diagnostics.MaxPersistedTailBytes)
	}
	exitData := map[string]any{
		"exit_code":    exitCode,
		"duration_ms":  durMS,
		"proxy_calls":  srv.ProxiedCalls(),
	}
	if sigName != "" {
		exitData["signal"] = sigName
	}
	if hint := diagnostics.ExitHint(exitCode, sigName); hint != "" {
		exitData["hint"] = hint
	}
	if exitCode != 0 && stderrTail != "" {
		exitData["stderr_tail"] = stderrTail
	}
	sev := "info"
	if exitCode != 0 {
		sev = "error"
	}
	logger.Log("child_exit", sev, "child", fmt.Sprintf("command %s exited with %d", cmdBase, exitCode), exitData)

	if exitCode != 0 || (*captureStderr && strings.Contains(strings.ToLower(stderrTail), "unrecognized client_id")) {
		if diag := diagnostics.ClassifyStderr(exitCode, sigName, stderrTail); diag != nil {
			logger.Log("mcp_diagnostic", "error", "mcp", diag.Message, map[string]any{
				"exit_code":       exitCode,
				"signal":          sigName,
				"matched_pattern": diag.MatchedPattern,
				"hint":            diag.Hint,
				"stderr_tail":     stderrTail,
			})
		}
	}

	finalState := ""
	tripCode := int(tripExitCode.Load())
	if tripCode != 0 {
		if tripCode == breaker.ExitLoopTrip {
			finalState = "loop_trip"
		} else {
			finalState = "budget_trip"
		}
		exitCode = tripCode
	}
	_ = env.store.EndSession(sessID, exitCode, sigName, finalState)
	logger.Log("session_end", "info", "wrapper", "session complete", map[string]any{
		"exit_code":   exitCode,
		"proxy_calls": srv.ProxiedCalls(),
		"breaker":     finalState,
	})

	if !*quiet && srv.ProxiedCalls() == 0 {
		fmt.Fprintf(os.Stderr, "[aguard] session=%s proxy_calls=0 (client may have bypassed *_BASE_URL)\n", sessID)
	}
	return exitCode
}

func buildChildEnv(baseEnv []string, proxyBaseURL, sessID string, mirrorGemini bool) []string {
	skip := map[string]bool{
		"OPENAI_BASE_URL":    true,
		"ANTHROPIC_BASE_URL": true,
		"GEMINI_API_BASE":    true,
		"AGUARD_SESSION_ID":  true,
		"NO_PROXY":           true,
		"no_proxy":           true,
	}
	if mirrorGemini {
		skip["GOOGLE_GEMINI_BASE_URL"] = true
	}
	existingNoProxy := ""
	out := make([]string, 0, len(baseEnv)+7)
	for _, kv := range baseEnv {
		k, v, ok := strings.Cut(kv, "=")
		if ok && (k == "NO_PROXY" || k == "no_proxy") {
			if existingNoProxy == "" {
				existingNoProxy = v
			}
			continue
		}
		if ok && skip[k] {
			continue
		}
		out = append(out, kv)
	}
	noProxy := ensureLoopbackNoProxy(existingNoProxy)
	out = append(out,
		"OPENAI_BASE_URL="+proxyBaseURL+"/openai/v1",
		"ANTHROPIC_BASE_URL="+proxyBaseURL+"/anthropic",
		"GEMINI_API_BASE="+proxyBaseURL+"/gemini",
		"AGUARD_SESSION_ID="+sessID,
		"NO_PROXY="+noProxy,
		"no_proxy="+noProxy,
	)
	if mirrorGemini {
		out = append(out, "GOOGLE_GEMINI_BASE_URL="+proxyBaseURL+"/gemini")
	}
	return out
}

func ensureLoopbackNoProxy(existing string) string {
	required := []string{"127.0.0.1", "localhost", "::1"}
	seen := make(map[string]bool)
	var parts []string
	for _, p := range strings.Split(existing, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if !seen[strings.ToLower(p)] {
			seen[strings.ToLower(p)] = true
			parts = append(parts, p)
		}
	}
	for _, r := range required {
		if !seen[r] {
			parts = append(parts, r)
		}
	}
	return strings.Join(parts, ",")
}

func applyCapOverrides(cfg *config.Config, maxPrompt, maxSession, maxDay string, maxRPM int, onUnknown string) error {
	if maxPrompt != "" {
		cfg.MaxPromptUSD = maxPrompt
	}
	if maxSession != "" {
		cfg.MaxSessionUSD = maxSession
	}
	if maxDay != "" {
		cfg.MaxDayUSD = maxDay
	}
	if maxRPM > 0 {
		cfg.MaxRPM = maxRPM
	}
	if onUnknown != "" {
		cfg.OnUnknownModel = strings.ToLower(onUnknown)
	}
	return cfg.Finalize()
}
