package policy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/agent-guardrails/aguard/internal/config"
	"github.com/agent-guardrails/aguard/internal/pricing"
	"github.com/agent-guardrails/aguard/internal/router"
	"github.com/agent-guardrails/aguard/internal/signing"
	"github.com/agent-guardrails/aguard/internal/store"
	"gopkg.in/yaml.v3"
)

const MaxBundleBytes = 512 * 1024

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`sk-[A-Za-z0-9_-]{8,}`),
	regexp.MustCompile(`sk-ant-[A-Za-z0-9_-]{8,}`),
	regexp.MustCompile(`AIza[0-9A-Za-z_-]{20,}`),
	regexp.MustCompile(`ghp_[0-9A-Za-z]{20,}`),
	regexp.MustCompile(`AKIA[0-9A-Z]{16}`),
	regexp.MustCompile(`(?i)bearer\s+[A-Za-z0-9._-]{16,}`),
}

// ValidationError signals invalid or unsafe bundle content (maps to CLI exit code 2).
type ValidationError struct {
	Msg string
}

func (e *ValidationError) Error() string { return e.Msg }

// Bundle is the strictly non-secret declarative org/repo policy bundle format (.aguard-bundle.yaml).
type Bundle struct {
	BundleID      string               `yaml:"bundle_id" json:"bundle_id"`
	Version       string               `yaml:"version" json:"version"`
	EffectiveDate string               `yaml:"effective_date,omitempty" json:"effective_date,omitempty"`
	Description   string               `yaml:"description,omitempty" json:"description,omitempty"`
	Caps          *CapsSection         `yaml:"caps,omitempty" json:"caps,omitempty"`
	Loop          *LoopSection         `yaml:"loop,omitempty" json:"loop,omitempty"`
	Routing       *router.Config       `yaml:"routing,omitempty" json:"routing,omitempty"`
	Snapshot      *SnapshotSection     `yaml:"snapshot,omitempty" json:"snapshot,omitempty"`
	PricingPolicy *PricingPolicyConfig `yaml:"pricing_policy,omitempty" json:"pricing_policy,omitempty"`
	CanaryRef     *CanaryRefConfig     `yaml:"canary_ref,omitempty" json:"canary_ref,omitempty"`
}

// CapsSection holds non-secret budget limits.
type CapsSection struct {
	MaxPromptUSD  string  `yaml:"max_prompt_usd,omitempty" json:"max_prompt_usd,omitempty"`
	MaxSessionUSD string  `yaml:"max_session_usd,omitempty" json:"max_session_usd,omitempty"`
	MaxDayUSD     string  `yaml:"max_day_usd,omitempty" json:"max_day_usd,omitempty"`
	WarnRatio     float64 `yaml:"warn_ratio,omitempty" json:"warn_ratio,omitempty"`
	DayResetTZ    string  `yaml:"day_reset_tz,omitempty" json:"day_reset_tz,omitempty"`
}

// LoopSection holds loop detector thresholds (loop_detect cannot be disabled via bundle).
type LoopSection struct {
	LoopRepeatThreshold int    `yaml:"loop_repeat_threshold,omitempty" json:"loop_repeat_threshold,omitempty"`
	LoopRepeatWindowS   int    `yaml:"loop_repeat_window_s,omitempty" json:"loop_repeat_window_s,omitempty"`
	MaxRPM              int    `yaml:"max_rpm,omitempty" json:"max_rpm,omitempty"`
	NoProgressCalls     int    `yaml:"no_progress_calls,omitempty" json:"no_progress_calls,omitempty"`
	NoProgressUSD       string `yaml:"no_progress_usd,omitempty" json:"no_progress_usd,omitempty"`
}

