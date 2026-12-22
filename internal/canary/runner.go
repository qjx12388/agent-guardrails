package canary

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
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

const maxCapturedOutputBytes = 1024 * 1024

var errBudgetExceeded = errors.New("budget cap exceeded")

// RunOptions configures execution of a canary suite.
type RunOptions struct {
	Suite             *Suite
	Config            *config.Config
	Store             *store.Store
	Pricing           *pricing.Table
	RepoRoot          string
	GitSHA            string
	OpenAIUpstream    string
	AnthropicUpstream string
	GeminiUpstream    string
	HTTPTransport     http.RoundTripper
	Quiet             bool
}

// RunReport summarizes a completed canary suite execution.
type RunReport struct {
	Run     store.CanaryRun          `json:"run"`
	Results []store.CanaryCaseResult `json:"results"`
}

// ExitCode returns 42 if budget cap tripped, 1 if any case failed, else 0.
func (r *RunReport) ExitCode() int {
	if r.Run.BudgetHit {
		return breaker.ExitBudgetTrip
	}
	if r.Run.FailCount > 0 {
		return 1
	}
	return 0
}

// Run executes all cases across all models in opts.Suite under an embedded loopback
// proxy + breaker enforcing budget_max_usd, isolating fixture_dir via CoW snapshots.
func Run(opts RunOptions) (*RunReport, error) {
	if opts.Suite == nil {
		return nil, fmt.Errorf("missing canary suite")
	}
	if opts.Config == nil || opts.Store == nil || opts.Pricing == nil {
		return nil, fmt.Errorf("missing runtime dependencies")
	}

	models := opts.Suite.EffectiveModels()
	if len(models) == 0 {
		return nil, fmt.Errorf("canary suite has no models")
	}

	budgetND := opts.Suite.BudgetMaxND
	maxPromptND := opts.Config.MaxPromptND
	if maxPromptND <= 0 || maxPromptND > budgetND {
		maxPromptND = budgetND
	}
	maxDayND := opts.Config.MaxDayND
	if maxDayND > 0 && maxDayND < budgetND {
		budgetND = maxDayND
	}

	runID := id.Short("can_")
	sessID := id.Short("s_")
	logger, err := diagnostics.Open(opts.Config.LogsDir(), sessID)
	if err != nil {
		return nil, err
	}
	defer logger.Close()

	repoRoot := opts.RepoRoot
	if repoRoot == "" {
		repoRoot, _ = os.Getwd()
	}
	if err := opts.Store.CreateSession(store.Session{
		ID:           sessID,
		RepoHash:     snapshot.RepoHash(repoRoot),
		RepoPath:     repoRoot,
		CommandName:  "canary",
		StartedAt:    time.Now().UTC().Format(time.RFC3339Nano),
		MaxPromptND:  maxPromptND,
		MaxSessionND: budgetND,
		MaxDayND:     maxDayND,
		BreakerState: "ok",
	}); err != nil {
		return nil, fmt.Errorf("create canary session: %w", err)
	}

	var (
		budgetHit   atomic.Bool
		tripMsg     atomic.Value
		activePGID  atomic.Int64
		killMu      sync.Mutex
	)
	tripMsg.Store("")

	killActiveAgent := func() {
		killMu.Lock()
		pid := int(activePGID.Load())
		killMu.Unlock()
		if pid <= 0 {
			return
		}
		_ = syscall.Kill(-pid, syscall.SIGINT)
		time.Sleep(150 * time.Millisecond)
		_ = syscall.Kill(-pid, syscall.SIGTERM)
		time.Sleep(150 * time.Millisecond)
		_ = syscall.Kill(-pid, syscall.SIGKILL)
	}

	brk := breaker.New(breaker.Options{
		SessionID:              sessID,
		Store:                  opts.Store,
		Pricing:                opts.Pricing,
		Logger:                 logger,
		MaxPromptND:            maxPromptND,
		MaxSessionND:           budgetND,
		MaxDayND:               maxDayND,
		WarnRatio:              opts.Config.WarnRatio,
		DayResetTZ:             opts.Config.DayResetTZ,
		LoopDetect:             false, // Multi-trial canary runs intentionally repeat identical prompts.
		OnUnknownModel:         opts.Config.OnUnknownModel,
		DefaultMaxOutputTokens: 1024,
		OnWarn: func(msg string) {
			if !opts.Quiet {
				fmt.Fprintf(os.Stderr, "[aguard canary] %s\n", msg)
			}
		},
		OnTrip: func(reason string, exitCode int, msg string) {
			if strings.HasPrefix(reason, "budget_") || exitCode == breaker.ExitBudgetTrip {
				budgetHit.Store(true)
			}
			tripMsg.Store(msg)
			if !opts.Quiet {
				fmt.Fprintf(os.Stderr, "[aguard canary] TRIP (%s): %s\n", reason, msg)
			}
			killActiveAgent()
		},
	})

	openAIUp := opts.OpenAIUpstream
	if openAIUp == "" {
		openAIUp = os.Getenv("OPENAI_BASE_URL")
	}
	anthropicUp := opts.AnthropicUpstream
	if anthropicUp == "" {
		anthropicUp = os.Getenv("ANTHROPIC_BASE_URL")
	}
	geminiUp := opts.GeminiUpstream
	if geminiUp == "" {
		geminiUp = os.Getenv("GEMINI_API_BASE")
	}

	srv, err := proxy.New(proxy.Options{
		Host:              config.DefaultHost,
		Port:              0,
		SessionID:         sessID,
		Store:             opts.Store,
		Pricing:           opts.Pricing,
		Breaker:           brk,
		Logger:            logger,
		OpenAIUpstream:    openAIUp,
		AnthropicUpstream: anthropicUp,
		GeminiUpstream:    geminiUp,
		InjectUsage:       true,
		RecordPrompts:     false,
		Transport:         opts.HTTPTransport,
	})
	if err != nil {
		return nil, err
	}
	if err := srv.Start(); err != nil {
		return nil, err
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Close(ctx)
	}()

	httpClient := &http.Client{Timeout: 120 * time.Second}
	gitSHA := opts.GitSHA
	if gitSHA == "" {
		gitSHA = DetectGitSHA(repoRoot)
	}

	startAll := time.Now()
	totalPlanned := len(models) * len(opts.Suite.Cases)
	var results []store.CanaryCaseResult
	passCount := 0
	failCount := 0
	var totalCostND int64

	runStopped := false
	for _, model := range models {
		if runStopped {
			break
		}
		provider := InferProvider(opts.Suite.Provider, model)

		for _, c := range opts.Suite.Cases {
			if budgetHit.Load() {
				runStopped = true
				break
			}
			caseStart := time.Now()
			trialsRun := 0
			trialsPassed := 0
			var caseCostND, caseCalls, caseInTok, caseOutTok int64
			var lastAssertions []AssertionResult
			var lastErr string
			var touchedUnion []string
			touchedSeen := make(map[string]bool)

			for trial := 0; trial < c.Trials; trial++ {
				if budgetHit.Load() {
					runStopped = true
					break
				}
				trialsRun++

				workDir := ""
				cleanupWork := func() {}
				if c.FixtureDir != "" {
					wd, clean, err := cloneFixtureCoW(c.FixtureDir, opts.Config, opts.Store, sessID)
					if err != nil {
						lastErr = fmt.Sprintf("fixture clone failed: %v", err)
						continue
					}
					workDir = wd
					cleanupWork = clean
				} else if c.ExecMode == "agent" {
					wd, err := os.MkdirTemp("", "aguard-canary-*")
					if err != nil {
						lastErr = fmt.Sprintf("create temp dir: %v", err)
						continue
					}
					workDir = wd
					cleanupWork = func() { _ = os.RemoveAll(wd) }
				}

				beforeSigs, _ := snapshotDirSigs(workDir)
				beforeSum, _ := opts.Store.SpendSummary(store.SpendFilter{SessionID: sessID})

				var output string
				var execErr error
				timeout := time.Duration(c.TimeoutS) * time.Second

				if c.ExecMode == "agent" {
					output, execErr = runAgentTrial(c, model, workDir, srv.BaseURL(), sessID, timeout, &activePGID)
				} else {
					output, execErr = runAPITrial(httpClient, srv.BaseURL(), provider, model, c, timeout)
				}

				afterSum, _ := opts.Store.SpendSummary(store.SpendFilter{SessionID: sessID})
				afterSigs, _ := snapshotDirSigs(workDir)
				touched := diffDirSigs(beforeSigs, afterSigs)
				for _, tp := range touched {
					if !touchedSeen[tp] {
						touchedSeen[tp] = true
						touchedUnion = append(touchedUnion, tp)
					}
				}

				var tCost, tCalls, tIn, tOut int64
				if beforeSum != nil && afterSum != nil {
					tCost = afterSum.TotalCostND - beforeSum.TotalCostND
					tCalls = afterSum.TotalCalls - beforeSum.TotalCalls
					tIn = afterSum.InputTokens - beforeSum.InputTokens
					tOut = afterSum.OutputTokens - beforeSum.OutputTokens
				}
				caseCostND += tCost
				caseCalls += tCalls
				caseInTok += tIn
				caseOutTok += tOut

				if errors.Is(execErr, errBudgetExceeded) {
					budgetHit.Store(true)
				}
				if budgetHit.Load() {
					cleanupWork()
					runStopped = true
					break
				}

				if execErr != nil {
					lastErr = redact.Text(execErr.Error())
					lastAssertions = []AssertionResult{{Type: "execution", Passed: false, Message: lastErr}}
					cleanupWork()
					continue
				}

				aResults, aPass := EvaluateAssertions(c.Assert, TrialContext{
					Output:       output,
					WorkDir:      workDir,
					FilesTouched: touched,
					CostND:       tCost,
					Calls:        tCalls,
					Timeout:      timeout,
				})
				lastAssertions = aResults
				cleanupWork()
				if aPass {
					trialsPassed++
				} else {
					var fails []string
					for _, ar := range aResults {
						if !ar.Passed {
							fails = append(fails, fmt.Sprintf("%s: %s", ar.Type, ar.Message))
						}
					}
					lastErr = strings.Join(fails, "; ")
				}
			}

			if budgetHit.Load() && trialsRun == 0 {
				break
			}
			passRate := 0.0
			if trialsRun > 0 {
				passRate = float64(trialsPassed) / float64(trialsRun)
			}
			passed := !budgetHit.Load() && trialsRun > 0 && passRate+1e-9 >= c.PassRateMin
			if passed {
				passCount++
				lastErr = ""
			} else {
				failCount++
				if budgetHit.Load() && lastErr == "" {
					lastErr = fmt.Sprint(tripMsg.Load())
				}
			}
			totalCostND += caseCostND

			assertBytes, _ := json.Marshal(lastAssertions)
			if touchedUnion == nil {
				touchedUnion = []string{}
			}
			touchedBytes, _ := json.Marshal(touchedUnion)

			results = append(results, store.CanaryCaseResult{
				ID:             id.Short("cr_"),
				RunID:          runID,
				CaseID:         c.ID,
				Model:          model,
				ExecMode:       c.ExecMode,
				TrialsRun:      trialsRun,
				TrialsPassed:   trialsPassed,
				PassRate:       passRate,
				PassRateMin:    c.PassRateMin,
				Passed:         passed,
				CostND:         caseCostND,
				Calls:          caseCalls,
				InputTokens:    caseInTok,
				OutputTokens:   caseOutTok,
				DurationMS:     time.Since(caseStart).Milliseconds(),
				AssertionsJSON: string(assertBytes),
				ErrorMessage:   redact.Text(lastErr),
				FilesTouched:   string(touchedBytes),
			})
		}
	}

	skippedCount := totalPlanned - len(results)
	if skippedCount < 0 {
		skippedCount = 0
	}

	status := "passed"
	finalBreaker := "ok"
	finalExit := 0
	if budgetHit.Load() {
		status = "budget_exceeded"
		finalBreaker = "budget_trip"
		finalExit = breaker.ExitBudgetTrip
	} else if failCount > 0 {
		status = "failed"
		finalExit = 1
	}

	_ = opts.Store.EndSession(sessID, finalExit, "", finalBreaker)

	modelsJSON, _ := json.Marshal(models)
	primaryModel := strings.Join(models, ",")
	if len(models) == 1 {
		primaryModel = models[0]
	}

	run := store.CanaryRun{
		ID:           runID,
		SuiteName:    opts.Suite.Name,
		SuiteSHA256:  opts.Suite.SHA256,
		Model:        primaryModel,
		ModelsJSON:   string(modelsJSON),
		GitSHA:       gitSHA,
		PassCount:    passCount,
		FailCount:    failCount,
		SkippedCount: skippedCount,
		BudgetHit:    budgetHit.Load(),
		CostND:       totalCostND,
		DurationMS:   time.Since(startAll).Milliseconds(),
		Status:       status,
		CreatedAt:    time.Now().UTC().Format(time.RFC3339Nano),
	}
	if err := opts.Store.CreateCanaryRun(run, results); err != nil {
		return nil, fmt.Errorf("persist canary run: %w", err)
	}
	return &RunReport{Run: run, Results: results}, nil
}

