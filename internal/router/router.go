package router

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"sync"
)

// Decision reports whether pre-flight routing rewrote the request model.
type Decision struct {
	Routed    bool
	FromModel string
	ToModel   string
	Scope     string
	AtRatio   float64
	Reason    string
}

// Router evaluates opt-in same-provider budget fallback rules.
type Router struct {
	cfg    Config
	mu     sync.Mutex
	warned map[string]struct{}
}

// New constructs a Router. Call Validate before New on untrusted configs.
func New(cfg Config) *Router {
	norm := Config{
		Enabled: cfg.Enabled,
		Rules:   make([]Rule, 0, len(cfg.Rules)),
	}
	for _, r := range cfg.Rules {
		norm.Rules = append(norm.Rules, normalizeRule(r))
	}
	return &Router{
		cfg:    norm,
		warned: make(map[string]struct{}),
	}
}

// Enabled reports whether routing is active with at least one rule.
func (r *Router) Enabled() bool {
	return r != nil && r.cfg.IsEnabled() && len(r.cfg.Rules) > 0
}

// HasRule reports whether any rule matches (provider, model), allowing zero-overhead fast paths.
func (r *Router) HasRule(provider, model string) bool {
	if !r.Enabled() || model == "" {
		return false
	}
	lp := strings.ToLower(strings.TrimSpace(provider))
	lm := strings.ToLower(strings.TrimSpace(model))
	for _, rule := range r.cfg.Rules {
		if rule.Provider == lp && strings.EqualFold(rule.From, lm) {
			return true
		}
	}
	return false
}

// Evaluate checks budget ratios against enabled same-provider rules.
// When multiple rules match and trigger, the highest triggered at_ratio wins
// (ties broken by session scope over day scope).
func (r *Router) Evaluate(provider, model string, sessionUsedND, maxSessionND, dayUsedND, maxDayND int64) Decision {
	if !r.Enabled() || model == "" {
		return Decision{}
	}
	lp := strings.ToLower(strings.TrimSpace(provider))
	lm := strings.ToLower(strings.TrimSpace(model))

	var best Rule
	matched := false
	for _, rule := range r.cfg.Rules {
		if rule.Provider != lp || !strings.EqualFold(rule.From, lm) {
			continue
		}
		var used, capND int64
		if rule.Scope == "session" {
			used, capND = sessionUsedND, maxSessionND
		} else {
			used, capND = dayUsedND, maxDayND
		}
		if capND <= 0 {
			continue
		}
		if float64(used) < float64(capND)*rule.AtRatio {
			continue
		}
		if !matched || rule.AtRatio > best.AtRatio || (rule.AtRatio == best.AtRatio && rule.Scope == "session" && best.Scope != "session") {
			best = rule
			matched = true
		}
	}
	if !matched {
		return Decision{}
	}
	pct := int(math.Round(best.AtRatio * 100))
	return Decision{
		Routed:    true,
		FromModel: model,
		ToModel:   best.To,
		Scope:     best.Scope,
		AtRatio:   best.AtRatio,
		Reason:    fmt.Sprintf("budget_ratio_%dpct", pct),
	}
}

// ShouldWarnOnce returns true only the first time a given (scope, from, to) transition occurs.
func (r *Router) ShouldWarnOnce(d Decision) bool {
	if r == nil || !d.Routed {
		return false
	}
	key := d.Scope + "|" + strings.ToLower(d.FromModel) + "|" + strings.ToLower(d.ToModel)
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, seen := r.warned[key]; seen {
		return false
	}
	r.warned[key] = struct{}{}
	return true
}

// RewriteRequestModel rewrites ONLY the top-level JSON "model" field (and Gemini URL model
// segment when applicable), preserving all other JSON fields verbatim via json.RawMessage.
func RewriteRequestModel(provider, strippedPath string, body []byte, targetModel string) (newBody []byte, newPath string, changed bool) {
	newBody = body
	newPath = strippedPath
	if targetModel == "" {
		return body, strippedPath, false
	}

	if strings.EqualFold(provider, "gemini") {
		if idx := strings.Index(strippedPath, "/models/"); idx >= 0 {
			prefix := strippedPath[:idx+len("/models/")]
			rest := strippedPath[idx+len("/models/"):]
			end := len(rest)
			if colon := strings.IndexByte(rest, ':'); colon > 0 && colon < end {
				end = colon
			}
			if slash := strings.IndexByte(rest, '/'); slash > 0 && slash < end {
				end = slash
			}
			if rest[:end] != targetModel {
				newPath = prefix + targetModel + rest[end:]
				changed = true
			}
		}
	}

	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return newBody, newPath, changed
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &obj); err != nil || obj == nil {
		return newBody, newPath, changed
	}
	if _, hasModel := obj["model"]; !hasModel {
		return newBody, newPath, changed
	}
	enc, err := json.Marshal(targetModel)
	if err != nil {
		return newBody, newPath, changed
	}
	obj["model"] = enc
	patched, err := json.Marshal(obj)
	if err != nil {
		return newBody, newPath, changed
	}
	return patched, newPath, true
}