// SnapshotSection holds non-secret snapshot limits and excludes.
type SnapshotSection struct {
	Exclude       []string `yaml:"exclude,omitempty" json:"exclude,omitempty"`
	MaxFiles      int      `yaml:"max_files,omitempty" json:"max_files,omitempty"`
	MaxRepoMB     int64    `yaml:"max_repo_mb,omitempty" json:"max_repo_mb,omitempty"`
	RetentionDays int      `yaml:"retention_days,omitempty" json:"retention_days,omitempty"`
}

// PricingPolicyConfig holds non-secret pricing governance knobs.
type PricingPolicyConfig struct {
	OnUnknownModel   string `yaml:"on_unknown_model,omitempty" json:"on_unknown_model,omitempty"`
	MaxStalenessDays int    `yaml:"max_staleness_days,omitempty" json:"max_staleness_days,omitempty"`
}

// CanaryRefConfig optionally pins a relative aguard-canary.yaml path and SHA-256 digest.
type CanaryRefConfig struct {
	Path   string `yaml:"path" json:"path"`
	SHA256 string `yaml:"sha256,omitempty" json:"sha256,omitempty"`
}

// EffectiveField annotates a single merged policy setting with its provenance.
type EffectiveField struct {
	Key        string `json:"key"`
	Value      any    `json:"value"`
	Provenance string `json:"provenance"` // default | global | bundle | repo
}

// EffectivePolicy summarizes merged policy settings and recorded bundle provenance.
type EffectivePolicy struct {
	SchemaVersion string                     `json:"schema_version"`
	Fields        []EffectiveField           `json:"fields"`
	Bundles       []store.PolicyBundleRecord `json:"bundles,omitempty"`
}

// ParseAndValidate strictly decodes a YAML policy bundle using KnownFields(true),
// rejects secrets, forbidden security-weakening fields, non-loopback hosts, and cross-provider routing.
func ParseAndValidate(data []byte, tbl *pricing.Table) (*Bundle, error) {
	if len(data) == 0 {
		return nil, &ValidationError{Msg: "policy bundle is empty"}
	}
	if len(data) > MaxBundleBytes {
		return nil, &ValidationError{Msg: fmt.Sprintf("policy bundle exceeds %d byte limit", MaxBundleBytes)}
	}
	rawStr := string(data)
	for _, pat := range secretPatterns {
		if pat.MatchString(rawStr) {
			return nil, &ValidationError{Msg: fmt.Sprintf("policy bundle rejected: secret-like token detected (%s)", pat.String())}
		}
	}

	// Pre-scan raw mapping for explicitly forbidden keys to give actionable diagnostics.
	var rawMap map[string]any
	if err := yaml.Unmarshal(data, &rawMap); err != nil {
		return nil, &ValidationError{Msg: fmt.Sprintf("parse policy bundle YAML: %v", err)}
	}
	for k, v := range rawMap {
		lk := strings.ToLower(strings.TrimSpace(k))
		switch {
		case lk == "host":
			if hs, ok := v.(string); !ok || config.ValidateLoopback(hs) != nil || !strings.EqualFold(strings.TrimSpace(hs), config.DefaultHost) {
				return nil, &ValidationError{Msg: fmt.Sprintf("policy bundle rejected: forbidden/non-loopback host %v", v)}
			}
			return nil, &ValidationError{Msg: "policy bundle rejected: host override is not permitted in policy bundles"}
		case lk == "record_prompts":
			return nil, &ValidationError{Msg: "policy bundle rejected: record_prompts is forbidden (cannot enable prompt recording via bundle)"}
		case lk == "loop_detect":
			return nil, &ValidationError{Msg: "policy bundle rejected: loop_detect is forbidden (cannot weaken loop detection via bundle)"}
		case lk == "redact_args":
			return nil, &ValidationError{Msg: "policy bundle rejected: redact_args is forbidden (cannot weaken redaction via bundle)"}
		case strings.HasSuffix(lk, "_base_url") || strings.HasSuffix(lk, "_api_key") || lk == "api_key":
			return nil, &ValidationError{Msg: fmt.Sprintf("policy bundle rejected: forbidden key/endpoint field %q", k)}
		}
	}

	var b Bundle
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&b); err != nil {
		return nil, &ValidationError{Msg: fmt.Sprintf("policy bundle schema violation (strict allowlist): %v", err)}
	}

	if err := validateBundleFields(&b, tbl); err != nil {
		return nil, err
	}
	return &b, nil
}