// cloneFixtureCoW snapshots fixtureDir via the existing CoW snapshot engine and clones
// all captured entries into a fresh ephemeral temp directory so fixtureDir is never mutated.
func cloneFixtureCoW(fixtureDir string, cfg *config.Config, st *store.Store, sessID string) (string, func(), error) {
	snapRes, err := snapshot.Create(snapshot.Options{
		RepoRoot:     fixtureDir,
		HomeDir:      cfg.HomeDir,
		Store:        st,
		SessionID:    sessID,
		Trigger:      "canary-fixture",
		RequestedCoW: cfg.CowBackend,
		Exclude:      cfg.Exclude,
		MaxFiles:     cfg.MaxFiles,
		MaxRepoMB:    cfg.MaxRepoMB,
	})
	if err != nil {
		return "", nil, err
	}
	files, err := st.GetSnapshotFiles(snapRes.Snapshot.ID)
	if err != nil {
		cleanupTempSnapshot(st, snapRes.Snapshot)
		return "", nil, err
	}
	workDir, err := os.MkdirTemp("", "aguard-canary-*")
	if err != nil {
		cleanupTempSnapshot(st, snapRes.Snapshot)
		return "", nil, err
	}

	for _, f := range files {
		dst := filepath.Join(workDir, filepath.FromSlash(f.RelPath))
		if f.EntryType == "symlink" {
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				_ = os.RemoveAll(workDir)
				cleanupTempSnapshot(st, snapRes.Snapshot)
				return "", nil, err
			}
			if err := os.Symlink(f.SymlinkTarget, dst); err != nil {
				_ = os.RemoveAll(workDir)
				cleanupTempSnapshot(st, snapRes.Snapshot)
				return "", nil, err
			}
			continue
		}
		if f.EntryType != "file" {
			continue
		}
		src := snapshot.BlobSourcePath(cfg.HomeDir, &snapRes.Snapshot, f)
		if err := snapshot.CloneOrCopyTo(src, dst, os.FileMode(f.Mode)); err != nil {
			_ = os.RemoveAll(workDir)
			cleanupTempSnapshot(st, snapRes.Snapshot)
			return "", nil, err
		}
	}

	cleanupTempSnapshot(st, snapRes.Snapshot)
	return workDir, func() { _ = os.RemoveAll(workDir) }, nil
}

