package setup

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/agent-guardrails/aguard/internal/config"
	"github.com/agent-guardrails/aguard/internal/pricing"
	"github.com/agent-guardrails/aguard/internal/redact"
)

const (
	codexFenceStart = "# >>> aguard codex >>>"
	codexFenceEnd   = "# <<< aguard codex <<<"
)

// SetupCodex idempotently inserts, updates, or removes the fenced codex-safe() block
// in ~/.zshrc or ~/.bashrc without touching CODEX_API_KEY or auth files.
func SetupCodex(opts Options) (*Result, error) {
	home, err := resolveHomeDir(opts.HomeDir)
	if err != nil {
		return nil, err
	}
	shell := strings.ToLower(strings.TrimSpace(opts.Shell))
	if shell == "" {
		if strings.Contains(strings.ToLower(filepath.Base(os.Getenv("SHELL"))), "bash") {
			shell = "bash"
		} else {
			shell = "zsh"
		}
	}
	var rcPath string
	switch shell {
	case "zsh":
		rcPath = filepath.Join(home, ".zshrc")
	case "bash":
		rcPath = filepath.Join(home, ".bashrc")
	case "powershell", "pwsh":
		shell = "powershell"
		if prof := strings.TrimSpace(os.Getenv("PROFILE")); prof != "" {
			rcPath = prof
		} else {
			rcPath = filepath.Join(home, "Documents", "PowerShell", "Microsoft.PowerShell_profile.ps1")
		}
	default:
		return nil, fmt.Errorf("invalid --shell %q (expected zsh, bash, or powershell)", opts.Shell)
	}

	maxSess := strings.TrimSpace(opts.MaxSessionUSD)
	if maxSess == "" {
		maxSess = config.DefaultMaxSessionUSD
	}
	maxDay := strings.TrimSpace(opts.MaxDayUSD)
	if maxDay == "" {
		maxDay = config.DefaultMaxDayUSD
	}
	if _, err := pricing.ParseUSDToNano(maxSess); err != nil {
		return nil, fmt.Errorf("invalid --max-session-usd %q: %w", maxSess, err)
	}
	if _, err := pricing.ParseUSDToNano(maxDay); err != nil {
		return nil, fmt.Errorf("invalid --max-day-usd %q: %w", maxDay, err)
	}

	var block string
	if shell == "powershell" {
		block = fmt.Sprintf("%s\nfunction codex-safe {\n  %s\n  if ($LASTEXITCODE -eq 0) {\n    aguard run --max-session-usd %s --max-day-usd %s -- codex @args\n  }\n}\n%s\n",
			codexFenceStart, PreTurnCommand, maxSess, maxDay, codexFenceEnd)
	} else {
		block = fmt.Sprintf("%s\ncodex-safe() {\n  %s && \\\n  aguard run --max-session-usd %s --max-day-usd %s -- codex \"$@\"\n}\n%s\n",
			codexFenceStart, PreTurnCommand, maxSess, maxDay, codexFenceEnd)
	}

	res := &Result{
		Tool:   "codex",
		Files:  []string{rcPath},
		DryRun: opts.DryRun,
	}

	raw, err := os.ReadFile(rcPath)
	fileExists := err == nil
	if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("read %s: %w", rcPath, err)
	}
	orig := string(raw)

	startIdx := strings.Index(orig, codexFenceStart)
	endIdx := -1
	if startIdx >= 0 {
		if relEnd := strings.Index(orig[startIdx:], codexFenceEnd); relEnd >= 0 {
			endIdx = startIdx + relEnd + len(codexFenceEnd)
			if endIdx < len(orig) && orig[endIdx] == '\n' {
				endIdx++
			}
		} else {
			return nil, fmt.Errorf("found %q without matching %q in %s; refusing to edit", codexFenceStart, codexFenceEnd, rcPath)
		}
	}

	if opts.Uninstall {
		if !fileExists || startIdx < 0 {
			res.Action = "not_found"
			return res, nil
		}
		prefix := orig[:startIdx]
		suffix := orig[endIdx:]
		// Trim the single blank separator line inserted before the block when appending.
		if strings.HasSuffix(prefix, "\n\n") && (suffix == "" || strings.HasPrefix(suffix, "\n")) {
			prefix = prefix[:len(prefix)-1]
		} else if prefix == "\n" {
			prefix = ""
		}
		updated := prefix + suffix
		res.Action = "uninstalled"
		res.Diff = redact.Text(updated)
		if opts.DryRun {
			return res, nil
		}
		bak, err := backupOnce(rcPath)
		if err != nil {
			return nil, err
		}
		res.Backup = bak
		if err := config.WriteAtomic(rcPath, []byte(updated), targetPerm(rcPath)); err != nil {
			return nil, fmt.Errorf("write %s: %w", rcPath, err)
		}
		return res, nil
	}

	var updated string
	if startIdx >= 0 {
		existing := orig[startIdx:endIdx]
		if existing == block {
			res.Action = "already_installed"
			res.Notes = append(res.Notes, fmt.Sprintf("fenced codex-safe() block already present in %s", rcPath))
			return res, nil
		}
		updated = orig[:startIdx] + block + orig[endIdx:]
		res.Action = "updated"
	} else {
		switch {
		case orig == "":
			updated = block
		case strings.HasSuffix(orig, "\n\n"):
			updated = orig + block
		case strings.HasSuffix(orig, "\n"):
			updated = orig + "\n" + block
		default:
			updated = orig + "\n\n" + block
		}
		res.Action = "installed"
	}

	reloadHint := fmt.Sprintf("reload shell: source %s", rcPath)
	if shell == "powershell" {
		reloadHint = fmt.Sprintf("reload PowerShell profile: . \"%s\"", rcPath)
	}
	res.Diff = block
	res.Notes = append(res.Notes,
		reloadHint,
		"CODEX_API_KEY and auth files were not modified",
	)
	if opts.DryRun {
		return res, nil
	}

	if fileExists {
		bak, err := backupOnce(rcPath)
		if err != nil {
			return nil, err
		}
		res.Backup = bak
	}
	perm := targetPerm(rcPath)
	if !fileExists {
		perm = 0o600
	}
	if err := config.WriteAtomic(rcPath, []byte(updated), perm); err != nil {
		return nil, fmt.Errorf("write %s: %w", rcPath, err)
	}
	return res, nil
}