func validateBundleFields(b *Bundle, tbl *pricing.Table) error {
	if strings.TrimSpace(b.BundleID) == "" {
		return &ValidationError{Msg: "policy bundle missing required bundle_id"}
	}
	if strings.TrimSpace(b.Version) == "" {
		return &ValidationError{Msg: "policy bundle missing required version"}
	}
	if b.Caps != nil {
		for _, pair := range []struct{ k, v string }{
			{"caps.max_prompt_usd", b.Caps.MaxPromptUSD},
			{"caps.max_session_usd", b.Caps.MaxSessionUSD},
			{"caps.max_day_usd", b.Caps.MaxDayUSD},
		} {
			if strings.TrimSpace(pair.v) == "" {
				continue
			}
			nd, err := pricing.ParseUSDToNano(pair.v)
			if err != nil || nd < 0 {
				return &ValidationError{Msg: fmt.Sprintf("invalid %s %q", pair.k, pair.v)}
			}
		}
		if b.Caps.WarnRatio != 0 && (b.Caps.WarnRatio <= 0 || b.Caps.WarnRatio > 1) {
			return &ValidationError{Msg: fmt.Sprintf("invalid caps.warn_ratio %v (must be in (0, 1])", b.Caps.WarnRatio)}
		}
	}
	if b.Loop != nil {
		if b.Loop.LoopRepeatThreshold < 0 || b.Loop.LoopRepeatWindowS < 0 || b.Loop.MaxRPM < 0 || b.Loop.NoProgressCalls < 0 {
			return &ValidationError{Msg: "policy bundle loop thresholds must be non-negative"}
		}
		if strings.TrimSpace(b.Loop.NoProgressUSD) != "" {
			if nd, err := pricing.ParseUSDToNano(b.Loop.NoProgressUSD); err != nil || nd < 0 {
				return &ValidationError{Msg: fmt.Sprintf("invalid loop.no_progress_usd %q", b.Loop.NoProgressUSD)}
			}
		}
	}
	if b.Routing != nil {
		if err := router.Validate(*b.Routing, tbl); err != nil {
			return &ValidationError{Msg: err.Error()}
		}
	}
	if b.PricingPolicy != nil && b.PricingPolicy.OnUnknownModel != "" {
		switch strings.ToLower(b.PricingPolicy.OnUnknownModel) {
		case "warn", "block":
		default:
			return &ValidationError{Msg: fmt.Sprintf("invalid pricing_policy.on_unknown_model %q (must be warn or block)", b.PricingPolicy.OnUnknownModel)}
		}
	}
	if b.CanaryRef != nil {
		p := filepath.ToSlash(strings.TrimSpace(b.CanaryRef.Path))
		if p == "" || filepath.IsAbs(p) || strings.HasPrefix(p, "../") || strings.Contains(p, "/../") {
			return &ValidationError{Msg: fmt.Sprintf("invalid canary_ref.path %q (must be relative path inside repo)", b.CanaryRef.Path)}
		}
	}
	return nil
}