func cleanupTempSnapshot(st *store.Store, snap store.Snapshot) {
	if snap.CowBackend != snapshot.BackendCAS && snap.StoragePath != "" && snap.StoragePath != snapshot.BackendCAS {
		_ = os.RemoveAll(filepath.Dir(snap.StoragePath))
	}
	_ = st.DeleteSnapshot(snap.ID)
}

func runAPITrial(client *http.Client, proxyBase, provider, model string, c Case, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	var urlStr string
	var payload map[string]any
	headers := map[string]string{"Content-Type": "application/json"}

	switch provider {
	case "anthropic":
		urlStr = proxyBase + "/anthropic/v1/messages"
		payload = map[string]any{
			"model":      model,
			"max_tokens": c.MaxTokens,
			"messages":   []map[string]any{{"role": "user", "content": c.Prompt}},
		}
		if c.System != "" {
			payload["system"] = c.System
		}
		headers["anthropic-version"] = "2023-06-01"
		if k := os.Getenv("ANTHROPIC_API_KEY"); k != "" {
			headers["x-api-key"] = k
		}
	case "gemini":
		urlStr = proxyBase + "/gemini/v1beta/models/" + model + ":generateContent"
		payload = map[string]any{
			"contents": []map[string]any{
				{"role": "user", "parts": []map[string]any{{"text": c.Prompt}}},
			},
			"generationConfig": map[string]any{
				"maxOutputTokens": c.MaxTokens,
			},
		}
		if c.System != "" {
			payload["systemInstruction"] = map[string]any{
				"parts": []map[string]any{{"text": c.System}},
			}
		}
		if k := os.Getenv("GEMINI_API_KEY"); k != "" {
			headers["x-goog-api-key"] = k
		} else if k := os.Getenv("GOOGLE_API_KEY"); k != "" {
			headers["x-goog-api-key"] = k
		}
	default: // openai
		urlStr = proxyBase + "/openai/v1/chat/completions"
		msgs := make([]map[string]any, 0, 2)
		if c.System != "" {
			msgs = append(msgs, map[string]any{"role": "system", "content": c.System})
		}
		msgs = append(msgs, map[string]any{"role": "user", "content": c.Prompt})
		payload = map[string]any{
			"model":      model,
			"max_tokens": c.MaxTokens,
			"messages":   msgs,
		}
		if k := os.Getenv("OPENAI_API_KEY"); k != "" {
			headers["Authorization"] = "Bearer " + k
		}
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, urlStr, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxCapturedOutputBytes))
	if err != nil {
		return "", err
	}
	if resp.StatusCode == http.StatusTooManyRequests && strings.HasPrefix(resp.Header.Get("X-Aguard-Reason"), "budget_") {
		return "", fmt.Errorf("%w (%s)", errBudgetExceeded, resp.Header.Get("X-Aguard-Reason"))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, redact.Text(strings.TrimSpace(string(respBody))))
	}
	return extractResponseText(provider, respBody), nil
}

