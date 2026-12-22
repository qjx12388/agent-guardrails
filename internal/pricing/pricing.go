package pricing

import (
	_ "embed"
	"fmt"
	"math/big"
	"os"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// NanoPerUSD is the exact integer unit for all monetary calculations (1 USD = 1e9 nanodollars).
const NanoPerUSD int64 = 1_000_000_000

const (
	SourceTable    = "table"
	SourceFallback = "fallback"
)

// DefaultYAML is the embedded baseline pricing table.
//
//go:embed pricing.yaml
var DefaultYAML []byte

// RawTable mirrors the YAML pricing schema using strings to preserve exact decimal rates.
type RawTable struct {
	SchemaVersion string              `yaml:"schema_version"`
	Version       string              `yaml:"version"`
	EffectiveDate string              `yaml:"effective_date"`
	Currency      string              `yaml:"currency"`
	Models        map[string]RawModel `yaml:"models"`
}

// RawModel represents per-1M-token rates in decimal USD strings.
type RawModel struct {
	Provider                   string `yaml:"provider"`
	InputPer1M                 string `yaml:"input_per_1m"`
	OutputPer1M                string `yaml:"output_per_1m"`
	CacheReadPer1M             string `yaml:"cache_read_per_1m"`
	CacheWritePer1M            string `yaml:"cache_write_per_1m"`
	ReasoningPer1M             string `yaml:"reasoning_per_1m"`
	LongContextThreshold       int64  `yaml:"long_context_threshold"`
	LongContextInputPer1M      string `yaml:"long_context_input_per_1m"`
	LongContextOutputPer1M     string `yaml:"long_context_output_per_1m"`
	LongContextCacheReadPer1M  string `yaml:"long_context_cache_read_per_1m"`
	LongContextCacheWritePer1M string `yaml:"long_context_cache_write_per_1m"`
}

// ModelRate holds exact nanodollars-per-1M-token integer rates.
type ModelRate struct {
	Model                   string
	Provider                string
	InputPer1MND            int64
	OutputPer1MND           int64
	CacheReadPer1MND        int64
	CacheWritePer1MND       int64
	ReasoningPer1MND        int64
	LongContextThreshold    int64
	LongInputPer1MND        int64
	LongOutputPer1MND       int64
	LongCacheReadPer1MND    int64
	LongCacheWritePer1MND   int64
}

// Table is a loaded, validated pricing table.
type Table struct {
	SchemaVersion string
	Version       string
	EffectiveDate string
	SourcePath    string
	Models        map[string]ModelRate
	fallbacks     map[string]ModelRate
	globalMax     ModelRate
}

// Usage captures provider-reported or estimated token counts.
// Semantics by provider:
//   - openai:    InputTokens includes CacheReadTokens; OutputTokens includes ReasoningTokens.
//   - anthropic: InputTokens, CacheReadTokens, CacheWriteTokens, OutputTokens are disjoint.
//   - gemini:    InputTokens includes CacheReadTokens; ReasoningTokens (thoughts) is separate from OutputTokens (candidates).
type Usage struct {
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	ReasoningTokens  int64
}

// CostResult contains the exact nanodollar cost and provenance.
type CostResult struct {
	CostND        int64
	PricingSource string // table|fallback
	Version       string
	MatchedModel  string
}

// LoadEmbedded parses the built-in pricing.yaml.
func LoadEmbedded() (*Table, error) {
	return Parse(DefaultYAML, "embedded")
}

// LoadFile loads a pricing table from path, or falls back to embedded if path does not exist.
func LoadFile(path string) (*Table, error) {
	if path == "" {
		return LoadEmbedded()
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return LoadEmbedded()
		}
		return nil, fmt.Errorf("read pricing file %s: %w", path, err)
	}
	return Parse(data, path)
}

