package setup

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/agent-guardrails/aguard/internal/config"
	"github.com/agent-guardrails/aguard/internal/redact"
)

const cursorTaskLabel = "aguard: pre-turn snapshot"

// SetupCursor prints loopback BYOK proxy configuration URLs and optionally installs
// or uninstalls the "aguard: pre-turn snapshot" task in <repo>/.vscode/tasks.json.
func SetupCursor(opts Options) (*Result, error) {
	port := opts.Port
	if port <= 0 {
		port = config.DefaultProxyPort
	}
	if port > 65535 {
		return nil, fmt.Errorf("invalid --port %d (must be 1..65535)", port)
	}

	res := &Result{
		Tool:   "cursor",
		Action: "printed",
		DryRun: opts.DryRun,
		Notes: []string{
			fmt.Sprintf("start proxy: aguard proxy start --port %d", port),
			fmt.Sprintf("OpenAI Base URL override:    http://127.0.0.1:%d/openai/v1", port),
			fmt.Sprintf("Anthropic Base URL override: http://127.0.0.1:%d/anthropic", port),
			"Reminder: bundled Cursor Pro credits bypass *_BASE_URL overrides; use `aguard audit --input billing.csv` for receipt reconciliation.",
		},
	}

	if !opts.WithTask && !opts.Uninstall {
		return res, nil
	}
	if opts.RepoRoot == "" {
		return nil, fmt.Errorf("repo root required for .vscode/tasks.json")
	}

	tasksPath := filepath.Join(opts.RepoRoot, ".vscode", "tasks.json")
	raw, err := os.ReadFile(tasksPath)
	fileExists := err == nil
	if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("read %s: %w", tasksPath, err)
	}
	if !opts.WithTask && opts.Uninstall && !fileExists {
		res.Action = "not_found"
		return res, nil
	}

	root := map[string]any{"version": "2.0.0"}
	if fileExists && len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &root); err != nil {
			return nil, fmt.Errorf("parse existing %s (refusing to overwrite invalid JSON): %w", tasksPath, err)
		}
	}

	res.Files = []string{tasksPath}
	if opts.Uninstall {
		if !removeCursorTask(root) {
			res.Action = "not_found"
			return res, nil
		}
		out, err := json.MarshalIndent(root, "", "  ")
		if err != nil {
			return nil, err
		}
		out = append(out, '\n')
		res.Action = "uninstalled"
		res.Diff = redact.Text(string(out))
		if opts.DryRun {
			return res, nil
		}
		bak, err := backupOnce(tasksPath)
		if err != nil {
			return nil, err
		}
		res.Backup = bak
		if err := config.WriteAtomic(tasksPath, out, targetPerm(tasksPath)); err != nil {
			return nil, fmt.Errorf("write %s: %w", tasksPath, err)
		}
		return res, nil
	}

	if hasCursorTask(root) {
		res.Action = "already_installed"
		res.Notes = append(res.Notes, fmt.Sprintf("task %q already present in %s", cursorTaskLabel, tasksPath))
		return res, nil
	}

	addCursorTask(root)
	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return nil, err
	}
	out = append(out, '\n')
	res.Action = "installed"
	res.Diff = redact.Text(string(out))
	if opts.DryRun {
		return res, nil
	}
	if fileExists {
		bak, err := backupOnce(tasksPath)
		if err != nil {
			return nil, err
		}
		res.Backup = bak
	}
	perm := targetPerm(tasksPath)
	if !fileExists {
		perm = 0o600
	}
	if err := config.WriteAtomic(tasksPath, out, perm); err != nil {
		return nil, fmt.Errorf("write %s: %w", tasksPath, err)
	}
	return res, nil
}

func isAguardCursorTask(m map[string]any) bool {
	label, _ := m["label"].(string)
	cmd, _ := m["command"].(string)
	return label == cursorTaskLabel && cmd == PreTurnCommand
}

func hasCursorTask(root map[string]any) bool {
	tasks, ok := root["tasks"].([]any)
	if !ok {
		return false
	}
	for _, t := range tasks {
		if tm, ok := t.(map[string]any); ok && isAguardCursorTask(tm) {
			return true
		}
	}
	return false
}

func addCursorTask(root map[string]any) {
	if _, ok := root["version"]; !ok {
		root["version"] = "2.0.0"
	}
	var tasks []any
	if existing, ok := root["tasks"].([]any); ok {
		tasks = existing
	}
	tasks = append(tasks, map[string]any{
		"label":          cursorTaskLabel,
		"type":           "shell",
		"command":        PreTurnCommand,
		"problemMatcher": []any{},
	})
	root["tasks"] = tasks
}

func removeCursorTask(root map[string]any) bool {
	tasks, ok := root["tasks"].([]any)
	if !ok {
		return false
	}
	removed := false
	out := make([]any, 0, len(tasks))
	for _, t := range tasks {
		if tm, ok := t.(map[string]any); ok && isAguardCursorTask(tm) {
			removed = true
			continue
		}
		out = append(out, t)
	}
	if !removed {
		return false
	}
	root["tasks"] = out
	return true
}