func extractResponseText(provider string, body []byte) string {
	var obj map[string]any
	if err := json.Unmarshal(body, &obj); err != nil {
		return string(body)
	}
	switch provider {
	case "anthropic":
		if content, ok := obj["content"].([]any); ok {
			var parts []string
			for _, item := range content {
				if m, ok := item.(map[string]any); ok {
					if t, ok := m["text"].(string); ok {
						parts = append(parts, t)
					}
				}
			}
			if len(parts) > 0 {
				return strings.Join(parts, "")
			}
		}
	case "gemini":
		if cands, ok := obj["candidates"].([]any); ok && len(cands) > 0 {
			if c0, ok := cands[0].(map[string]any); ok {
				if cont, ok := c0["content"].(map[string]any); ok {
					if parts, ok := cont["parts"].([]any); ok {
						var texts []string
						for _, p := range parts {
							if pm, ok := p.(map[string]any); ok {
								if t, ok := pm["text"].(string); ok {
									texts = append(texts, t)
								}
							}
						}
						if len(texts) > 0 {
							return strings.Join(texts, "")
						}
					}
				}
			}
		}
	default: // openai
		if choices, ok := obj["choices"].([]any); ok && len(choices) > 0 {
			if ch0, ok := choices[0].(map[string]any); ok {
				if msg, ok := ch0["message"].(map[string]any); ok {
					if s, ok := msg["content"].(string); ok {
						return s
					}
				}
			}
		}
		if outText, ok := obj["output_text"].(string); ok {
			return outText
		}
	}
	return string(body)
}

