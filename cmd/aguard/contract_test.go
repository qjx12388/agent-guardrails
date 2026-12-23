package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agent-guardrails/aguard/internal/breaker"
	"github.com/agent-guardrails/aguard/internal/diagnostics"
	"github.com/agent-guardrails/aguard/internal/pricing"
	"github.com/agent-guardrails/aguard/internal/proxy"
	"github.com/agent-guardrails/aguard/internal/router"
	"github.com/agent-guardrails/aguard/internal/store"
)

// validateAgainstSchema validates a decoded JSON value against a Draft 2020-12 schema subset.
func validateAgainstSchema(t *testing.T, schemaPath string, rawJSON []byte) {
	t.Helper()
	sb, err := os.ReadFile(schemaPath)
	if err != nil {
		t.Fatalf("read schema %s: %v", schemaPath, err)
	}
	var schema map[string]any
	if err := json.Unmarshal(sb, &schema); err != nil {
		t.Fatalf("parse schema %s: %v", schemaPath, err)
	}
	if schema["$schema"] != "https://json-schema.org/draft/2020-12/schema" {
		t.Fatalf("schema %s missing Draft 2020-12 $schema", schemaPath)
	}
	var val any
	if err := json.Unmarshal(rawJSON, &val); err != nil {
		t.Fatalf("parse JSON output for %s: %v\nraw:\n%s", schemaPath, err, string(rawJSON))
	}
	if err := checkSchemaNode(schema, val, "$"); err != nil {
		t.Fatalf("schema %s validation failed: %v\nraw:\n%s", schemaPath, err, string(rawJSON))
	}
}