// Export renders a non-secret policy bundle YAML from the effective configuration.
func Export(cfg *config.Config, includeRouting bool, repoRoot, bundleID, bundleVersion string) (*Bundle, []byte, error) {
	if strings.TrimSpace(bundleID) == "" {
		bundleID = "local-policy"
		if repoRoot != "" {
			bundleID = filepath.Base(repoRoot) + "-policy"
		}
	}
	if strings.TrimSpace(bundleVersion) == "" {
		bundleVersion = "1.0.0"
	}
	b := &Bundle{
		BundleID:      bundleID,
		Version:       bundleVersion,
		EffectiveDate: time.Now().UTC().Format("2006-01-02"),
		Description:   "Non-secret aguard governance bundle",
		Caps: &CapsSection{
			MaxPromptUSD:  cfg.MaxPromptUSD,
			MaxSessionUSD: cfg.MaxSessionUSD,
			MaxDayUSD:     cfg.MaxDayUSD,
			WarnRatio:     cfg.WarnRatio,
			DayResetTZ:    cfg.DayResetTZ,
		},
		Loop: &LoopSection{
			LoopRepeatThreshold: cfg.LoopRepeatThreshold,
			LoopRepeatWindowS:   cfg.LoopRepeatWindowS,
			MaxRPM:              cfg.MaxRPM,
			NoProgressCalls:     cfg.NoProgressCalls,
			NoProgressUSD:       cfg.NoProgressUSD,
		},
		Snapshot: &SnapshotSection{
			Exclude:       append([]string(nil), cfg.Exclude...),
			MaxFiles:      cfg.MaxFiles,
			MaxRepoMB:     cfg.MaxRepoMB,
			RetentionDays: cfg.RetentionDays,
		},
		PricingPolicy: &PricingPolicyConfig{
			OnUnknownModel:   cfg.OnUnknownModel,
			MaxStalenessDays: 45,
		},
	}
	if includeRouting && (cfg.Routing.Enabled != nil || len(cfg.Routing.Rules) > 0) {
		rc := cfg.Routing
		b.Routing = &rc
	}
	if repoRoot != "" {
		canaryPath := filepath.Join(repoRoot, "aguard-canary.yaml")
		if raw, err := os.ReadFile(canaryPath); err == nil {
			sum := sha256.Sum256(raw)
			b.CanaryRef = &CanaryRefConfig{
				Path:   "aguard-canary.yaml",
				SHA256: hex.EncodeToString(sum[:]),
			}
		}
	}

	out, err := yaml.Marshal(b)
	if err != nil {
		return nil, nil, err
	}
	// Self-verify exported YAML adheres to strict allowlist & contains zero secrets.
	if _, err := ParseAndValidate(out, nil); err != nil {
		return nil, nil, err
	}
	return b, out, nil
}