func runAgentTrial(c Case, model, workDir, proxyBase, sessID string, timeout time.Duration, activePGID *atomic.Int64) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	sub := func(s string) string {
		r := strings.NewReplacer(
			"{{prompt}}", c.Prompt,
			"{{model}}", model,
			"{{fixture_dir}}", workDir,
		)
		return r.Replace(s)
	}

	var cmd *exec.Cmd
	if len(c.Command) == 1 {
		cmd = exec.CommandContext(ctx, "sh", "-c", sub(c.Command[0]))
	} else {
		args := make([]string, len(c.Command)-1)
		for i, a := range c.Command[1:] {
			args[i] = sub(a)
		}
		cmd = exec.CommandContext(ctx, sub(c.Command[0]), args...)
	}
	cmd.Dir = workDir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Env = buildCanaryEnv(os.Environ(), proxyBase, sessID, c.ID, model, c.Prompt)

	stdoutBuf := &cappedBuffer{max: maxCapturedOutputBytes}
	stderrBuf := &cappedBuffer{max: 64 * 1024}
	cmd.Stdout = stdoutBuf
	cmd.Stderr = stderrBuf

	if err := cmd.Start(); err != nil {
		return "", err
	}
	if cmd.Process != nil {
		activePGID.Store(int64(cmd.Process.Pid))
		defer activePGID.Store(0)
	}

	waitErr := cmd.Wait()
	if waitErr != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			if cmd.Process != nil {
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			}
			return stdoutBuf.String(), fmt.Errorf("agent timed out after %s", timeout)
		}
		errTail := redact.Text(strings.TrimSpace(stderrBuf.String()))
		if len(errTail) > 300 {
			errTail = errTail[:300] + "..."
		}
		if errTail != "" {
			return stdoutBuf.String(), fmt.Errorf("agent failed (%v): %s", waitErr, errTail)
		}
		return stdoutBuf.String(), fmt.Errorf("agent failed: %v", waitErr)
	}
	return stdoutBuf.String(), nil
}