func checkSchemaNode(schema map[string]any, val any, path string) error {
	if oneOf, ok := schema["oneOf"].([]any); ok {
		matches := 0
		for _, sub := range oneOf {
			if sm, ok := sub.(map[string]any); ok {
				if err := checkSchemaNode(sm, val, path); err == nil {
					matches++
				}
			}
		}
		if matches != 1 {
			return fmt.Errorf("%s: matched %d oneOf branches, want 1", path, matches)
		}
		return nil
	}
	if typ, ok := schema["type"]; ok {
		if !matchesType(typ, val) {
			return fmt.Errorf("%s: value %T (%v) does not match type %v", path, val, val, typ)
		}
	}
	if c, hasConst := schema["const"]; hasConst {
		if fmt.Sprintf("%#v", val) != fmt.Sprintf("%#v", c) {
			return fmt.Errorf("%s: got %#v, want const %#v", path, val, c)
		}
	}
	if enumList, ok := schema["enum"].([]any); ok {
		found := false
		for _, e := range enumList {
			if fmt.Sprintf("%#v", val) == fmt.Sprintf("%#v", e) {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("%s: %#v not in enum %v", path, val, enumList)
		}
	}
	if num, ok := val.(float64); ok {
		if min, hasMin := schema["minimum"].(float64); hasMin && num < min {
			return fmt.Errorf("%s: %v < minimum %v", path, num, min)
		}
	}
	if obj, ok := val.(map[string]any); ok {
		if req, ok := schema["required"].([]any); ok {
			for _, rk := range req {
				k := rk.(string)
				if _, exists := obj[k]; !exists {
					return fmt.Errorf("%s: missing required field %q", path, k)
				}
			}
		}
		props, _ := schema["properties"].(map[string]any)
		if addl, hasAddl := schema["additionalProperties"].(bool); hasAddl && !addl {
			for k := range obj {
				if _, allowed := props[k]; !allowed {
					return fmt.Errorf("%s: unexpected additional property %q", path, k)
				}
			}
		}
		for k, subRaw := range props {
			if v, exists := obj[k]; exists {
				if sm, ok := subRaw.(map[string]any); ok {
					if err := checkSchemaNode(sm, v, path+"."+k); err != nil {
						return err
					}
				}
			}
		}
	}
	if arr, ok := val.([]any); ok {
		if itemSchema, ok := schema["items"].(map[string]any); ok {
			for i, elem := range arr {
				if err := checkSchemaNode(itemSchema, elem, fmt.Sprintf("%s[%d]", path, i)); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func matchesType(typ any, val any) bool {
	checkOne := func(t string) bool {
		switch t {
		case "null":
			return val == nil
		case "boolean":
			_, ok := val.(bool)
			return ok
		case "string":
			_, ok := val.(string)
			return ok
		case "number":
			_, ok := val.(float64)
			return ok
		case "integer":
			f, ok := val.(float64)
			return ok && math.Trunc(f) == f
		case "object":
			_, ok := val.(map[string]any)
			return ok
		case "array":
			_, ok := val.([]any)
			return ok
		default:
			return false
		}
	}
	switch x := typ.(type) {
	case string:
		return checkOne(x)
	case []any:
		for _, item := range x {
			if s, ok := item.(string); ok && checkOne(s) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func TestFrozenContractSchemasAndExitCodes(t *testing.T) {
	home := filepath.Join(t.TempDir(), "aguard-home")
	repo := t.TempDir()
	t.Setenv("AGUARD_HOME", home)
	schemasDir := filepath.Join("..", "..", "schemas")

	// Exit code 0: init & version
	if code := runCLI([]string{"init"}); code != 0 {
		t.Fatalf("init exit=%d, want 0", code)
	}
	// Exit code 2: unknown command
	if code := runCLI([]string{"nonexistent-subcmd"}); code != 2 {
		t.Fatalf("unknown cmd exit=%d, want 2", code)
	}
	// Exit code 2: sync disabled by default without --dry-run
	if code := runCLI([]string{"sync"}); code != 2 {
		t.Fatalf("sync default disabled exit=%d, want 2", code)
	}
	// Exit code 1: missing snapshot on diff
	if code := runCLI([]string{"diff", "snap_DOES_NOT_EXIST", "--repo", repo}); code != 1 {
		t.Fatalf("missing snapshot diff exit=%d, want 1", code)
	}

	_ = os.WriteFile(filepath.Join(repo, "a.txt"), []byte("hello\n"), 0o644)
	if code := runCLI([]string{"snapshot", "--repo", repo, "--cow-backend", "cas"}); code != 0 {
		t.Fatalf("snapshot exit=%d", code)
	}
	_ = os.WriteFile(filepath.Join(repo, "a.txt"), []byte("hello world\n"), 0o644)

	csvFile := filepath.Join(t.TempDir(), "bill.csv")
	_ = os.WriteFile(csvFile, []byte("model,input_tokens,output_tokens,billed_usd\ngpt-4o,1000,200,0.01\n"), 0o600)

	cases := []struct {
		schema string
		args   []string
	}{
		{"spend.json", []string{"spend", "--today", "--json"}},
		{"audit.json", []string{"audit", "--input", csvFile, "--format", "json"}},
		{"history.json", []string{"history", "--repo", repo, "--json"}},
		{"diff.json", []string{"diff", "--repo", repo, "--json"}},
		{"gc.json", []string{"gc", "--json"}},
		{"doctor.json", []string{"doctor", "--json"}},
		{"db_status.json", []string{"db", "status", "--json"}},
		{"sync_payload.json", []string{"sync", "--dry-run", "--org", "acme", "--member", "m1"}},
	}

	for _, tc := range cases {
		code, out := captureStdout(t, func() int { return runCLI(tc.args) })
		if code != 0 {
			t.Fatalf("%v exit=%d, want 0 (out=%s)", tc.args, code, out)
		}
		validateAgainstSchema(t, filepath.Join(schemasDir, tc.schema), []byte(out))
	}

	// Verify JSONL diagnostics record against diagnostics_jsonl.json
	logger, err := diagnostics.Open(filepath.Join(home, "logs", "sessions"), "s_contract")
	if err != nil {
		t.Fatal(err)
	}
	logger.Log("session_start", "info", "wrapper", "hello sk-proj-SECRET1234567890ABCDEF", map[string]any{"k": "v"})
	_ = logger.Close()
	jsonl, err := os.ReadFile(filepath.Join(home, "logs", "sessions", "s_contract.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	firstLine := bytes.Split(bytes.TrimSpace(jsonl), []byte("\n"))[0]
	validateAgainstSchema(t, filepath.Join(schemasDir, "diagnostics_jsonl.json"), firstLine)
	if strings.Contains(string(firstLine), "SECRET1234567890") {
		t.Fatalf("diagnostics JSONL leaked secret: %s", firstLine)
	}
}

func TestFrozenContractProxy429HeadersAndExit42And43(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	tbl, err := pricing.LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	logger, err := diagnostics.Open(dir, "s_c429")
	if err != nil {
		t.Fatal(err)
	}
	defer logger.Close()
	_ = st.CreateSession(store.Session{
		ID: "s_c429", RepoHash: "rh", RepoPath: dir, CommandName: "t",
		MaxPromptND: 1000, MaxSessionND: 1000, MaxDayND: 1000, BreakerState: "ok",
	})
	var trippedCode atomic.Int32
	rt := router.New(router.Config{
		Enabled: router.BoolPtr(true),
		Rules:   []router.Rule{{Scope: "session", AtRatio: 0.50, Provider: "anthropic", From: "claude-opus-4-6", To: "claude-sonnet-4-6"}},
	})
	brk := breaker.New(breaker.Options{
		SessionID: "s_c429", Store: st, Pricing: tbl, Router: rt, Logger: logger,
		MaxPromptND: 1000, MaxSessionND: 1000, MaxDayND: 1000, WarnRatio: 0.50,
		LoopDetect: true, LoopRepeatThreshold: 3, LoopRepeatWindow: time.Minute,
		DefaultMaxOutputTokens: 1000,
		OnTrip:                 func(_ string, code int, _ string) { trippedCode.Store(int32(code)) },
	})
	srv, err := proxy.New(proxy.Options{
		Host: "127.0.0.1", Port: 0, SessionID: "s_c429", Store: st, Pricing: tbl, Breaker: brk, Logger: logger,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(context.Background())

	schemaPath := filepath.Join("..", "..", "schemas", "proxy_429.json")
	for _, tc := range []struct {
		path string
		body string
		want string
	}{
		{"/openai/v1/chat/completions", `{"model":"gpt-4o","max_tokens":5000,"messages":[{"role":"user","content":"hi"}]}`, "aguard_budget_exceeded"},
		{"/anthropic/v1/messages", `{"model":"claude-opus-4-6","max_tokens":5000,"messages":[{"role":"user","content":"hi"}]}`, "aguard_budget_exceeded"},
		{"/gemini/v1beta/models/gemini-2.5-pro:generateContent", `{"contents":[]}`, "RESOURCE_EXHAUSTED"},
	} {
		req, _ := http.NewRequest(http.MethodPost, srv.BaseURL()+tc.path, bytes.NewBufferString(tc.body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		rb, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("%s: status=%d, want 429 (body=%s)", tc.path, resp.StatusCode, rb)
		}
		if resp.Header.Get("Retry-After") != "3600" || resp.Header.Get("X-Aguard-Reason") == "" || resp.Header.Get("X-Aguard-Session-Id") != "s_c429" {
			t.Fatalf("%s: missing frozen headers: %+v", tc.path, resp.Header)
		}
		if !strings.Contains(string(rb), tc.want) {
			t.Fatalf("%s: body missing %q: %s", tc.path, tc.want, rb)
		}
		validateAgainstSchema(t, schemaPath, rb)
	}
	deadline := time.Now().Add(2 * time.Second)
	for trippedCode.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := trippedCode.Load(); got != 42 {
		t.Fatalf("expected breaker trip code 42, got %d", got)
	}

	// Verify routed headers (X-Aguard-Routed-From/To/Reason) + exit 43 loop detector.
	mockUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"claude-sonnet-4-6","usage":{"input_tokens":1,"output_tokens":1}}`))
	}))
	defer mockUp.Close()
	_ = st.CreateSession(store.Session{
		ID: "s_loop", RepoHash: "rh", RepoPath: dir, CommandName: "t",
		MaxPromptND: 1e10, MaxSessionND: 1e10, MaxDayND: 1e10, BreakerState: "ok",
	})
	_, _ = st.ReserveCall(store.ReserveParams{
		CallID: "c_rseed", SessionID: "s_loop", DayBucket: brk.DayBucket(time.Now().UTC()),
		TS: time.Now().UTC().Format(time.RFC3339Nano), Provider: "anthropic", Model: "claude-opus-4-6",
		EndpointPath: "/v1/messages", RequestSHA256: "seed", EstCostND: 6e9,
		MaxPromptND: 1e11, MaxSessionND: 1e11, MaxDayND: 1e11, PricingSource: "table", PricingVersion: tbl.Version,
	})
	_, _, _, _ = st.ReconcileCall(store.ReconcileParams{
		CallID: "c_rseed", SessionID: "s_loop", Model: "claude-opus-4-6", HTTPStatus: 200,
		CostND: 6e9, UsageSource: "exact", PricingSource: "table", PricingVersion: tbl.Version,
	})
	var loopCode atomic.Int32
	brk2 := breaker.New(breaker.Options{
		SessionID: "s_loop", Store: st, Pricing: tbl, Router: rt, Logger: logger,
		MaxPromptND: 1e10, MaxSessionND: 1e10, MaxDayND: 1e10, WarnRatio: 0.50,
		LoopDetect: true, LoopRepeatThreshold: 2, LoopRepeatWindow: time.Minute,
		DefaultMaxOutputTokens: 100,
		OnTrip:                 func(_ string, code int, _ string) { loopCode.Store(int32(code)) },
	})
	srv2, err := proxy.New(proxy.Options{
		Host: "127.0.0.1", Port: 0, SessionID: "s_loop", Store: st, Pricing: tbl, Breaker: brk2, Logger: logger,
		AnthropicUpstream: mockUp.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv2.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv2.Close(context.Background())

	postLoop := func() *http.Response {
		req, _ := http.NewRequest(http.MethodPost, srv2.BaseURL()+"/anthropic/v1/messages", bytes.NewBufferString(`{"model":"claude-opus-4-6","max_tokens":10,"messages":[{"role":"user","content":"same"}]}`))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp
	}
	r1 := postLoop()
	if r1.Header.Get("X-Aguard-Routed-From") != "claude-opus-4-6" || r1.Header.Get("X-Aguard-Routed-To") != "claude-sonnet-4-6" || r1.Header.Get("X-Aguard-Routed-Reason") == "" {
		t.Fatalf("missing X-Aguard-Routed-* headers: %+v", r1.Header)
	}
	r2 := postLoop()
	loopDeadline := time.Now().Add(2 * time.Second)
	for loopCode.Load() == 0 && time.Now().Before(loopDeadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if r2.StatusCode != http.StatusTooManyRequests || loopCode.Load() != 43 {
		t.Fatalf("expected loop trip 429/43, got status=%d tripCode=%d", r2.StatusCode, loopCode.Load())
	}
}

func TestHarnessDetectContractSchema(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("AGUARD_HOME", filepath.Join(home, ".aguard"))

	code, stdout := captureStdout(t, func() int {
		return runCLI([]string{"harness", "detect", "--json"})
	})
	if code != 0 {
		t.Fatalf("harness detect --json exited %d: stdout=%s", code, stdout)
	}
	schemaPath := filepath.Join("..", "..", "schemas", "harness_detect.json")
	validateAgainstSchema(t, schemaPath, []byte(stdout))
}

func TestHarnessConfigureTrailingFlagsDryRun(t *testing.T) {
	home := t.TempDir()
	rcPath := filepath.Join(home, ".zshrc")
	orig := "export FOO=1\n"
	if err := os.WriteFile(rcPath, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("AGUARD_HOME", filepath.Join(home, ".aguard"))

	code, stdout := captureStdout(t, func() int {
		return runCLI([]string{"harness", "configure", "antigravity-cli", "--dry-run", "--json"})
	})
	if code != 0 {
		t.Fatalf("configure with trailing flags exited %d: %s", code, stdout)
	}
	var rep map[string]any
	if err := json.Unmarshal([]byte(stdout), &rep); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, stdout)
	}
	if rep["dry_run"] != true {
		t.Fatalf("dry_run = %v, want true", rep["dry_run"])
	}
	got, _ := os.ReadFile(rcPath)
	if string(got) != orig {
		t.Fatalf("dry-run mutated ~/.zshrc: %q", string(got))
	}
}

func TestDiffAndUndoTrailingFlags(t *testing.T) {
	home := filepath.Join(t.TempDir(), "aguard-home")
	repo := t.TempDir()
	t.Setenv("AGUARD_HOME", home)

	target := filepath.Join(repo, "note.txt")
	if err := os.WriteFile(target, []byte("before\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := runCLI([]string{"snapshot", "--repo", repo, "--cow-backend", "cas", "--label", "trail"}); code != 0 {
		t.Fatalf("snapshot exit=%d", code)
	}
	code, histOut := captureStdout(t, func() int {
		return runCLI([]string{"history", "--repo", repo, "--limit", "1", "--json"})
	})
	if code != 0 {
		t.Fatalf("history exit=%d: %s", code, histOut)
	}
	var hist struct {
		Snapshots []struct {
			ID string `json:"ID"`
		} `json:"snapshots"`
	}
	if err := json.Unmarshal([]byte(histOut), &hist); err != nil || len(hist.Snapshots) == 0 {
		t.Fatalf("failed to parse snapshot ID: %v (%s)", err, histOut)
	}
	snapID := hist.Snapshots[0].ID

	if err := os.WriteFile(target, []byte("after\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	diffCode, diffOut := captureStdout(t, func() int {
		return runCLI([]string{"diff", snapID, "--repo", repo, "--json"})
	})
	if diffCode != 0 {
		t.Fatalf("diff with trailing flags exit=%d: %s", diffCode, diffOut)
	}
	validateAgainstSchema(t, filepath.Join("..", "..", "schemas", "diff.json"), []byte(diffOut))
	if !strings.Contains(diffOut, "after") {
		t.Fatalf("diff output missing modified text: %s", diffOut)
	}

	undoCode, undoOut := captureStdout(t, func() int {
		return runCLI([]string{"undo", snapID, "--dry-run", "--yes", "--repo", repo, "--json"})
	})
	if undoCode != 0 {
		t.Fatalf("undo with trailing flags exit=%d: %s", undoCode, undoOut)
	}
	var undoRep map[string]any
	if err := json.Unmarshal([]byte(undoOut), &undoRep); err != nil {
		t.Fatalf("invalid undo JSON: %v\n%s", err, undoOut)
	}
	if undoRep["dry_run"] != true {
		t.Fatalf("expected dry_run=true, got %v", undoRep["dry_run"])
	}
	afterDisk, _ := os.ReadFile(target)
	if string(afterDisk) != "after\n" {
		t.Fatalf("dry-run undo modified file on disk: %q", string(afterDisk))
	}
}
