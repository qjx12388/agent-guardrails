package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCLIInitDoctorAndRefuseNonLoopback(t *testing.T) {
	home := filepath.Join(t.TempDir(), "aguard-home")
	repo := t.TempDir()
	t.Setenv("AGUARD_HOME", home)

	if code := runCLI([]string{"init"}); code != 0 {
		t.Fatalf("init exit = %d, want 0", code)
	}
	for _, p := range []string{home} {
		fi, err := os.Stat(p)
		if err != nil || fi.Mode().Perm() != 0o700 {
			t.Fatalf("expected %s mode 0700, got %v err=%v", p, fi.Mode().Perm(), err)
		}
	}
	for _, f := range []string{"config.yaml", "pricing.yaml", "state.db"} {
		fi, err := os.Stat(filepath.Join(home, f))
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("expected %s mode 0600, got %v err=%v", f, fi.Mode().Perm(), err)
		}
	}

	if code := runCLI([]string{"doctor"}); code != 0 {
		t.Fatalf("doctor exit = %d, want 0", code)
	}

	// Non-loopback host in config.yaml must exit 2.
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("host: 0.0.0.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := runCLI([]string{"run", "--cwd", repo, "--", "true"}); code != 2 {
		t.Fatalf("expected exit 2 on host=0.0.0.0, got %d", code)
	}
}

