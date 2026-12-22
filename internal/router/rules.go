package router

import (
	"fmt"
	"strings"

	"github.com/agent-guardrails/aguard/internal/pricing"
)

// Config configures opt-in budget-aware same-provider model fallback routing.
type Config struct {
	Enabled *bool  `yaml:"enabled,omitempty" json:"enabled"`
	Rules   []Rule `yaml:"rules,omitempty" json:"rules,omitempty"`
}

// Rule specifies a same-provider model tier downgrade once spend crosses at_ratio of cap.
type Rule struct {
	Scope    string  `yaml:"scope" json:"scope"`       // session | day
	AtRatio  float64 `yaml:"at_ratio" json:"at_ratio"` // (0, 1)
	Provider string  `yaml:"provider" json:"provider"` // openai | anthropic | gemini
	From     string  `yaml:"from" json:"from"`
	To       string  `yaml:"to" json:"to"`
}

// IsEnabled returns whether routing is explicitly enabled (false by default).
func (c Config) IsEnabled() bool {
	return c.Enabled != nil && *c.Enabled
}

// Validate validates routing configuration and strictly rejects cross-provider rules.
func Validate(cfg Config, tbl *pricing.Table) error {
	for i, r := range cfg.Rules {
		if err := validateRule(i, r, tbl); err != nil {
			return err
		}
	}
	return nil
}

func validateRule(idx int, r Rule, tbl *pricing.Table) error {
	scope := strings.ToLower(strings.TrimSpace(r.Scope))
	if scope != "session" && scope != "day" {
		return fmt.Errorf("invalid routing rule[%d] scope %q (must be session or day)", idx, r.Scope)
	}
	if r.AtRatio <= 0 || r.AtRatio >= 1 {
		return fmt.Errorf("invalid routing rule[%d] at_ratio %v (must be > 0 and < 1.0)", idx, r.AtRatio)
	}
	prov := strings.ToLower(strings.TrimSpace(r.Provider))
	switch prov {
	case "openai", "anthropic", "gemini":
	default:
		return fmt.Errorf("invalid routing rule[%d] provider %q (must be openai, anthropic, or gemini)", idx, r.Provider)
	}
	from := strings.TrimSpace(r.From)
	to := strings.TrimSpace(r.To)
	if from == "" || to == "" {
		return fmt.Errorf("invalid routing rule[%d]: from and to models are required", idx)
	}
	if strings.EqualFold(from, to) {
		return fmt.Errorf("invalid routing rule[%d]: from and to models must differ (%q)", idx, from)
	}

	// Strict same-provider guarantee: reject cross-provider rules using pricing table AND prefixes.
	fromProv := inferKnownProvider(from, tbl)
	toProv := inferKnownProvider(to, tbl)
	if fromProv != "" && fromProv != prov {
		return fmt.Errorf("invalid routing rule[%d]: cross-provider routing rejected (from model %q belongs to %s, rule provider is %s)", idx, from, fromProv, prov)
	}
	if toProv != "" && toProv != prov {
		return fmt.Errorf("invalid routing rule[%d]: cross-provider routing rejected (to model %q belongs to %s, rule provider is %s)", idx, to, prov, toProv)
	}
	if fromProv != "" && toProv != "" && fromProv != toProv {
		return fmt.Errorf("invalid routing rule[%d]: cross-provider routing rejected (%s -> %s)", idx, fromProv, toProv)
	}
	return nil
}

func inferKnownProvider(model string, tbl *pricing.Table) string {
	if tbl != nil {
		if rate, src := tbl.Lookup("", model); src == pricing.SourceTable && rate.Provider != "" {
			return strings.ToLower(rate.Provider)
		}
	}
	lm := strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.HasPrefix(lm, "claude-"):
		return "anthropic"
	case strings.HasPrefix(lm, "gemini-"):
		return "gemini"
	case strings.HasPrefix(lm, "gpt-"), strings.HasPrefix(lm, "o1"), strings.HasPrefix(lm, "o3"), strings.HasPrefix(lm, "o4"):
		return "openai"
	default:
		return ""
	}
}

func normalizeRule(r Rule) Rule {
	return Rule{
		Scope:    strings.ToLower(strings.TrimSpace(r.Scope)),
		AtRatio:  r.AtRatio,
		Provider: strings.ToLower(strings.TrimSpace(r.Provider)),
		From:     strings.TrimSpace(r.From),
		To:       strings.TrimSpace(r.To),
	}
}

type ruleKey struct {
	scope    string
	provider string
	from     string
}

// MergeNonWidening merges repo-local routing policy into global policy without ever
// disabling global routing or raising global at_ratio thresholds.
func MergeNonWidening(global, repo Config, path string) (Config, []string) {
	var warnings []string
	out := Config{
		Rules: make([]Rule, 0, len(global.Rules)+len(repo.Rules)),
	}
	globalEnabled := global.IsEnabled()
	if global.Enabled != nil {
		v := *global.Enabled
		out.Enabled = &v
	}
	for _, r := range global.Rules {
		out.Rules = append(out.Rules, normalizeRule(r))
	}

	if repo.Enabled != nil {
		if *repo.Enabled {
			v := true
			out.Enabled = &v
		} else if globalEnabled {
			warnings = append(warnings, fmt.Sprintf("config_cap_clamped: %s cannot disable global routing; ignored", path))
		}
	}

	if len(repo.Rules) == 0 {
		return out, warnings
	}

	idxByKey := make(map[ruleKey]int, len(out.Rules))
	for i, r := range out.Rules {
		idxByKey[ruleKey{scope: r.Scope, provider: r.Provider, from: strings.ToLower(r.From)}] = i
	}
	for _, raw := range repo.Rules {
		rr := normalizeRule(raw)
		k := ruleKey{scope: rr.Scope, provider: rr.Provider, from: strings.ToLower(rr.From)}
		if gi, exists := idxByKey[k]; exists {
			if rr.AtRatio > out.Rules[gi].AtRatio {
				warnings = append(warnings, fmt.Sprintf("config_cap_clamped: %s requested routing at_ratio=%.2f above global %.2f for (%s,%s,%s); clamped to %.2f",
					path, rr.AtRatio, out.Rules[gi].AtRatio, rr.Scope, rr.Provider, rr.From, out.Rules[gi].AtRatio))
				continue
			}
			// Tighter ratio replaces global rule threshold (and keeps repo downgrade target if strictly tighter).
			out.Rules[gi].AtRatio = rr.AtRatio
			if rr.To != "" {
				out.Rules[gi].To = rr.To
			}
			continue
		}
		idxByKey[k] = len(out.Rules)
		out.Rules = append(out.Rules, rr)
	}
	return out, warnings
}

// BoolPtr returns a pointer to b.
func BoolPtr(b bool) *bool { return &b }