// Parse parses YAML bytes into a validated Table with integer nanodollar rates.
func Parse(data []byte, sourcePath string) (*Table, error) {
	var raw RawTable
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse pricing yaml (%s): %w", sourcePath, err)
	}
	if raw.Version == "" {
		raw.Version = "unknown"
	}
	if raw.EffectiveDate == "" {
		raw.EffectiveDate = raw.Version
	}
	if len(raw.Models) == 0 {
		return nil, fmt.Errorf("pricing yaml (%s) contains no models", sourcePath)
	}

	t := &Table{
		SchemaVersion: raw.SchemaVersion,
		Version:       raw.Version,
		EffectiveDate: raw.EffectiveDate,
		SourcePath:    sourcePath,
		Models:        make(map[string]ModelRate, len(raw.Models)),
		fallbacks:     make(map[string]ModelRate),
	}

	for name, rm := range raw.Models {
		inND, err := ParseUSDToNano(rm.InputPer1M)
		if err != nil {
			return nil, fmt.Errorf("model %s input_per_1m: %w", name, err)
		}
		outND, err := ParseUSDToNano(rm.OutputPer1M)
		if err != nil {
			return nil, fmt.Errorf("model %s output_per_1m: %w", name, err)
		}
		crND := inND
		if rm.CacheReadPer1M != "" {
			crND, err = ParseUSDToNano(rm.CacheReadPer1M)
			if err != nil {
				return nil, fmt.Errorf("model %s cache_read_per_1m: %w", name, err)
			}
		}
		cwND := inND
		if rm.CacheWritePer1M != "" {
			cwND, err = ParseUSDToNano(rm.CacheWritePer1M)
			if err != nil {
				return nil, fmt.Errorf("model %s cache_write_per_1m: %w", name, err)
			}
		}
		rsND := outND
		if rm.ReasoningPer1M != "" {
			rsND, err = ParseUSDToNano(rm.ReasoningPer1M)
			if err != nil {
				return nil, fmt.Errorf("model %s reasoning_per_1m: %w", name, err)
			}
		}
		rate := ModelRate{
			Model:                name,
			Provider:             strings.ToLower(rm.Provider),
			InputPer1MND:         inND,
			OutputPer1MND:        outND,
			CacheReadPer1MND:     crND,
			CacheWritePer1MND:    cwND,
			ReasoningPer1MND:     rsND,
			LongContextThreshold: rm.LongContextThreshold,
			LongInputPer1MND:     inND,
			LongOutputPer1MND:    outND,
			LongCacheReadPer1MND: crND,
			LongCacheWritePer1MND: cwND,
		}
		if rm.LongContextInputPer1M != "" {
			v, err := ParseUSDToNano(rm.LongContextInputPer1M)
			if err != nil {
				return nil, fmt.Errorf("model %s long_context_input_per_1m: %w", name, err)
			}
			rate.LongInputPer1MND = v
		}
		if rm.LongContextOutputPer1M != "" {
			v, err := ParseUSDToNano(rm.LongContextOutputPer1M)
			if err != nil {
				return nil, fmt.Errorf("model %s long_context_output_per_1m: %w", name, err)
			}
			rate.LongOutputPer1MND = v
		}
		if rm.LongContextCacheReadPer1M != "" {
			v, err := ParseUSDToNano(rm.LongContextCacheReadPer1M)
			if err != nil {
				return nil, fmt.Errorf("model %s long_context_cache_read_per_1m: %w", name, err)
			}
			rate.LongCacheReadPer1MND = v
		}
		if rm.LongContextCacheWritePer1M != "" {
			v, err := ParseUSDToNano(rm.LongContextCacheWritePer1M)
			if err != nil {
				return nil, fmt.Errorf("model %s long_context_cache_write_per_1m: %w", name, err)
			}
			rate.LongCacheWritePer1MND = v
		}

		key := strings.ToLower(name)
		t.Models[key] = rate
		if cur, ok := t.fallbacks[rate.Provider]; !ok || rateScore(rate) > rateScore(cur) {
			t.fallbacks[rate.Provider] = rate
		}
		if t.globalMax.Model == "" || rateScore(rate) > rateScore(t.globalMax) {
			t.globalMax = rate
		}
	}

	return t, nil
}

func rateScore(r ModelRate) int64 {
	return r.InputPer1MND + r.OutputPer1MND
}