// ApplyToRepo writes a non-widening <repoRoot>/.aguard.yaml derived from bundle and records
// provenance in SQLite policy_bundles. Never raises global caps!
func ApplyToRepo(b *Bundle, raw []byte, sourcePath string, sigVerified bool, keyID string, global *config.Config, repoRoot string, st *store.Store) ([]string, string, error) {
	if repoRoot == "" {
		return nil, "", fmt.Errorf("repo root required for --scope repo")
	}
	repoPath := filepath.Join(repoRoot, ".aguard.yaml")
	var warnings []string

	// Build repo overlay struct using only non-widening clamped values.
	repoCfg := make(map[string]any)

	clampCap := func(field, val string, globalND int64) error {
		if strings.TrimSpace(val) == "" {
			return nil
		}
		nd, err := pricing.ParseUSDToNano(val)
		if err != nil {
			return &ValidationError{Msg: fmt.Sprintf("invalid %s %q: %v", field, val, err)}
		}
		if nd > globalND {
			clamped := pricing.FormatNano(globalND)
			clampedPlain := strings.TrimPrefix(clamped, "$")
			warnings = append(warnings, fmt.Sprintf("config_cap_clamped: bundle %s requested %s=%s above global ceiling %s; clamped to %s",
				b.BundleID, field, val, clamped, clamped))
			repoCfg[field] = clampedPlain
			return nil
		}
		repoCfg[field] = val
		return nil
	}

	if b.Caps != nil {
		if err := clampCap("max_prompt_usd", b.Caps.MaxPromptUSD, global.MaxPromptND); err != nil {
			return nil, "", err
		}
		if err := clampCap("max_session_usd", b.Caps.MaxSessionUSD, global.MaxSessionND); err != nil {
			return nil, "", err
		}
		if err := clampCap("max_day_usd", b.Caps.MaxDayUSD, global.MaxDayND); err != nil {
			return nil, "", err
		}
		if b.Caps.WarnRatio > 0 {
			if b.Caps.WarnRatio > global.WarnRatio {
				warnings = append(warnings, fmt.Sprintf("config_cap_clamped: bundle %s requested warn_ratio=%.2f above global %.2f; clamped to %.2f",
					b.BundleID, b.Caps.WarnRatio, global.WarnRatio, global.WarnRatio))
				repoCfg["warn_ratio"] = global.WarnRatio
			} else {
				repoCfg["warn_ratio"] = b.Caps.WarnRatio
			}
		}
	}
	if b.Loop != nil {
		if b.Loop.LoopRepeatThreshold > 0 {
			v := b.Loop.LoopRepeatThreshold
			if v > global.LoopRepeatThreshold {
				warnings = append(warnings, fmt.Sprintf("config_cap_clamped: bundle %s requested loop_repeat_threshold=%d above global %d; clamped", b.BundleID, v, global.LoopRepeatThreshold))
				v = global.LoopRepeatThreshold
			}
			repoCfg["loop_repeat_threshold"] = v
		}
		if b.Loop.MaxRPM > 0 {
			v := b.Loop.MaxRPM
			if v > global.MaxRPM {
				warnings = append(warnings, fmt.Sprintf("config_cap_clamped: bundle %s requested max_rpm=%d above global %d; clamped", b.BundleID, v, global.MaxRPM))
				v = global.MaxRPM
			}
			repoCfg["max_rpm"] = v
		}
		if b.Loop.NoProgressCalls > 0 {
			v := b.Loop.NoProgressCalls
			if v > global.NoProgressCalls {
				warnings = append(warnings, fmt.Sprintf("config_cap_clamped: bundle %s requested no_progress_calls=%d above global %d; clamped", b.BundleID, v, global.NoProgressCalls))
				v = global.NoProgressCalls
			}
			repoCfg["no_progress_calls"] = v
		}
		if b.Loop.NoProgressUSD != "" {
			if nd, err := pricing.ParseUSDToNano(b.Loop.NoProgressUSD); err == nil {
				if nd > global.NoProgressND {
					repoCfg["no_progress_usd"] = strings.TrimPrefix(pricing.FormatNano(global.NoProgressND), "$")
					warnings = append(warnings, fmt.Sprintf("config_cap_clamped: bundle %s requested no_progress_usd=%s above global %s; clamped", b.BundleID, b.Loop.NoProgressUSD, pricing.FormatNano(global.NoProgressND)))
				} else {
					repoCfg["no_progress_usd"] = b.Loop.NoProgressUSD
				}
			}
		}
	}
	if b.Snapshot != nil {
		if len(b.Snapshot.Exclude) > 0 {
			repoCfg["exclude"] = b.Snapshot.Exclude
		}
		if b.Snapshot.MaxFiles > 0 {
			v := b.Snapshot.MaxFiles
			if v > global.MaxFiles {
				v = global.MaxFiles
			}
			repoCfg["max_files"] = v
		}
		if b.Snapshot.MaxRepoMB > 0 {
			v := b.Snapshot.MaxRepoMB
			if v > global.MaxRepoMB {
				v = global.MaxRepoMB
			}
			repoCfg["max_repo_mb"] = v
		}
	}
	if b.Routing != nil {
		mergedRouting, rw := router.MergeNonWidening(global.Routing, *b.Routing, sourcePath)
		warnings = append(warnings, rw...)
		repoCfg["routing"] = mergedRouting
	}

	out, err := yaml.Marshal(repoCfg)
	if err != nil {
		return nil, "", err
	}
	header := fmt.Sprintf("# Generated by `aguard policy apply` (bundle=%s version=%s sha256=%s)\n", b.BundleID, b.Version, signing.SHA256Hex(raw))
	if err := config.WriteAtomic(repoPath, append([]byte(header), out...), 0o644); err != nil {
		return nil, "", err
	}

	if st != nil {
		if err := st.RecordPolicyBundle(store.PolicyBundleRecord{
			BundleID:    b.BundleID,
			Version:     b.Version,
			SourcePath:  sourcePath,
			SHA256:      signing.SHA256Hex(raw),
			SigVerified: sigVerified,
			KeyID:       keyID,
		}); err != nil {
			return warnings, repoPath, err
		}
	}
	return warnings, repoPath, nil
}

