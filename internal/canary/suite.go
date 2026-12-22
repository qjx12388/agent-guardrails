package canary

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/agent-guardrails/aguard/internal/pricing"
	"gopkg.in/yaml.v3"
)

// StringSlice unmarshals either a YAML scalar string or a YAML sequence of strings.
type StringSlice []string

func (s *StringSlice) UnmarshalYAML(value *yaml.Node) error {
	switch value.Kind {
	case yaml.ScalarNode:
		var single string
		if err := value.Decode(&single); err != nil {
			return err
		}
		if strings.TrimSpace(single) == "" {
			*s = nil
			return nil
		}
		*s = []string{single}
		return nil
	case yaml.SequenceNode:
		var list []string
		if err := value.Decode(&list); err != nil {
			return err
		}
		*s = list
		return nil
	default:
		return fmt.Errorf("expected string or string list, got YAML kind %d", value.Kind)
	}
}

// Suite defines an aguard-canary.yaml regression suite.
type Suite struct {
	Name         string   `yaml:"name"`
	Model        string   `yaml:"model,omitempty"`
	Models       []string `yaml:"models,omitempty"`
	Provider     string   `yaml:"provider,omitempty"`
	BudgetMaxUSD string   `yaml:"budget_max_usd,omitempty"`
	Cases        []Case   `yaml:"cases"`

	// Derived metadata populated by LoadSuite.
	BaseDir     string `yaml:"-"`
	SHA256      string `yaml:"-"`
	BudgetMaxND int64  `yaml:"-"`
}

// EffectiveModels returns the ordered list of pinned model IDs for this suite.
func (s *Suite) EffectiveModels() []string {
	if len(s.Models) > 0 {
		out := make([]string, 0, len(s.Models))
		for _, m := range s.Models {
			if m = strings.TrimSpace(m); m != "" {
				out = append(out, m)
			}
		}
		return out
	}
	if m := strings.TrimSpace(s.Model); m != "" {
		return []string{m}
	}
	return nil
}

// Case represents a single canary test case.
type Case struct {
	ID          string      `yaml:"id"`
	Prompt      string      `yaml:"prompt"`
	System      string      `yaml:"system,omitempty"`
	FixtureDir  string      `yaml:"fixture_dir,omitempty"`
	ExecMode    string      `yaml:"exec_mode,omitempty"` // api|agent
	Command     StringSlice `yaml:"command,omitempty"`
	MaxTokens   int64       `yaml:"max_tokens,omitempty"`
	TimeoutS    int         `yaml:"timeout_s,omitempty"`
	Trials      int         `yaml:"trials,omitempty"`
	PassRateMin float64     `yaml:"pass_rate_min,omitempty"`
	Assert      []Assertion `yaml:"assert"`
}

// Assertion represents a deterministic check applied to a canary trial.
type Assertion struct {
	Type         string      `yaml:"type"`
	Value        string      `yaml:"value,omitempty"`
	Regex        bool        `yaml:"regex,omitempty"`
	RequiredKeys []string    `yaml:"required_keys,omitempty"`
	Paths        []string    `yaml:"paths,omitempty"`
	Command      StringSlice `yaml:"command,omitempty"`
	MaxCalls     *int64      `yaml:"max_calls,omitempty"`

	// Precompiled regex/parsed cost populated during validation.
	compiledRE *regexp.Regexp
	maxCostND  int64
	maxCallsV  int64
}

// LoadSuite parses and validates a canary YAML file.
func LoadSuite(path string) (*Suite, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read canary suite %s: %w", path, err)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	return ParseSuite(data, filepath.Dir(abs))
}