// ParseUSDToNano converts a decimal USD string (e.g. "3.00", "0.075", "$1.25")
// directly into integer nanodollars without float64 rounding errors.
func ParseUSDToNano(s string) (int64, error) {
	str := strings.TrimSpace(s)
	str = strings.TrimPrefix(str, "$")
	if str == "" {
		return 0, fmt.Errorf("empty USD amount")
	}
	neg := false
	if strings.HasPrefix(str, "-") {
		neg = true
		str = str[1:]
	} else if strings.HasPrefix(str, "+") {
		str = str[1:]
	}
	intPart, fracPart, hasDot := strings.Cut(str, ".")
	if hasDot && strings.Contains(fracPart, ".") {
		return 0, fmt.Errorf("invalid USD amount %q", s)
	}
	if intPart == "" && fracPart == "" {
		return 0, fmt.Errorf("invalid USD amount %q", s)
	}
	for i := 0; i < len(intPart); i++ {
		if intPart[i] < '0' || intPart[i] > '9' {
			return 0, fmt.Errorf("invalid USD amount %q", s)
		}
	}
	for i := 0; i < len(fracPart); i++ {
		if fracPart[i] < '0' || fracPart[i] > '9' {
			return 0, fmt.Errorf("invalid USD amount %q", s)
		}
	}
	// Pad or half-up round to 9 fractional digits.
	roundUp := false
	if len(fracPart) > 9 {
		if fracPart[9] >= '5' {
			roundUp = true
		}
		fracPart = fracPart[:9]
	} else {
		fracPart += strings.Repeat("0", 9-len(fracPart))
	}

	whole := new(big.Int)
	if intPart != "" {
		if _, ok := whole.SetString(intPart, 10); !ok {
			return 0, fmt.Errorf("invalid USD integer part %q", s)
		}
	}
	frac := new(big.Int)
	if fracPart != "" {
		if _, ok := frac.SetString(fracPart, 10); !ok {
			return 0, fmt.Errorf("invalid USD fractional part %q", s)
		}
	}
	res := new(big.Int).Mul(whole, big.NewInt(NanoPerUSD))
	res.Add(res, frac)
	if roundUp {
		res.Add(res, big.NewInt(1))
	}
	if neg {
		res.Neg(res)
	}
	if !res.IsInt64() {
		return 0, fmt.Errorf("USD amount %q overflows int64 nanodollars", s)
	}
	return res.Int64(), nil
}

// FormatNano renders nanodollars as USD with 2..6 decimals (compact but exact for sub-cent values).
func FormatNano(nd int64) string {
	neg := nd < 0
	if neg {
		nd = -nd
	}
	whole := nd / NanoPerUSD
	frac := nd % NanoPerUSD
	var s string
	if frac%10_000_000 == 0 {
		s = fmt.Sprintf("$%d.%02d", whole, frac/10_000_000)
	} else if frac%100_000 == 0 {
		s = fmt.Sprintf("$%d.%04d", whole, frac/100_000)
	} else if frac%1_000 == 0 {
		s = fmt.Sprintf("$%d.%06d", whole, frac/1_000)
	} else {
		s = fmt.Sprintf("$%d.%09d", whole, frac)
	}
	if neg {
		return "-" + s
	}
	return s
}

// Lookup resolves an exact model ID, longest date-versioned prefix match, or provider fallback.
func (t *Table) Lookup(provider, model string) (ModelRate, string) {
	m := strings.ToLower(strings.TrimSpace(model))
	p := strings.ToLower(strings.TrimSpace(provider))
	if r, ok := t.Models[m]; ok {
		return r, SourceTable
	}
	// Strip snapshot/date suffixes via longest prefix match (e.g. claude-sonnet-4-6-20260115).
	bestLen := 0
	var best ModelRate
	for key, r := range t.Models {
		if len(key) > bestLen && strings.HasPrefix(m, key+"-") {
			best = r
			bestLen = len(key)
		}
	}
	if bestLen > 0 {
		return best, SourceTable
	}
	if fb, ok := t.fallbacks[p]; ok {
		return fb, SourceFallback
	}
	return t.globalMax, SourceFallback
}

