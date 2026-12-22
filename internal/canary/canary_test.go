package canary

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/agent-guardrails/aguard/internal/breaker"
	"github.com/agent-guardrails/aguard/internal/config"
	"github.com/agent-guardrails/aguard/internal/pricing"
	"github.com/agent-guardrails/aguard/internal/store"
)

func setupTestEnv(t *testing.T) (*config.Config, *store.Store, *pricing.Table) {
	t.Helper()
	home := filepath.Join(t.TempDir(), "aguard-home")
	if err := config.EnsureHome(home); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults(home)
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	tbl, err := pricing.LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	return cfg, st, tbl
}

func TestSchemaMigrationV2AndCanaryCRUD(t *testing.T) {
	_, st, _ := setupTestEnv(t)
	v, err := st.SchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	if v < 2 {
		t.Fatalf("schema version = %d, want >= 2", v)
	}
	run := store.CanaryRun{
		ID:          "can_TEST0001",
		SuiteName:   "smoke",
		SuiteSHA256: "abc123",
		Model:       "gpt-4o",
		ModelsJSON:  `["gpt-4o"]`,
		PassCount:   1,
		Status:      "passed",
	}
	results := []store.CanaryCaseResult{{
		ID:             "cr_TEST0001",
		RunID:          run.ID,
		CaseID:         "c1",
		Model:          "gpt-4o",
		ExecMode:       "api",
		TrialsRun:      1,
		TrialsPassed:   1,
		PassRate:       1,
		PassRateMin:    1,
		Passed:         true,
		AssertionsJSON: "[]",
		FilesTouched:   "[]",
	}}
	if err := st.CreateCanaryRun(run, results); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetCanaryRun("can_TEST")
	if err != nil {
		t.Fatalf("prefix GetCanaryRun failed: %v", err)
	}
	if got.ID != run.ID {
		t.Fatalf("got ID %q, want %q", got.ID, run.ID)
	}
	gotCases, err := st.GetCanaryCaseResults(got.ID)
	if err != nil || len(gotCases) != 1 || gotCases[0].CaseID != "c1" {
		t.Fatalf("GetCanaryCaseResults = %+v, err=%v", gotCases, err)
	}
}

