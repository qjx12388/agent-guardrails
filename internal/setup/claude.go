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

// SetupClaudeCode idempotently installs or removes the aguard pre-turn UserPromptSubmit hook
// in ~/.claude/settings.json (--scope user) or <repo>/.claude/settings.json (--scope project).
func SetupClaudeCode(opts Options) (*Result, error) {
	scope := strings.ToLower(strings.TrimSpace(opts.Scope))
	if scope == "" {
		scope = "user"
	}
	var targetPath string
	switch scope {
	case "user":
		home, err := resolveHomeDir(opts.HomeDir)
		if err != nil {
			return nil, err
		}
		targetPath = filepath.Join(home, ".claude", "settings.json")
	case "project":
		if opts.RepoRoot == "" {
			return nil, fmt.Errorf("repo root required for --scope project")
		}
		targetPath = filepath.Join(opts.RepoRoot, ".claude", "settings.json")
	default:
		return nil, fmt.Errorf("invalid --scope %q (expected user or project)", opts.Scope)
	}

	res := &Result{
		Tool:   "claude-code",
		Files:  []string{targetPath},
		DryRun: opts.DryRun,
	}

	raw, err := os.ReadFile(targetPath)
	fileExists := err == nil
	if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("read %s: %w", targetPath, err)
	}

	root := make(map[string]any)
	if fileExists && len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &root); err != nil {
			return nil, fmt.Errorf("parse existing %s (refusing to overwrite invalid JSON): %w", targetPath, err)
		}
	}

	if opts.Uninstall {
		if !fileExists {
			res.Action = "not_found"
			return res, nil
		}
		changed := removeClaudeHook(root)
		if !changed {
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
		bak, err := backupOnce(targetPath)
		if err != nil {
			return nil, err
		}
		res.Backup = bak
		if err := config.WriteAtomic(targetPath, out, targetPerm(targetPath)); err != nil {
			return nil, fmt.Errorf("write %s: %w", targetPath, err)
		}
		return res, nil
	}

	if hasClaudeHook(root) {
		res.Action = "already_installed"
		res.Notes = append(res.Notes, "pre-turn UserPromptSubmit hook already registered")
		return res, nil
	}

	addClaudeHook(root)
	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return nil, err
	}
	out = append(out, '\n')
	res.Action = "installed"
	res.Diff = redact.Text(string(out))
	res.Notes = append(res.Notes, fmt.Sprintf("registered UserPromptSubmit hook: %s", PreTurnCommand))
	if opts.DryRun {
		return res, nil
	}

	if fileExists {
		bak, err := backupOnce(targetPath)
		if err != nil {
			return nil, err
		}
		res.Backup = bak
	}
	perm := targetPerm(targetPath)
	if !fileExists {
		perm = 0o600
	}
	if err := config.WriteAtomic(targetPath, out, perm); err != nil {
		return nil, fmt.Errorf("write %s: %w", targetPath, err)
	}
	return res, nil
}

func isAguardHookObj(m map[string]any) bool {
	t, _ := m["type"].(string)
	c, _ := m["command"].(string)
	return t == "command" && c == PreTurnCommand
}

func hasClaudeHook(root map[string]any) bool {
	hooksMap, ok := root["hooks"].(map[string]any)
	if !ok {
		return false
	}
	ups, ok := hooksMap["UserPromptSubmit"].([]any)
	if !ok {
		return false
	}
	for _, entry := range ups {
		em, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		inner, ok := em["hooks"].([]any)
		if !ok {
			continue
		}
		for _, h := range inner {
			if hm, ok := h.(map[string]any); ok && isAguardHookObj(hm) {
				return true
			}
		}
	}
	return false
}

func addClaudeHook(root map[string]any) {
	hooksMap, ok := root["hooks"].(map[string]any)
	if !ok || hooksMap == nil {
		hooksMap = make(map[string]any)
		root["hooks"] = hooksMap
	}
	var ups []any
	if existing, ok := hooksMap["UserPromptSubmit"].([]any); ok {
		ups = existing
	}
	ups = append(ups, map[string]any{
		"matcher": "",
		"hooks": []any{
			map[string]any{
				"type":    "command",
				"command": PreTurnCommand,
			},
		},
	})
	hooksMap["UserPromptSubmit"] = ups
}

func removeClaudeHook(root map[string]any) bool {
	hooksMap, ok := root["hooks"].(map[string]any)
	if !ok {
		return false
	}
	ups, ok := hooksMap["UserPromptSubmit"].([]any)
	if !ok {
		return false
	}
	removed := false
	newUPS := make([]any, 0, len(ups))
	for _, entry := range ups {
		em, ok := entry.(map[string]any)
		if !ok {
			newUPS = append(newUPS, entry)
			continue
		}
		inner, ok := em["hooks"].([]any)
		if !ok {
			newUPS = append(newUPS, entry)
			continue
		}
		newInner := make([]any, 0, len(inner))
		for _, h := range inner {
			if hm, ok := h.(map[string]any); ok && isAguardHookObj(hm) {
				removed = true
				continue
			}
			newInner = append(newInner, h)
		}
		if len(newInner) == 0 && len(inner) > 0 {
			// Wrapper entry only held aguard's hook; drop it cleanly.
			continue
		}
		em["hooks"] = newInner
		newUPS = append(newUPS, em)
	}
	if !removed {
		return false
	}
	if len(newUPS) == 0 {
		delete(hooksMap, "UserPromptSubmit")
	} else {
		hooksMap["UserPromptSubmit"] = newUPS
	}
	if len(hooksMap) == 0 {
		delete(root, "hooks")
	}
	return true
}
