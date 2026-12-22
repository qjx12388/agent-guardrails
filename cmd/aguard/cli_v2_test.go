package main

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func captureStdout(t *testing.T, fn func() int) (int, string) {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	code := fn()
	_ = w.Close()
	os.Stdout = old
	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	_ = r.Close()
	return code, buf.String()
}

func TestCLICanaryRunDiffList(t *testing.T) {
	home := filepath.Join(t.TempDir(), "aguard-home")
	work := t.TempDir()
	t.Setenv("AGUARD_HOME", home)
	_ = runCLI([]string{"init"})

	var failSecond atomic.Bool
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		text := `{"status":"ok","summary":"fine"}`
		if failSecond.Load() {
			text = `{"status":"bad"}`
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":   "gpt-4o",
			"choices": []map[string]any{{"message": map[string]any{"content": text}}},
			"usage":   map[string]any{"prompt_tokens": 50, "completion_tokens": 10},
		})
	}))
	defer mock.Close()
	t.Setenv("OPENAI_BASE_URL", mock.URL)

	suiteFile := filepath.Join(work, "aguard-canary.yaml")
	_ = os.WriteFile(suiteFile, []byte(`
name: "cli-canary"
model: "gpt-4o"
budget_max_usd: "1.00"
cases:
  - id: "schema-ok"
    exec_mode: "api"
    prompt: "return json"
    max_tokens: 64
    assert:
      - type: "json_schema"
        required_keys: ["status", "summary"]
`), 0o644)

	code1, out1 := captureStdout(t, func() int {
		return runCLI([]string{"canary", "run", "-f", suiteFile, "--format", "json", "--quiet"})
	})
	if code1 != 0 {
		t.Fatalf("canary run1 exit=%d out=%s", code1, out1)
	}
	var rep1 struct {
		Run struct {
			ID string `json:"id"`
		} `json:"run"`
	}
	if err := json.Unmarshal([]byte(out1), &rep1); err != nil || rep1.Run.ID == "" {
		t.Fatalf("invalid run1 json: %v\n%s", err, out1)
	}

	// Verify JUnit output.
	codeJ, outJ := captureStdout(t, func() int {
		return runCLI([]string{"canary", "run", "-f", suiteFile, "--format", "junit", "--quiet"})
	})
	if codeJ != 0 {
		t.Fatalf("canary junit exit=%d", codeJ)
	}
	var js struct {
		Tests int `xml:"tests,attr"`
	}
	if err := xml.Unmarshal([]byte(outJ), &js); err != nil || js.Tests != 1 {
		t.Fatalf("invalid junit xml: %v\n%s", err, outJ)
	}

	// Run failing regression.
	failSecond.Store(true)
	code2, out2 := captureStdout(t, func() int {
		return runCLI([]string{"canary", "run", "-f", suiteFile, "--format", "json", "--quiet"})
	})
	if code2 != 1 {
		t.Fatalf("expected canary run2 exit=1, got %d", code2)
	}
	var rep2 struct {
		Run struct {
			ID string `json:"id"`
		} `json:"run"`
	}
	if err := json.Unmarshal([]byte(out2), &rep2); err != nil {
		t.Fatalf("invalid run2 json: %v", err)
	}

	// Diff flags regression and exits 1.
	codeD, outD := captureStdout(t, func() int {
		return runCLI([]string{"canary", "diff", rep1.Run.ID, rep2.Run.ID, "--format", "json"})
	})
	if codeD != 1 || !strings.Contains(outD, `"regression"`) {
		t.Fatalf("canary diff exit=%d out=%s", codeD, outD)
	}

	codeL, outL := captureStdout(t, func() int {
		return runCLI([]string{"canary", "list", "--json"})
	})
	if codeL != 0 || !strings.Contains(outL, rep1.Run.ID) {
		t.Fatalf("canary list exit=%d out=%s", codeL, outL)
	}
}

func TestCLIPricingAndHooks(t *testing.T) {
	home := filepath.Join(t.TempDir(), "aguard-home")
	t.Setenv("AGUARD_HOME", home)
	_ = runCLI([]string{"init"})

	code, out := captureStdout(t, func() int {
		return runCLI([]string{"pricing", "show", "--json"})
	})
	if code != 0 || !strings.Contains(out, "gpt-4o") {
		t.Fatalf("pricing show exit=%d out=%s", code, out)
	}

	// Reject non-HTTPS URL with exit 2.
	if c := runCLI([]string{"pricing", "update", "--url", "http://example.com/p.yaml"}); c != 2 {
		t.Fatalf("expected exit 2 for http:// pricing URL, got %d", c)
	}

	// Update via local file.
	custom := filepath.Join(t.TempDir(), "custom-pricing.yaml")
	_ = os.WriteFile(custom, []byte("schema_version: \"1\"\nversion: \"2026-12-22\"\neffective_date: \"2026-12-22\"\nmodels:\n  gpt-4o:\n    provider: openai\n    input_per_1m: \"1.99\"\n    output_per_1m: \"7.99\"\n"), 0o600)
	if c := runCLI([]string{"pricing", "update", "--file", custom}); c != 0 {
		t.Fatalf("pricing update --file exit=%d", c)
	}
	code2, out2 := captureStdout(t, func() int {
		return runCLI([]string{"pricing", "show", "--json"})
	})
	if code2 != 0 || !strings.Contains(out2, `"2026-12-22"`) || !strings.Contains(out2, `"$1.99"`) {
		t.Fatalf("updated pricing not reflected: exit=%d out=%s", code2, out2)
	}

	// Subsequent openRuntime() must preserve original --file provenance in pricing_versions.
	env, rc := openRuntime("")
	if rc != 0 {
		t.Fatalf("openRuntime failed: %d", rc)
	}
	versions, err := env.store.ListPricingVersions()
	_ = env.store.Close()
	if err != nil {
		t.Fatal(err)
	}
	foundSrc := false
	for _, pv := range versions {
		if pv.Version == "2026-12-22" && pv.SourcePath == custom {
			foundSrc = true
		}
	}
	if !foundSrc {
		t.Fatalf("expected pricing_versions to preserve source_path=%q, got %+v", custom, versions)
	}

	// hooks print.
	for _, tool := range []string{"claude-code", "codex", "cursor"} {
		hc, hout := captureStdout(t, func() int {
			return runCLI([]string{"hooks", "print", "--tool", tool})
		})
		if hc != 0 || !strings.Contains(hout, "aguard snapshot --label pre-turn") {
			t.Fatalf("hooks print --tool %s failed: exit=%d out=%s", tool, hc, hout)
		}
	}
	if hc := runCLI([]string{"hooks", "print", "--tool", "unknown-ide"}); hc != 2 {
		t.Fatalf("expected exit 2 for unknown hook tool, got %d", hc)
	}
}