// ApplyToGlobal merges a validated non-secret bundle into $AGUARD_HOME/config.yaml
// and records provenance in SQLite policy_bundles.
func ApplyToGlobal(b *Bundle, raw []byte, sourcePath string, sigVerified bool, keyID string, global *config.Config, st *store.Store) ([]string, error) {
	cfg := *global
	if b.Caps != nil {
		if b.Caps.MaxPromptUSD != "" {
			cfg.MaxPromptUSD = b.Caps.MaxPromptUSD
		}
		if b.Caps.MaxSessionUSD != "" {
			cfg.MaxSessionUSD = b.Caps.MaxSessionUSD
		}
		if b.Caps.MaxDayUSD != "" {
			cfg.MaxDayUSD = b.Caps.MaxDayUSD
		}
		if b.Caps.WarnRatio > 0 {
			cfg.WarnRatio = b.Caps.WarnRatio
		}
		if b.Caps.DayResetTZ != "" {
			cfg.DayResetTZ = b.Caps.DayResetTZ
		}
	}
	if b.Loop != nil {
		if b.Loop.LoopRepeatThreshold > 0 {
			cfg.LoopRepeatThreshold = b.Loop.LoopRepeatThreshold
		}
		if b.Loop.LoopRepeatWindowS > 0 {
			cfg.LoopRepeatWindowS = b.Loop.LoopRepeatWindowS
		}
		if b.Loop.MaxRPM > 0 {
			cfg.MaxRPM = b.Loop.MaxRPM
		}
		if b.Loop.NoProgressCalls > 0 {
			cfg.NoProgressCalls = b.Loop.NoProgressCalls
		}
		if b.Loop.NoProgressUSD != "" {
			cfg.NoProgressUSD = b.Loop.NoProgressUSD
		}
	}
	if b.Snapshot != nil {
		if len(b.Snapshot.Exclude) > 0 {
			cfg.Exclude = append(cfg.Exclude, b.Snapshot.Exclude...)
		}
		if b.Snapshot.MaxFiles > 0 {
			cfg.MaxFiles = b.Snapshot.MaxFiles
		}
		if b.Snapshot.MaxRepoMB > 0 {
			cfg.MaxRepoMB = b.Snapshot.MaxRepoMB
		}
		if b.Snapshot.RetentionDays > 0 {
			cfg.RetentionDays = b.Snapshot.RetentionDays
		}
	}
	if b.PricingPolicy != nil && b.PricingPolicy.OnUnknownModel != "" {
		cfg.OnUnknownModel = strings.ToLower(b.PricingPolicy.OnUnknownModel)
	}
	if b.Routing != nil {
		cfg.Routing = *b.Routing
	}
	if err := cfg.Finalize(); err != nil {
		return nil, &ValidationError{Msg: err.Error()}
	}
	out, err := config.MarshalDefaultYAML(&cfg)
	if err != nil {
		return nil, err
	}
	if err := config.WriteAtomic(cfg.ConfigPath(), out, 0o600); err != nil {
		return nil, err
	}
	if st != nil {
		if err := st.RecordPolicyBundle(store.PolicyBundleRecord{
			BundleID:    b.BundleID,
			Version:     b.Version,
			SourcePath:  sourcePath,
			SHA256:      signing.SHA256Hex(raw),
			SigVerified: sigVerified,
			KeyID:       keyID,
		}); err != nil {
			return nil, err
		}
	}
	return nil, nil
}

