package setup

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/agent-guardrails/aguard/internal/config"
)

const (
	// PreTurnCommand is the exact hook command owned and matched by `aguard setup`.
	PreTurnCommand = "aguard snapshot --label pre-turn"
	// BackupSuffix is appended to modified config files before their first edit.
	BackupSuffix = ".aguard.bak"
)

// Options configures `aguard setup <tool>`.
type Options struct {
	Scope         string // claude-code: user|project
	Shell         string // codex: zsh|bash
	Port          int    // cursor: loopback proxy port (default 18080)
	WithTask      bool   // cursor: write/remove .vscode/tasks.json entry
	DryRun        bool
	Uninstall     bool
	RepoRoot      string
	HomeDir       string // OS user home directory (default os.UserHomeDir())
	MaxSessionUSD string // default config.DefaultMaxSessionUSD
	MaxDayUSD     string // default config.DefaultMaxDayUSD
}

// Result reports what setup changed (or would change under DryRun).
type Result struct {
	Tool   string   `json:"tool"`
	Action string   `json:"action"` // installed|updated|already_installed|uninstalled|not_found|printed
	Files  []string `json:"files,omitempty"`
	Backup string   `json:"backup,omitempty"`
	Diff   string   `json:"diff,omitempty"`
	Notes  []string `json:"notes,omitempty"`
	DryRun bool     `json:"dry_run"`
}

func resolveHomeDir(optHome string) (string, error) {
	if optHome != "" {
		return filepath.Clean(optHome), nil
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home directory: %w", err)
	}
	return h, nil
}

func targetPerm(path string) os.FileMode {
	info, err := os.Stat(path)
	if err != nil {
		return 0o600
	}
	perm := info.Mode().Perm()
	// Tighten world-writable files to 0600 per plan §3.2.
	if perm&0o002 != 0 {
		return 0o600
	}
	return perm
}

// backupOnce writes <path>.aguard.bak (0600) once before the first edit.
// It never overwrites an existing backup so the original user config is preserved.
func backupOnce(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	bakPath := path + BackupSuffix
	if _, err := os.Stat(bakPath); err == nil {
		return bakPath, nil
	}
	if err := config.WriteAtomic(bakPath, data, 0o600); err != nil {
		return "", fmt.Errorf("write backup %s: %w", bakPath, err)
	}
	return bakPath, nil
}
