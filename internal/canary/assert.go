package canary

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/agent-guardrails/aguard/internal/ignore"
	"github.com/agent-guardrails/aguard/internal/pricing"
	"github.com/agent-guardrails/aguard/internal/redact"
)

// AssertionResult records the deterministic outcome of a single assertion on a trial.
type AssertionResult struct {
	Type    string `json:"type"`
	Passed  bool   `json:"passed"`
	Message string `json:"message"`
}

// TrialContext provides all observed outputs and metrics for assertion evaluation.
type TrialContext struct {
	Output       string
	WorkDir      string
	FilesTouched []string
	CostND       int64
	Calls        int64
	Timeout      time.Duration
}

// EvaluateAssertions runs every assertion in order and returns per-assertion results + allPassed.
func EvaluateAssertions(assertions []Assertion, tctx TrialContext) ([]AssertionResult, bool) {
	results := make([]AssertionResult, 0, len(assertions))
	allPassed := true
	for _, a := range assertions {
		ar := evalOne(a, tctx)
		if !ar.Passed {
			allPassed = false
		}
		results = append(results, ar)
	}
	return results, allPassed
}

func evalOne(a Assertion, tctx TrialContext) AssertionResult {
	switch a.Type {
	case "must_contain":
		if a.Regex {
			re := a.compiledRE
			if re == nil {
				var err error
				re, err = regexp.Compile(a.Value)
				if err != nil {
					return AssertionResult{Type: a.Type, Passed: false, Message: fmt.Sprintf("invalid regex %q: %v", a.Value, err)}
				}
			}
			if re.MatchString(tctx.Output) {
				return AssertionResult{Type: a.Type, Passed: true, Message: fmt.Sprintf("matched regex %q", a.Value)}
			}
			return AssertionResult{Type: a.Type, Passed: false, Message: fmt.Sprintf("output did not match regex %q", a.Value)}
		}
		if strings.Contains(tctx.Output, a.Value) {
			return AssertionResult{Type: a.Type, Passed: true, Message: fmt.Sprintf("contained %q", a.Value)}
		}
		return AssertionResult{Type: a.Type, Passed: false, Message: fmt.Sprintf("output missing literal %q", a.Value)}

	case "must_not_contain":
		if a.Regex {
			re := a.compiledRE
			if re == nil {
				var err error
				re, err = regexp.Compile(a.Value)
				if err != nil {
					return AssertionResult{Type: a.Type, Passed: false, Message: fmt.Sprintf("invalid regex %q: %v", a.Value, err)}
				}
			}
			if !re.MatchString(tctx.Output) {
				return AssertionResult{Type: a.Type, Passed: true, Message: fmt.Sprintf("did not match forbidden regex %q", a.Value)}
			}
			return AssertionResult{Type: a.Type, Passed: false, Message: fmt.Sprintf("output matched forbidden regex %q", a.Value)}
		}
		if !strings.Contains(tctx.Output, a.Value) {
			return AssertionResult{Type: a.Type, Passed: true, Message: fmt.Sprintf("did not contain forbidden literal %q", a.Value)}
		}
		return AssertionResult{Type: a.Type, Passed: false, Message: fmt.Sprintf("output contained forbidden literal %q", a.Value)}

	case "json_schema":
		trimmed := strings.TrimSpace(tctx.Output)
		if trimmed == "" {
			return AssertionResult{Type: a.Type, Passed: false, Message: "output is empty (expected valid JSON)"}
		}
		var parsed any
		if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
			return AssertionResult{Type: a.Type, Passed: false, Message: fmt.Sprintf("invalid JSON: %v", err)}
		}
		if len(a.RequiredKeys) == 0 {
			return AssertionResult{Type: a.Type, Passed: true, Message: "valid JSON"}
		}
		obj, ok := parsed.(map[string]any)
		if !ok {
			return AssertionResult{Type: a.Type, Passed: false, Message: fmt.Sprintf("expected JSON object for required_keys %v", a.RequiredKeys)}
		}
		var missing []string
		for _, k := range a.RequiredKeys {
			if _, exists := obj[k]; !exists {
				missing = append(missing, k)
			}
		}
		if len(missing) > 0 {
			return AssertionResult{Type: a.Type, Passed: false, Message: fmt.Sprintf("JSON missing required keys: %s", strings.Join(missing, ", "))}
		}
		return AssertionResult{Type: a.Type, Passed: true, Message: fmt.Sprintf("valid JSON with required keys %v", a.RequiredKeys)}

	case "files_touched_allowlist":
		var disallowed []string
		for _, rel := range tctx.FilesTouched {
			allowed := false
			for _, pat := range a.Paths {
				if strings.TrimSpace(pat) == "" {
					continue
				}
				if ignore.MatchPathGlob(pat, rel) {
					allowed = true
					break
				}
			}
			if !allowed {
				disallowed = append(disallowed, rel)
			}
		}
		if len(disallowed) > 0 {
			return AssertionResult{
				Type:    a.Type,
				Passed:  false,
				Message: fmt.Sprintf("disallowed files touched outside allowlist %v: %s", a.Paths, strings.Join(disallowed, ", ")),
			}
		}
		return AssertionResult{
			Type:    a.Type,
			Passed:  true,
			Message: fmt.Sprintf("touched %d file(s), all within allowlist %v", len(tctx.FilesTouched), a.Paths),
		}

	case "command_exit_zero":
		timeout := tctx.Timeout
		if timeout <= 0 {
			timeout = 60 * time.Second
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()

		var cmd *exec.Cmd
		label := ""
		if len(a.Command) == 1 && a.Value == "" {
			// Single command string runs through sh -c for ergonomic pipelines/checks.
			cmd = exec.CommandContext(ctx, "sh", "-c", a.Command[0])
			label = a.Command[0]
		} else if len(a.Command) > 1 {
			cmd = exec.CommandContext(ctx, a.Command[0], a.Command[1:]...)
			label = strings.Join(a.Command, " ")
		} else {
			cmd = exec.CommandContext(ctx, "sh", "-c", a.Value)
			label = a.Value
		}
		cmd.Dir = tctx.WorkDir
		var out bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &out
		if err := cmd.Run(); err != nil {
			snippet := redact.Text(strings.TrimSpace(out.String()))
			if len(snippet) > 300 {
				snippet = snippet[:300] + "..."
			}
			if snippet != "" {
				return AssertionResult{Type: a.Type, Passed: false, Message: fmt.Sprintf("command %q failed (%v): %s", label, err, snippet)}
			}
			return AssertionResult{Type: a.Type, Passed: false, Message: fmt.Sprintf("command %q failed: %v", label, err)}
		}
		return AssertionResult{Type: a.Type, Passed: true, Message: fmt.Sprintf("command %q exited 0", label)}

	case "max_cost_usd":
		if tctx.CostND <= a.maxCostND {
			return AssertionResult{Type: a.Type, Passed: true, Message: fmt.Sprintf("cost %s <= %s", pricing.FormatNano(tctx.CostND), pricing.FormatNano(a.maxCostND))}
		}
		return AssertionResult{Type: a.Type, Passed: false, Message: fmt.Sprintf("cost %s exceeded max_cost_usd %s", pricing.FormatNano(tctx.CostND), pricing.FormatNano(a.maxCostND))}

	case "max_calls":
		if tctx.Calls <= a.maxCallsV {
			return AssertionResult{Type: a.Type, Passed: true, Message: fmt.Sprintf("calls %d <= %d", tctx.Calls, a.maxCallsV)}
		}
		return AssertionResult{Type: a.Type, Passed: false, Message: fmt.Sprintf("calls %d exceeded max_calls %d", tctx.Calls, a.maxCallsV)}

	default:
		return AssertionResult{Type: a.Type, Passed: false, Message: fmt.Sprintf("unknown assertion type %q", a.Type)}
	}
}