// ShowEffective inspects defaults, global config.yaml, repo .aguard.yaml, and policy_bundles
// to annotate every effective setting with its provenance source.
func ShowEffective(repoRoot string, st *store.Store) (*EffectivePolicy, error) {
	home, err := config.Home()
	if err != nil {
		return nil, err
	}
	defs := config.Defaults(home)
	eff, _, err := config.Load(repoRoot)
	if err != nil {
		return nil, err
	}

	globalKeys := readYAMLKeys(defs.ConfigPath())
	repoKeys := map[string]bool{}
	repoHasBundleHeader := false
	if repoRoot != "" {
		rp := filepath.Join(repoRoot, ".aguard.yaml")
		repoKeys = readYAMLKeys(rp)
		if raw, err := os.ReadFile(rp); err == nil && strings.Contains(string(raw), "aguard policy apply") {
			repoHasBundleHeader = true
		}
	}

	prov := func(key string) string {
		if repoKeys[key] {
			if repoHasBundleHeader {
				return "bundle"
			}
			return "repo"
		}
		if globalKeys[key] {
			return "global"
		}
		return "default"
	}

	fields := []EffectiveField{
		{Key: "host", Value: eff.Host, Provenance: prov("host")},
		{Key: "max_prompt_usd", Value: eff.MaxPromptUSD, Provenance: prov("max_prompt_usd")},
		{Key: "max_session_usd", Value: eff.MaxSessionUSD, Provenance: prov("max_session_usd")},
		{Key: "max_day_usd", Value: eff.MaxDayUSD, Provenance: prov("max_day_usd")},
		{Key: "warn_ratio", Value: eff.WarnRatio, Provenance: prov("warn_ratio")},
		{Key: "day_reset_tz", Value: eff.DayResetTZ, Provenance: prov("day_reset_tz")},
		{Key: "loop_detect", Value: config.BoolOr(eff.LoopDetect, true), Provenance: prov("loop_detect")},
		{Key: "loop_repeat_threshold", Value: eff.LoopRepeatThreshold, Provenance: prov("loop_repeat_threshold")},
		{Key: "max_rpm", Value: eff.MaxRPM, Provenance: prov("max_rpm")},
		{Key: "no_progress_calls", Value: eff.NoProgressCalls, Provenance: prov("no_progress_calls")},
		{Key: "no_progress_usd", Value: eff.NoProgressUSD, Provenance: prov("no_progress_usd")},
		{Key: "record_prompts", Value: config.BoolOr(eff.RecordPrompts, false), Provenance: prov("record_prompts")},
		{Key: "redact_args", Value: config.BoolOr(eff.RedactArgs, true), Provenance: prov("redact_args")},
		{Key: "on_unknown_model", Value: eff.OnUnknownModel, Provenance: prov("on_unknown_model")},
		{Key: "routing.enabled", Value: eff.Routing.IsEnabled(), Provenance: prov("routing")},
		{Key: "routing.rules", Value: len(eff.Routing.Rules), Provenance: prov("routing")},
		{Key: "cow_backend", Value: eff.CowBackend, Provenance: prov("cow_backend")},
		{Key: "max_files", Value: eff.MaxFiles, Provenance: prov("max_files")},
		{Key: "max_repo_mb", Value: eff.MaxRepoMB, Provenance: prov("max_repo_mb")},
		{Key: "retention_days", Value: eff.RetentionDays, Provenance: prov("retention_days")},
	}

	var bundles []store.PolicyBundleRecord
	if st != nil {
		bundles, _ = st.ListPolicyBundles()
	}
	return &EffectivePolicy{SchemaVersion: "1", Fields: fields, Bundles: bundles}, nil
}

func readYAMLKeys(path string) map[string]bool {
	out := make(map[string]bool)
	data, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	var m map[string]any
	if err := yaml.Unmarshal(data, &m); err != nil {
		return out
	}
	for k := range m {
		out[k] = true
	}
	return out
}
