package router

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/agent-guardrails/aguard/internal/pricing"
)

func TestValidateRejectsCrossProviderAndBadRules(t *testing.T) {
	tbl, err := pricing.LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}

	okCfg := Config{
		Enabled: BoolPtr(true),
		Rules: []Rule{
			{Scope: "session", AtRatio: 0.80, Provider: "anthropic", From: "claude-opus-4-6", To: "claude-sonnet-4-6"},
			{Scope: "day", AtRatio: 0.80, Provider: "openai", From: "gpt-5", To: "gpt-4o-mini"},
			{Scope: "day", AtRatio: 0.85, Provider: "gemini", From: "gemini-2.5-pro", To: "gemini-2.5-flash"},
		},
	}
	if err := Validate(okCfg, tbl); err != nil {
		t.Fatalf("valid routing config rejected: %v", err)
	}

	cases := []struct {
		name string
		rule Rule
	}{
		{"cross_provider_anthropic_to_openai", Rule{Scope: "day", AtRatio: 0.8, Provider: "anthropic", From: "claude-opus-4-6", To: "gpt-4o-mini"}},
		{"cross_provider_openai_to_gemini", Rule{Scope: "day", AtRatio: 0.8, Provider: "openai", From: "gpt-5", To: "gemini-2.5-flash"}},
		{"cross_provider_unknown_prefix", Rule{Scope: "day", AtRatio: 0.8, Provider: "openai", From: "claude-future-9", To: "gpt-4o-mini"}},
		{"ratio_one", Rule{Scope: "day", AtRatio: 1.0, Provider: "openai", From: "gpt-5", To: "gpt-4o-mini"}},
		{"ratio_zero", Rule{Scope: "day", AtRatio: 0.0, Provider: "openai", From: "gpt-5", To: "gpt-4o-mini"}},
		{"bad_scope", Rule{Scope: "week", AtRatio: 0.8, Provider: "openai", From: "gpt-5", To: "gpt-4o-mini"}},
		{"same_model", Rule{Scope: "day", AtRatio: 0.8, Provider: "openai", From: "gpt-5", To: "gpt-5"}},
	}
	for _, tc := range cases {
		if err := Validate(Config{Enabled: BoolPtr(true), Rules: []Rule{tc.rule}}, tbl); err == nil {
			t.Errorf("%s: expected validation error", tc.name)
		}
	}
}

func TestEvaluateAndMergeNonWidening(t *testing.T) {
	global := Config{
		Enabled: BoolPtr(true),
		Rules: []Rule{
			{Scope: "session", AtRatio: 0.80, Provider: "anthropic", From: "claude-opus-4-6", To: "claude-sonnet-4-6"},
		},
	}
	repo := Config{
		Enabled: BoolPtr(false), // must be clamped/ignored
		Rules: []Rule{
			{Scope: "session", AtRatio: 0.95, Provider: "anthropic", From: "claude-opus-4-6", To: "claude-haiku-4-5"}, // must clamp to 0.80
			{Scope: "day", AtRatio: 0.60, Provider: "openai", From: "gpt-5", To: "gpt-4o-mini"},                      // allowed tighter addition
		},
	}
	merged, warnings := MergeNonWidening(global, repo, ".aguard.yaml")
	if !merged.IsEnabled() {
		t.Fatal("repo disabled global routing")
	}
	if len(warnings) < 2 || !strings.Contains(strings.Join(warnings, "\n"), "config_cap_clamped") {
		t.Fatalf("expected config_cap_clamped warnings, got %v", warnings)
	}
	r := New(merged)

	// Under 80%: no route.
	d := r.Evaluate("anthropic", "claude-opus-4-6", 790, 1000, 0, 5000)
	if d.Routed {
		t.Fatalf("unexpected route below threshold: %+v", d)
	}
	// At 80%: routes to sonnet.
	d = r.Evaluate("anthropic", "claude-opus-4-6", 800, 1000, 0, 5000)
	if !d.Routed || d.ToModel != "claude-sonnet-4-6" || d.Reason != "budget_ratio_80pct" {
		t.Fatalf("unexpected route at 80%%: %+v", d)
	}
	if !r.ShouldWarnOnce(d) || r.ShouldWarnOnce(d) {
		t.Fatal("ShouldWarnOnce failed to deduplicate")
	}
	// Day 60% triggers added OpenAI rule.
	d2 := r.Evaluate("openai", "gpt-5", 0, 1000, 3000, 5000)
	if !d2.Routed || d2.ToModel != "gpt-4o-mini" || d2.Reason != "budget_ratio_60pct" {
		t.Fatalf("unexpected openai route: %+v", d2)
	}

	// Disabled router never routes.
	off := New(Config{Enabled: BoolPtr(false), Rules: merged.Rules})
	if off.Evaluate("anthropic", "claude-opus-4-6", 900, 1000, 0, 5000).Routed {
		t.Fatal("disabled router routed request")
	}
}

func TestRewriteRequestModelPreservesPayload(t *testing.T) {
	orig := []byte(`{"model":"claude-opus-4-6","stream":true,"temperature":0.2,"tools":[{"name":"edit","input_schema":{"type":"object"}}],"messages":[{"role":"user","content":"model: do not touch"}]}`)
	patched, path, changed := RewriteRequestModel("anthropic", "/v1/messages", orig, "claude-sonnet-4-6")
	if !changed || path != "/v1/messages" {
		t.Fatalf("unexpected rewrite result: changed=%v path=%q", changed, path)
	}
	var parsed map[string]any
	if err := json.Unmarshal(patched, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed["model"] != "claude-sonnet-4-6" {
		t.Fatalf("model = %v", parsed["model"])
	}
	if parsed["stream"] != true || parsed["temperature"] != 0.2 {
		t.Fatalf("fields lost: %+v", parsed)
	}
	msgs := parsed["messages"].([]any)
	msg := msgs[0].(map[string]any)
	if msg["content"] != "model: do not touch" {
		t.Fatalf("message content mutated: %v", msg["content"])
	}

	// Gemini path rewrite + non-JSON safe ignore.
	gb, gp, gch := RewriteRequestModel("gemini", "/v1beta/models/gemini-2.5-pro:streamGenerateContent", []byte(`{"contents":[]}`), "gemini-2.5-flash")
	if !gch || gp != "/v1beta/models/gemini-2.5-flash:streamGenerateContent" || string(gb) != `{"contents":[]}` {
		t.Fatalf("gemini rewrite failed: changed=%v path=%q body=%q", gch, gp, string(gb))
	}
	raw := []byte("not-json")
	rb, rp, rch := RewriteRequestModel("openai", "/v1/chat/completions", raw, "gpt-4o-mini")
	if rch || rp != "/v1/chat/completions" || string(rb) != "not-json" {
		t.Fatalf("non-json modified unexpectedly")
	}
}