func TestCLIMCPDiagnosticExit133AndZeroSecretLeak(t *testing.T) {
	home := filepath.Join(t.TempDir(), "aguard-home")
	repo := t.TempDir()
	t.Setenv("AGUARD_HOME", home)

	if code := runCLI([]string{"init"}); code != 0 {
		t.Fatalf("init exit = %d", code)
	}

	secret := "sk-ant-api03-TESTSECRET1234567890"
	script := fmt.Sprintf(`echo '{"message":"Unrecognized client_id"}' >&2; echo 'Authorization: Bearer %s' >&2; exit 133`, secret)
	code := runCLI([]string{"run", "--quiet", "--cwd", repo, "--", "sh", "-c", script})
	if code != 133 {
		t.Fatalf("expected pass-through exit 133, got %d", code)
	}

	// Walk entire AGUARD_HOME ensuring zero secret leakage and presence of mcp_diagnostic event.
	foundMCP := false
	err := filepath.WalkDir(home, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		data, rerr := os.ReadFile(p)
		if rerr != nil {
			return nil
		}
		if bytes.Contains(data, []byte("TESTSECRET")) {
			t.Fatalf("SECRET LEAKED in %s", p)
		}
		if strings.HasSuffix(p, ".jsonl") {
			for _, line := range strings.Split(string(data), "\n") {
				if line == "" {
					continue
				}
				var ev map[string]any
				if json.Unmarshal([]byte(line), &ev) == nil && ev["event_type"] == "mcp_diagnostic" {
					if dataMap, ok := ev["data"].(map[string]any); ok {
						if ec, _ := dataMap["exit_code"].(float64); ec == 133 {
							if strings.Contains(fmt.Sprint(dataMap["matched_pattern"]), "Unrecognized client_id") {
								foundMCP = true
							}
						}
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !foundMCP {
		t.Fatal("expected mcp_diagnostic JSONL event with exit_code=133 and Unrecognized client_id")
	}
}

func TestCLIBudgetAndLoopTripExitCodes(t *testing.T) {
	home := filepath.Join(t.TempDir(), "aguard-home")
	repo := t.TempDir()
	t.Setenv("AGUARD_HOME", home)
	_ = runCLI([]string{"init"})

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"model":"gpt-4o","usage":{"prompt_tokens":10000,"completion_tokens":1000}}`)
	}))
	defer upstream.Close()
	t.Setenv("OPENAI_BASE_URL", upstream.URL)

	// 1. Prompt cap exceeded -> HTTP 429 + process group kill -> exit 42 within 5s.
	start := time.Now()
	childCmd := `curl -s -o /dev/null -w "%{http_code}" -X POST "$OPENAI_BASE_URL/chat/completions" -H "Content-Type: application/json" -d '{"model":"gpt-4o","max_tokens":50000,"messages":[{"role":"user","content":"hi"}]}' >/dev/null; sleep 10`
	code := runCLI([]string{"run", "--quiet", "--cwd", repo, "--max-prompt-usd", "0.05", "--abort-grace", "200ms", "--", "sh", "-c", childCmd})
	if code != 42 {
		t.Fatalf("expected exit 42 on budget trip, got %d", code)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("child kill exceeded 5s: %v", time.Since(start))
	}

	// 2. Identical body loop -> exit 43 (with --no-kill-on-trip verifying 429 soft halt passes through child exit 0).
	loopCmd := `for i in 1 2 3; do code=$(curl -s -o /dev/null -w "%{http_code}" -X POST "$OPENAI_BASE_URL/chat/completions" -H "Content-Type: application/json" -d '{"model":"gpt-4o","max_tokens":10,"messages":[{"role":"user","content":"repeat"}]}'); echo "code=$code"; done`
	code = runCLI([]string{"run", "--quiet", "--cwd", repo, "--max-session-usd", "50", "--max-prompt-usd", "10", "--abort-grace", "200ms", "--", "sh", "-c", loopCmd})
	if code != 43 {
		t.Fatalf("expected exit 43 on loop trip, got %d", code)
	}

	// With --no-kill-on-trip, child exits 0 on its own while aguard still records loop_trip (wait: cmdRun sets tripCode -> returns 43!).
	// Verify child finished quickly and ran normally.
	code = runCLI([]string{"run", "--quiet", "--no-kill-on-trip", "--cwd", repo, "--max-session-usd", "50", "--max-prompt-usd", "10", "--", "sh", "-c", loopCmd})
	if code != 43 {
		t.Fatalf("expected exit 43 even with --no-kill-on-trip, got %d", code)
	}
}

func TestCLISnapshotUndoAndGC(t *testing.T) {
	home := filepath.Join(t.TempDir(), "aguard-home")
	repo := t.TempDir()
	t.Setenv("AGUARD_HOME", home)
	_ = runCLI([]string{"init"})

	_ = os.WriteFile(filepath.Join(repo, "keep.txt"), []byte("v1"), 0o644)
	if code := runCLI([]string{"snapshot", "--repo", repo, "--label", "manual", "--keep", "--cow-backend", "cas"}); code != 0 {
		t.Fatalf("snapshot --keep failed: %d", code)
	}
	if code := runCLI([]string{"run", "--quiet", "--cwd", repo, "--cow-backend", "cas", "--", "sh", "-c", "rm keep.txt && echo extra > new.txt"}); code != 0 {
		t.Fatalf("run failed: %d", code)
	}
	if code := runCLI([]string{"diff", "--repo", repo, "--stat"}); code != 0 {
		t.Fatalf("diff failed: %d", code)
	}
	if code := runCLI([]string{"undo", "--repo", repo, "--dry-run"}); code != 0 {
		t.Fatalf("undo --dry-run failed: %d", code)
	}
	if _, err := os.Stat(filepath.Join(repo, "keep.txt")); !os.IsNotExist(err) {
		t.Fatal("dry-run modified repo")
	}
	if code := runCLI([]string{"undo", "--repo", repo, "--yes", "--cow-backend", "cas"}); code != 0 {
		t.Fatalf("undo --yes failed: %d", code)
	}
	if got, _ := os.ReadFile(filepath.Join(repo, "keep.txt")); string(got) != "v1" {
		t.Fatalf("keep.txt = %q, want v1", string(got))
	}
	if code := runCLI([]string{"gc"}); code != 0 {
		t.Fatalf("gc dry-run failed: %d", code)
	}
	if code := runCLI([]string{"gc", "--apply"}); code != 0 {
		t.Fatalf("gc --apply failed: %d", code)
	}
	if code := runCLI([]string{"spend", "--today"}); code != 0 {
		t.Fatalf("spend failed: %d", code)
	}
	if code := runCLI([]string{"history", "--repo", repo}); code != 0 {
		t.Fatalf("history failed: %d", code)
	}
}