// ParseSuite parses and validates canary suite YAML bytes.
func ParseSuite(data []byte, baseDir string) (*Suite, error) {
	var s Suite
	if err := yaml.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("parse canary yaml: %w", err)
	}
	sum := sha256.Sum256(data)
	s.SHA256 = hex.EncodeToString(sum[:])
	s.BaseDir = baseDir
	if strings.TrimSpace(s.Name) == "" {
		s.Name = "aguard-canary"
	}

	models := s.EffectiveModels()
	if len(models) == 0 {
		return nil, fmt.Errorf("canary suite must specify model or models[]")
	}

	if s.Provider != "" {
		s.Provider = strings.ToLower(strings.TrimSpace(s.Provider))
		switch s.Provider {
		case "openai", "anthropic", "gemini":
		default:
			return nil, fmt.Errorf("invalid provider %q (expected openai, anthropic, or gemini)", s.Provider)
		}
	}

	if strings.TrimSpace(s.BudgetMaxUSD) == "" {
		s.BudgetMaxUSD = "5.00"
	}
	nd, err := pricing.ParseUSDToNano(s.BudgetMaxUSD)
	if err != nil || nd <= 0 {
		return nil, fmt.Errorf("invalid budget_max_usd %q", s.BudgetMaxUSD)
	}
	s.BudgetMaxND = nd

	if len(s.Cases) == 0 {
		return nil, fmt.Errorf("canary suite must contain at least one case")
	}

	seenIDs := make(map[string]bool, len(s.Cases))
	for i := range s.Cases {
		c := &s.Cases[i]
		c.ID = strings.TrimSpace(c.ID)
		if c.ID == "" {
			return nil, fmt.Errorf("case[%d] missing id", i)
		}
		if seenIDs[c.ID] {
			return nil, fmt.Errorf("duplicate case id %q", c.ID)
		}
		seenIDs[c.ID] = true

		if c.ExecMode == "" {
			c.ExecMode = "api"
		} else {
			c.ExecMode = strings.ToLower(strings.TrimSpace(c.ExecMode))
		}
		switch c.ExecMode {
		case "api":
			if strings.TrimSpace(c.Prompt) == "" {
				return nil, fmt.Errorf("case %q (api mode) missing prompt", c.ID)
			}
		case "agent":
			if len(c.Command) == 0 {
				return nil, fmt.Errorf("case %q (agent mode) missing command", c.ID)
			}
		default:
			return nil, fmt.Errorf("case %q invalid exec_mode %q (expected api or agent)", c.ID, c.ExecMode)
		}

		if c.MaxTokens <= 0 {
			c.MaxTokens = 512
		}
		if c.TimeoutS <= 0 {
			c.TimeoutS = 60
		}
		if c.Trials <= 0 {
			c.Trials = 1
		}
		if c.PassRateMin == 0 {
			c.PassRateMin = 1.0
		}
		if c.PassRateMin < 0 || c.PassRateMin > 1 {
			return nil, fmt.Errorf("case %q invalid pass_rate_min %v (must be in (0, 1])", c.ID, c.PassRateMin)
		}
		if c.FixtureDir != "" && !filepath.IsAbs(c.FixtureDir) && baseDir != "" {
			c.FixtureDir = filepath.Join(baseDir, c.FixtureDir)
		}
		if c.FixtureDir != "" {
			info, err := os.Stat(c.FixtureDir)
			if err != nil || !info.IsDir() {
				return nil, fmt.Errorf("case %q fixture_dir %q is not an accessible directory", c.ID, c.FixtureDir)
			}
		}

		for j := range c.Assert {
			a := &c.Assert[j]
			a.Type = strings.ToLower(strings.TrimSpace(a.Type))
			switch a.Type {
			case "must_contain", "must_not_contain":
				if a.Value == "" {
					return nil, fmt.Errorf("case %q assert[%d] (%s) missing value", c.ID, j, a.Type)
				}
				if a.Regex {
					re, err := regexp.Compile(a.Value)
					if err != nil {
						return nil, fmt.Errorf("case %q assert[%d] invalid regex %q: %w", c.ID, j, a.Value, err)
					}
					a.compiledRE = re
				}
			case "json_schema":
				// required_keys optional (empty means valid JSON check only).
			case "files_touched_allowlist":
				// empty paths means strict read-only (no files may be touched).
			case "command_exit_zero":
				if len(a.Command) == 0 && strings.TrimSpace(a.Value) == "" {
					return nil, fmt.Errorf("case %q assert[%d] (command_exit_zero) missing command/value", c.ID, j)
				}
			case "max_cost_usd":
				cnd, err := pricing.ParseUSDToNano(a.Value)
				if err != nil || cnd < 0 {
					return nil, fmt.Errorf("case %q assert[%d] invalid max_cost_usd %q", c.ID, j, a.Value)
				}
				a.maxCostND = cnd
			case "max_calls":
				if a.MaxCalls != nil {
					if *a.MaxCalls < 0 {
						return nil, fmt.Errorf("case %q assert[%d] negative max_calls", c.ID, j)
					}
					a.maxCallsV = *a.MaxCalls
				} else {
					v, err := strconv.ParseInt(strings.TrimSpace(a.Value), 10, 64)
					if err != nil || v < 0 {
						return nil, fmt.Errorf("case %q assert[%d] invalid max_calls %q", c.ID, j, a.Value)
					}
					a.maxCallsV = v
				}
			default:
				return nil, fmt.Errorf("case %q assert[%d] unknown assertion type %q", c.ID, j, a.Type)
			}
		}
	}
	return &s, nil
}

// InferProvider determines provider from explicit override or model ID prefix.
func InferProvider(explicit, model string) string {
	if explicit != "" {
		return strings.ToLower(explicit)
	}
	m := strings.ToLower(model)
	switch {
	case strings.HasPrefix(m, "claude"):
		return "anthropic"
	case strings.HasPrefix(m, "gemini"):
		return "gemini"
	default:
		return "openai"
	}
}

// DetectGitSHA returns the current short git HEAD SHA if available, else "".
func DetectGitSHA(dir string) string {
	cmd := exec.Command("git", "rev-parse", "--short=12", "HEAD")
	if dir != "" {
		cmd.Dir = dir
	}
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