func buildCanaryEnv(base []string, proxyBase, sessID, caseID, model, prompt string) []string {
	skip := map[string]bool{
		"OPENAI_BASE_URL":        true,
		"ANTHROPIC_BASE_URL":     true,
		"GEMINI_API_BASE":        true,
		"GOOGLE_GEMINI_BASE_URL": true,
		"AGUARD_SESSION_ID":      true,
		"NO_PROXY":               true,
		"no_proxy":               true,
	}
	out := make([]string, 0, len(base)+10)
	for _, kv := range base {
		k, _, ok := strings.Cut(kv, "=")
		if ok && skip[k] {
			continue
		}
		out = append(out, kv)
	}
	out = append(out,
		"OPENAI_BASE_URL="+proxyBase+"/openai/v1",
		"ANTHROPIC_BASE_URL="+proxyBase+"/anthropic",
		"GEMINI_API_BASE="+proxyBase+"/gemini",
		"GOOGLE_GEMINI_BASE_URL="+proxyBase+"/gemini",
		"AGUARD_SESSION_ID="+sessID,
		"AGUARD_CANARY_CASE_ID="+caseID,
		"AGUARD_CANARY_MODEL="+model,
		"AGUARD_CANARY_PROMPT="+prompt,
		"NO_PROXY=127.0.0.1,localhost,::1",
		"no_proxy=127.0.0.1,localhost,::1",
	)
	return out
}

type cappedBuffer struct {
	buf bytes.Buffer
	max int
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	rem := b.max - b.buf.Len()
	if rem > 0 {
		if len(p) <= rem {
			_, _ = b.buf.Write(p)
		} else {
			_, _ = b.buf.Write(p[:rem])
		}
	}
	return len(p), nil
}

func (b *cappedBuffer) String() string {
	return b.buf.String()
}