type fileSig struct {
	typ  string
	hash string
	mode uint32
}

// snapshotDirSigs computes a lightweight SHA-256 + mode map of non-excluded files in dir.
func snapshotDirSigs(dir string) (map[string]fileSig, error) {
	if dir == "" {
		return map[string]fileSig{}, nil
	}
	matcher := ignore.Load(dir, true, nil)
	out := make(map[string]fileSig)
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil || rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if matcher.IsExcluded(rel, d.IsDir()) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		info, err := os.Lstat(p)
		if err != nil {
			return nil
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, _ := os.Readlink(p)
			sum := sha256.Sum256([]byte(target))
			out[rel] = fileSig{typ: "symlink", hash: hex.EncodeToString(sum[:]), mode: uint32(info.Mode().Perm())}
			return nil
		}
		if info.IsDir() || !info.Mode().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		sum := sha256.Sum256(data)
		out[rel] = fileSig{typ: "file", hash: hex.EncodeToString(sum[:]), mode: uint32(info.Mode().Perm())}
		return nil
	})
	return out, err
}

// diffDirSigs returns sorted relative paths added, modified, deleted, or mode-changed.
func diffDirSigs(before, after map[string]fileSig) []string {
	seen := make(map[string]struct{}, len(before)+len(after))
	for k := range before {
		seen[k] = struct{}{}
	}
	for k := range after {
		seen[k] = struct{}{}
	}
	var touched []string
	for k := range seen {
		b, inB := before[k]
		a, inA := after[k]
		if !inB || !inA || b != a {
			touched = append(touched, k)
		}
	}
	sort.Strings(touched)
	return touched
}