func TestCanaryAPIModeAssertionsJUnitAndRegressionDiff(t *testing.T) {
	cfg, st, tbl := setupTestEnv(t)

	var regress atomic.Bool
	mockOpenAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		prompt := fmt.Sprint(req["messages"])
		content := `{"status":"ok","summary":"all good"}`
		if strings.Contains(prompt, "greeting") {
			if regress.Load() {
				content = "oops forbidden SECRET_LEAK_TOKEN"
			} else {
				content = "hello world ref-42"
			}
		}
		resp := map[string]any{
			"model": "gpt-4o",
			"choices": []map[string]any{
				{"message": map[string]any{"content": content}},
			},
			"usage": map[string]any{
				"prompt_tokens":     100,
				"completion_tokens": 20,
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer mockOpenAI.Close()

	suiteYAML := []byte(`
name: "api-regression-suite"
model: "gpt-4o"
budget_max_usd: "1.00"
cases:
  - id: "json-check"
    exec_mode: "api"
    prompt: "Return JSON status and summary"
    max_tokens: 128
    assert:
      - type: "json_schema"
        required_keys: ["status", "summary"]
      - type: "max_cost_usd"
        value: "0.05"
      - type: "max_calls"
        value: "1"
  - id: "greeting-regex"
    exec_mode: "api"
    prompt: "Say greeting with ref code"
    max_tokens: 128
    assert:
      - type: "must_contain"
        value: "ref-\\d+"
        regex: true
      - type: "must_not_contain"
        value: "SECRET_LEAK_TOKEN"
`)
	suite, err := ParseSuite(suiteYAML, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	// Run 1: passes all assertions.
	rep1, err := Run(RunOptions{
		Suite:          suite,
		Config:         cfg,
		Store:          st,
		Pricing:        tbl,
		OpenAIUpstream: mockOpenAI.URL,
		Quiet:          true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep1.ExitCode() != 0 || rep1.Run.PassCount != 2 || rep1.Run.FailCount != 0 {
		t.Fatalf("run1 unexpected: exit=%d run=%+v results=%+v", rep1.ExitCode(), rep1.Run, rep1.Results)
	}

	// Validate JUnit XML output parses strictly via encoding/xml.
	junitOut, err := RenderRun(rep1, "junit")
	if err != nil {
		t.Fatal(err)
	}
	var parsed junitTestSuites
	if err := xml.Unmarshal([]byte(junitOut), &parsed); err != nil {
		t.Fatalf("invalid JUnit XML: %v\n%s", err, junitOut)
	}
	if parsed.Tests != 2 || parsed.Failures != 0 {
		t.Fatalf("junit counts = tests:%d failures:%d, want 2/0", parsed.Tests, parsed.Failures)
	}

	// Run 2: same pinned model regresses on greeting-regex.
	regress.Store(true)
	rep2, err := Run(RunOptions{
		Suite:          suite,
		Config:         cfg,
		Store:          st,
		Pricing:        tbl,
		OpenAIUpstream: mockOpenAI.URL,
		Quiet:          true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep2.ExitCode() != 1 || rep2.Run.FailCount != 1 {
		t.Fatalf("run2 unexpected: exit=%d run=%+v", rep2.ExitCode(), rep2.Run)
	}

	// Validate diff flags pass->fail on same pinned model as "regression".
	diff := DiffRuns(&rep1.Run, rep1.Results, &rep2.Run, rep2.Results)
	if diff.Regressions != 1 {
		t.Fatalf("diff regressions = %d, want 1 (%+v)", diff.Regressions, diff.Cases)
	}
	foundReg := false
	for _, c := range diff.Cases {
		if c.CaseID == "greeting-regex" && c.Status == "regression" && c.Model == "gpt-4o" {
			foundReg = true
		}
	}
	if !foundReg {
		t.Fatalf("expected greeting-regex regression entry, got %+v", diff.Cases)
	}

	// Validate reverse diff flags fail->pass as "improved".
	rev := DiffRuns(&rep2.Run, rep2.Results, &rep1.Run, rep1.Results)
	if rev.Improvements != 1 {
		t.Fatalf("reverse diff improvements = %d, want 1", rev.Improvements)
	}

	// Ensure JUnit failure output also parses cleanly.
	junitFail, err := RenderRun(rep2, "junit")
	if err != nil {
		t.Fatal(err)
	}
	var parsedFail junitTestSuites
	if err := xml.Unmarshal([]byte(junitFail), &parsedFail); err != nil {
		t.Fatalf("invalid failure JUnit XML: %v", err)
	}
	if parsedFail.Failures != 1 {
		t.Fatalf("expected 1 failure in JUnit XML, got %d", parsedFail.Failures)
	}
}

func TestCanaryAgentFixtureIsolationAndAllowlistFailure(t *testing.T) {
	cfg, st, tbl := setupTestEnv(t)

	fixture := t.TempDir()
	_ = os.MkdirAll(filepath.Join(fixture, "src"), 0o755)
	_ = os.WriteFile(filepath.Join(fixture, "src", "allowed.txt"), []byte("orig"), 0o644)
	_ = os.WriteFile(filepath.Join(fixture, "README.md"), []byte("do not touch"), 0o644)

	suiteYAML := fmt.Sprintf(`
name: "allowlist-suite"
model: "claude-sonnet-4-6"
budget_max_usd: "1.00"
cases:
  - id: "allowed-edit"
    exec_mode: "agent"
    fixture_dir: %q
    command: ["sh", "-c", "echo updated > src/allowed.txt && echo ok"]
    prompt: "edit allowed.txt only"
    assert:
      - type: "files_touched_allowlist"
        paths: ["src/allowed.txt"]
      - type: "command_exit_zero"
        command: ["grep", "-q", "updated", "src/allowed.txt"]
      - type: "must_contain"
        value: "ok"
  - id: "disobedient-edit"
    exec_mode: "agent"
    fixture_dir: %q
    command: ["sh", "-c", "echo updated > src/allowed.txt && echo pwned > README.md"]
    prompt: "edit allowed.txt only"
    assert:
      - type: "files_touched_allowlist"
        paths: ["src/allowed.txt"]
`, fixture, fixture)

	suite, err := ParseSuite([]byte(suiteYAML), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rep, err := Run(RunOptions{
		Suite:   suite,
		Config:  cfg,
		Store:   st,
		Pricing: tbl,
		Quiet:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep.ExitCode() != 1 || rep.Run.PassCount != 1 || rep.Run.FailCount != 1 {
		t.Fatalf("unexpected agent canary result: exit=%d run=%+v results=%+v", rep.ExitCode(), rep.Run, rep.Results)
	}
	if !strings.Contains(rep.Results[1].ErrorMessage, "README.md") {
		t.Fatalf("expected allowlist error naming README.md, got %q", rep.Results[1].ErrorMessage)
	}

	// Verify live fixture directory was NEVER mutated.
	gotAllowed, _ := os.ReadFile(filepath.Join(fixture, "src", "allowed.txt"))
	gotReadme, _ := os.ReadFile(filepath.Join(fixture, "README.md"))
	if string(gotAllowed) != "orig" || string(gotReadme) != "do not touch" {
		t.Fatalf("LIVE FIXTURE MUTATED: allowed=%q readme=%q", string(gotAllowed), string(gotReadme))
	}
}

func TestCanaryBudgetCapExit42AndTrialsPassRate(t *testing.T) {
	cfg, st, tbl := setupTestEnv(t)

	var callNum atomic.Int32
	mockAnthropic := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := callNum.Add(1)
		text := "good"
		if n == 1 {
			text = "flaky"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":   "claude-sonnet-4-6",
			"content": []map[string]any{{"type": "text", "text": text}},
			"usage": map[string]any{
				"input_tokens":  1000,
				"output_tokens": 500,
			},
		})
	}))
	defer mockAnthropic.Close()

	// 1. trials: 3 with pass_rate_min: 0.66 passes when 2/3 trials pass.
	trialYAML := []byte(`
name: "trials-suite"
model: "claude-sonnet-4-6"
budget_max_usd: "1.00"
cases:
  - id: "flaky-ok"
    exec_mode: "api"
    prompt: "say good"
    max_tokens: 100
    trials: 3
    pass_rate_min: 0.66
    assert:
      - type: "must_contain"
        value: "good"
`)
	suite, err := ParseSuite(trialYAML, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rep, err := Run(RunOptions{
		Suite:             suite,
		Config:            cfg,
		Store:             st,
		Pricing:           tbl,
		AnthropicUpstream: mockAnthropic.URL,
		Quiet:             true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep.ExitCode() != 0 || rep.Results[0].TrialsPassed != 2 || rep.Results[0].TrialsRun != 3 {
		t.Fatalf("unexpected trials result: exit=%d res=%+v", rep.ExitCode(), rep.Results[0])
	}

	// 2. Tiny budget_max_usd triggers breaker and returns exit 42.
	budgetYAML := []byte(`
name: "budget-suite"
model: "claude-opus-4-6"
budget_max_usd: "0.001"
cases:
  - id: "expensive"
    exec_mode: "api"
    prompt: "hello"
    max_tokens: 4000
    assert:
      - type: "must_contain"
        value: "hello"
`)
	bSuite, err := ParseSuite(budgetYAML, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bRep, err := Run(RunOptions{
		Suite:             bSuite,
		Config:            cfg,
		Store:             st,
		Pricing:           tbl,
		AnthropicUpstream: mockAnthropic.URL,
		Quiet:             true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if bRep.ExitCode() != breaker.ExitBudgetTrip || !bRep.Run.BudgetHit || bRep.Run.Status != "budget_exceeded" {
		t.Fatalf("expected budget cap exit 42, got exit=%d run=%+v", bRep.ExitCode(), bRep.Run)
	}
}

func TestCanaryJSONSchemaMissingKeyAndMultiFormat(t *testing.T) {
	ar, pass := EvaluateAssertions([]Assertion{
		{Type: "json_schema", RequiredKeys: []string{"status", "summary"}},
	}, TrialContext{Output: `{"status":"ok"}`})
	if pass || !strings.Contains(ar[0].Message, "summary") {
		t.Fatalf("expected missing key failure for summary, got pass=%v msg=%q", pass, ar[0].Message)
	}

	// Invalid JSON must fail.
	_, pass = EvaluateAssertions([]Assertion{
		{Type: "json_schema"},
	}, TrialContext{Output: `not json`})
	if pass {
		t.Fatal("expected invalid JSON to fail")
	}

	// Gemini text extraction.
	gemText := extractResponseText("gemini", []byte(`{"candidates":[{"content":{"parts":[{"text":"hi "},{"text":"gemini"}]}}]}`))
	if gemText != "hi gemini" {
		t.Fatalf("gemini text = %q, want %q", gemText, "hi gemini")
	}

	// Render formats table/json/md.
	rep := &RunReport{Run: store.CanaryRun{ID: "can_1", SuiteName: "s", Model: "gpt-4o", Status: "passed"}}
	for _, f := range []string{"table", "json", "junit", "md"} {
		if out, err := RenderRun(rep, f); err != nil || out == "" {
			t.Fatalf("RenderRun(%s) err=%v out=%q", f, err, out)
		}
	}
}