// Compute returns exact integer nanodollar cost for a provider's token usage.
func (t *Table) Compute(provider, model string, u Usage) CostResult {
	rate, src := t.Lookup(provider, model)
	inRate := rate.InputPer1MND
	outRate := rate.OutputPer1MND
	crRate := rate.CacheReadPer1MND
	cwRate := rate.CacheWritePer1MND
	rsRate := rate.ReasoningPer1MND

	totalContext := u.InputTokens
	if strings.EqualFold(provider, "anthropic") {
		totalContext += u.CacheReadTokens + u.CacheWriteTokens
	}
	if rate.LongContextThreshold > 0 && totalContext > rate.LongContextThreshold {
		inRate = rate.LongInputPer1MND
		outRate = rate.LongOutputPer1MND
		crRate = rate.LongCacheReadPer1MND
		cwRate = rate.LongCacheWritePer1MND
		if rsRate == rate.OutputPer1MND {
			rsRate = rate.LongOutputPer1MND
		}
	}

	var billableIn, billableOut, billableCR, billableCW, billableRS int64
	billableCR = nonNeg(u.CacheReadTokens)
	billableCW = nonNeg(u.CacheWriteTokens)

	switch strings.ToLower(provider) {
	case "anthropic":
		billableIn = nonNeg(u.InputTokens)
		billableOut = nonNeg(u.OutputTokens)
		billableRS = nonNeg(u.ReasoningTokens)
	case "gemini":
		billableIn = nonNeg(u.InputTokens - billableCR)
		billableOut = nonNeg(u.OutputTokens)
		billableRS = nonNeg(u.ReasoningTokens)
	default: // openai & generic
		billableIn = nonNeg(u.InputTokens - billableCR)
		rs := nonNeg(u.ReasoningTokens)
		if rs <= u.OutputTokens {
			billableOut = nonNeg(u.OutputTokens - rs)
			billableRS = rs
		} else {
			billableOut = nonNeg(u.OutputTokens)
			billableRS = rs
		}
	}

	total := new(big.Int)
	addMul := func(tokens, ratePer1MND int64) {
		if tokens <= 0 || ratePer1MND <= 0 {
			return
		}
		prod := new(big.Int).Mul(big.NewInt(tokens), big.NewInt(ratePer1MND))
		total.Add(total, prod)
	}
	addMul(billableIn, inRate)
	addMul(billableOut, outRate)
	addMul(billableCR, crRate)
	addMul(billableCW, cwRate)
	addMul(billableRS, rsRate)

	// Half-up round divide by 1,000,000.
	total.Add(total, big.NewInt(500_000))
	total.Quo(total, big.NewInt(1_000_000))

	cost := int64(0)
	if total.IsInt64() {
		cost = total.Int64()
	} else {
		cost = (1 << 62)
	}
	return CostResult{
		CostND:        cost,
		PricingSource: src,
		Version:       t.Version,
		MatchedModel:  rate.Model,
	}
}

// EstimateWorstCase computes an upper-bound nanodollar reservation for pre-flight checks.
func (t *Table) EstimateWorstCase(provider, model string, estInputTokens, maxOutputTokens int64) CostResult {
	return t.Compute(provider, model, Usage{
		InputTokens:  nonNeg(estInputTokens),
		OutputTokens: nonNeg(maxOutputTokens),
	})
}

// AgeDays returns the number of whole days since EffectiveDate.
func (t *Table) AgeDays(now time.Time) (int, error) {
	parsed, err := time.Parse("2006-01-02", t.EffectiveDate)
	if err != nil {
		return 0, err
	}
	diff := now.UTC().Sub(parsed.UTC())
	if diff < 0 {
		return 0, nil
	}
	return int(diff.Hours() / 24), nil
}

// ListModels returns sorted model names.
func (t *Table) ListModels() []string {
	keys := make([]string, 0, len(t.Models))
	for _, r := range t.Models {
		keys = append(keys, r.Model)
	}
	sort.Strings(keys)
	return keys
}

func nonNeg(v int64) int64 {
	if v < 0 {
		return 0
	}
	return v
}
