package audit

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/agent-guardrails/aguard/internal/pricing"
	"github.com/agent-guardrails/aguard/internal/store"
)

// Options configures a receipt audit against the local pricing table.
type Options struct {
	Input           string // file path (.csv/.json) or "session:<id>" or "ledger"
	Provider        string
	Pricing         *pricing.Table
	ColModel        string
	ColInput        string
	ColOutput       string
	ColCacheRead    string
	ColCacheWrite   string
	ColReasoning    string
	ColBilledUSD    string
	ColTimestamp    string
	SubscriptionUSD string
	Store           *store.Store
	SinceTS         string
}

// Row represents one audited API call.
type Row struct {
	Index           int    `json:"index"`
	Timestamp       string `json:"timestamp,omitempty"`
	Provider        string `json:"provider"`
	Model           string `json:"model"`
	InputTokens     int64  `json:"input_tokens"`
	OutputTokens    int64  `json:"output_tokens"`
	CacheReadTokens int64  `json:"cache_read_tokens"`
	BilledND        int64  `json:"billed_nd"`
	DirectND        int64  `json:"direct_api_nd"`
	DirectMinND     int64  `json:"direct_api_min_nd"`
	DirectMaxND     int64  `json:"direct_api_max_nd"`
	MarkupND        int64  `json:"markup_nd"`
	MissingCacheCol bool   `json:"missing_cache_col,omitempty"`
	PricingSource   string `json:"pricing_source"`
}

// Report contains aggregate markup statistics and outlier analysis.
type Report struct {
	SchemaVersion       string  `json:"schema_version"`
	PricingVersion      string  `json:"pricing_version"`
	EffectiveDate       string  `json:"effective_date"`
	RowCount            int     `json:"row_count"`
	TotalBilledND       int64   `json:"total_billed_nd"`
	TotalDirectND       int64   `json:"total_direct_api_nd"`
	TotalDirectMinND    int64   `json:"total_direct_api_min_nd"`
	TotalDirectMaxND    int64   `json:"total_direct_api_max_nd"`
	TotalMarkupND       int64   `json:"total_markup_nd"`
	EffectiveMultiplier float64 `json:"effective_multiplier"`
	P50BilledND         int64   `json:"p50_billed_nd"`
	P95BilledND         int64   `json:"p95_billed_nd"`
	MaxBilledND         int64   `json:"max_billed_nd"`
	MaxToP50Ratio       float64 `json:"max_to_p50_ratio"`
	MissingCacheNote    string  `json:"missing_cache_note,omitempty"`
	SubscriptionNote    string  `json:"subscription_note,omitempty"`
	TopOutliers         []Row   `json:"top_outliers"`
	Rows                []Row   `json:"rows,omitempty"`
}

// Run executes the audit and returns a Report. Returns an error wrapping ExitCode2 semantics
// for missing CSV columns via *InputError.
type InputError struct {
	Msg string
}

func (e *InputError) Error() string { return e.Msg }

func Run(opts Options) (*Report, error) {
	var rows []Row
	missingCache := false

	switch {
	case strings.HasPrefix(opts.Input, "session:"):
		if opts.Store == nil {
			return nil, fmt.Errorf("store required for session audit")
		}
		sid := strings.TrimPrefix(opts.Input, "session:")
		calls, err := opts.Store.ListAPICalls(store.SpendFilter{SessionID: sid, SinceTS: opts.SinceTS})
		if err != nil {
			return nil, err
		}
		rows = rowsFromCalls(calls, opts.Pricing)
	case opts.Input == "" || opts.Input == "ledger":
		if opts.Store == nil {
			return nil, &InputError{Msg: "missing --input <csv|json|session:id>"}
		}
		calls, err := opts.Store.ListAPICalls(store.SpendFilter{SinceTS: opts.SinceTS})
		if err != nil {
			return nil, err
		}
		rows = rowsFromCalls(calls, opts.Pricing)
	default:
		data, err := os.ReadFile(opts.Input)
		if err != nil {
			return nil, err
		}
		trimmed := strings.TrimSpace(string(data))
		if strings.HasPrefix(trimmed, "[") || strings.HasPrefix(trimmed, "{") || strings.HasSuffix(strings.ToLower(opts.Input), ".json") {
			rows, missingCache, err = parseJSON(data, opts)
		} else {
			rows, missingCache, err = parseCSV(data, opts)
		}
		if err != nil {
			return nil, err
		}
	}

	rep := &Report{
		SchemaVersion:  "1",
		PricingVersion: opts.Pricing.Version,
		EffectiveDate:  opts.Pricing.EffectiveDate,
		RowCount:       len(rows),
		Rows:           rows,
	}
	if missingCache {
		rep.MissingCacheNote = "cache token column missing: direct_api_min_usd assumes 100% cache read; direct_api_max_usd assumes 0% cache read"
	}

	billedVals := make([]int64, 0, len(rows))
	for _, r := range rows {
		rep.TotalBilledND += r.BilledND
		rep.TotalDirectND += r.DirectND
		rep.TotalDirectMinND += r.DirectMinND
		rep.TotalDirectMaxND += r.DirectMaxND
		billedVals = append(billedVals, r.BilledND)
	}
	rep.TotalMarkupND = rep.TotalBilledND - rep.TotalDirectND
	if rep.TotalDirectND > 0 {
		rep.EffectiveMultiplier = float64(rep.TotalBilledND) / float64(rep.TotalDirectND)
	}

	if len(billedVals) > 0 {
		sort.Slice(billedVals, func(i, j int) bool { return billedVals[i] < billedVals[j] })
		rep.P50BilledND = percentile(billedVals, 50)
		rep.P95BilledND = percentile(billedVals, 95)
		rep.MaxBilledND = billedVals[len(billedVals)-1]
		if rep.P50BilledND > 0 {
			rep.MaxToP50Ratio = float64(rep.MaxBilledND) / float64(rep.P50BilledND)
		}
	}

	outliers := append([]Row(nil), rows...)
	sort.Slice(outliers, func(i, j int) bool { return outliers[i].BilledND > outliers[j].BilledND })
	if len(outliers) > 5 {
		outliers = outliers[:5]
	}
	rep.TopOutliers = outliers

	if opts.SubscriptionUSD != "" {
		subND, err := pricing.ParseUSDToNano(opts.SubscriptionUSD)
		if err != nil {
			return nil, &InputError{Msg: fmt.Sprintf("invalid --subscription-usd %q: %v", opts.SubscriptionUSD, err)}
		}
		delta := rep.TotalDirectND - subND
		if delta >= 0 {
			rep.SubscriptionNote = fmt.Sprintf("flat subscription %s beats direct-API equivalent %s (savings %s)",
				pricing.FormatNano(subND), pricing.FormatNano(rep.TotalDirectND), pricing.FormatNano(delta))
		} else {
			rep.SubscriptionNote = fmt.Sprintf("direct-API equivalent %s is cheaper than flat subscription %s (overpaying %s)",
				pricing.FormatNano(rep.TotalDirectND), pricing.FormatNano(subND), pricing.FormatNano(-delta))
		}
	}

	return rep, nil
}

func rowsFromCalls(calls []store.APICall, tbl *pricing.Table) []Row {
	rows := make([]Row, 0, len(calls))
	for i, c := range calls {
		res := tbl.Compute(c.Provider, c.Model, pricing.Usage{
			InputTokens:      c.InputTokens,
			OutputTokens:     c.OutputTokens,
			CacheReadTokens:  c.CacheReadTokens,
			CacheWriteTokens: c.CacheWriteTokens,
			ReasoningTokens:  c.ReasoningTokens,
		})
		rows = append(rows, Row{
			Index:           i + 1,
			Timestamp:       c.TS,
			Provider:        c.Provider,
			Model:           c.Model,
			InputTokens:     c.InputTokens,
			OutputTokens:    c.OutputTokens,
			CacheReadTokens: c.CacheReadTokens,
			BilledND:        c.CostND,
			DirectND:        res.CostND,
			DirectMinND:     res.CostND,
			DirectMaxND:     res.CostND,
			MarkupND:        c.CostND - res.CostND,
			PricingSource:   res.PricingSource,
		})
	}
	return rows
}

func parseCSV(data []byte, opts Options) ([]Row, bool, error) {
	rd := csv.NewReader(strings.NewReader(string(data)))
	records, err := rd.ReadAll()
	if err != nil {
		return nil, false, &InputError{Msg: fmt.Sprintf("parse CSV: %v", err)}
	}
	if len(records) < 2 {
		return nil, false, &InputError{Msg: "CSV must include header row and at least one data row"}
	}
	headers := records[0]
	idxMap := make(map[string]int, len(headers))
	for i, h := range headers {
		idxMap[strings.ToLower(strings.TrimSpace(h))] = i
	}
	findCol := func(explicit string, presets ...string) (int, bool) {
		if explicit != "" {
			i, ok := idxMap[strings.ToLower(strings.TrimSpace(explicit))]
			return i, ok
		}
		for _, p := range presets {
			if i, ok := idxMap[strings.ToLower(p)]; ok {
				return i, true
			}
		}
		return -1, false
	}

	iModel, okModel := findCol(opts.ColModel, "model", "model_name")
	iInput, okInput := findCol(opts.ColInput, "input_tokens", "prompt_tokens", "input")
	iOutput, okOutput := findCol(opts.ColOutput, "output_tokens", "completion_tokens", "output")
	iBilled, okBilled := findCol(opts.ColBilledUSD, "billed_usd", "cost_usd", "cost", "total_cost", "amount_usd", "price_usd")
	iCacheR, hasCacheR := findCol(opts.ColCacheRead, "cache_read_tokens", "cached_tokens", "cache_read")
	iCacheW, hasCacheW := findCol(opts.ColCacheWrite, "cache_write_tokens", "cache_creation_tokens", "cache_write")
	iReason, hasReason := findCol(opts.ColReasoning, "reasoning_tokens")
	iTS, hasTS := findCol(opts.ColTimestamp, "timestamp", "ts", "date", "created_at")

	var missing []string
	if !okModel {
		missing = append(missing, "model")
	}
	if !okInput {
		missing = append(missing, "input_tokens")
	}
	if !okOutput {
		missing = append(missing, "output_tokens")
	}
	if !okBilled {
		missing = append(missing, "billed_usd")
	}
	if len(missing) > 0 {
		return nil, false, &InputError{
			Msg: fmt.Sprintf("missing required CSV column(s) %v; detected headers: %v", missing, headers),
		}
	}

	rows := make([]Row, 0, len(records)-1)
	for ri, rec := range records[1:] {
		model := strings.TrimSpace(cell(rec, iModel))
		inTok := parseInt64(cell(rec, iInput))
		outTok := parseInt64(cell(rec, iOutput))
		billedND, err := pricing.ParseUSDToNano(cell(rec, iBilled))
		if err != nil {
			return nil, false, &InputError{Msg: fmt.Sprintf("row %d invalid billed_usd %q: %v", ri+2, cell(rec, iBilled), err)}
		}
		var cr, cw, rs int64
		if hasCacheR {
			cr = parseInt64(cell(rec, iCacheR))
		}
		if hasCacheW {
			cw = parseInt64(cell(rec, iCacheW))
		}
		if hasReason {
			rs = parseInt64(cell(rec, iReason))
		}
		prov := inferProvider(opts.Provider, model, opts.Pricing)
		ts := ""
		if hasTS {
			ts = strings.TrimSpace(cell(rec, iTS))
		}
		direct := opts.Pricing.Compute(prov, model, pricing.Usage{
			InputTokens: inTok, OutputTokens: outTok, CacheReadTokens: cr, CacheWriteTokens: cw, ReasoningTokens: rs,
		})
		minND, maxND := direct.CostND, direct.CostND
		if !hasCacheR {
			// Lower bound: assume all input tokens hit cache_read rate.
			cacheUsage := pricing.Usage{InputTokens: inTok, OutputTokens: outTok, CacheReadTokens: inTok, ReasoningTokens: rs}
			if strings.EqualFold(prov, "anthropic") {
				cacheUsage.InputTokens = 0
			}
			minND = opts.Pricing.Compute(prov, model, cacheUsage).CostND
		}
		rows = append(rows, Row{
			Index:           ri + 2,
			Timestamp:       ts,
			Provider:        prov,
			Model:           model,
			InputTokens:     inTok,
			OutputTokens:    outTok,
			CacheReadTokens: cr,
			BilledND:        billedND,
			DirectND:        direct.CostND,
			DirectMinND:     minND,
			DirectMaxND:     maxND,
			MarkupND:        billedND - direct.CostND,
			MissingCacheCol: !hasCacheR,
			PricingSource:   direct.PricingSource,
		})
	}
	return rows, !hasCacheR, nil
}

func parseJSON(data []byte, opts Options) ([]Row, bool, error) {
	var rawRows []map[string]any
	if err := json.Unmarshal(data, &rawRows); err != nil {
		var wrapper struct {
			Data []map[string]any `json:"data"`
			Rows []map[string]any `json:"rows"`
		}
		if err2 := json.Unmarshal(data, &wrapper); err2 != nil {
			return nil, false, &InputError{Msg: fmt.Sprintf("parse JSON: %v", err)}
		}
		if len(wrapper.Data) > 0 {
			rawRows = wrapper.Data
		} else {
			rawRows = wrapper.Rows
		}
	}
	if len(rawRows) == 0 {
		return nil, false, &InputError{Msg: "JSON contains no billing rows"}
	}
	missingCache := false
	rows := make([]Row, 0, len(rawRows))
	for i, obj := range rawRows {
		model := anyStr(obj, opts.ColModel, "model", "model_name")
		inTok, okIn := anyInt(obj, opts.ColInput, "input_tokens", "prompt_tokens")
		outTok, okOut := anyInt(obj, opts.ColOutput, "output_tokens", "completion_tokens")
		billedStr := anyStr(obj, opts.ColBilledUSD, "billed_usd", "cost_usd", "cost", "total_cost")
		if model == "" || !okIn || !okOut || billedStr == "" {
			return nil, false, &InputError{Msg: fmt.Sprintf("JSON row %d missing required fields (model, input_tokens, output_tokens, billed_usd)", i+1)}
		}
		billedND, err := pricing.ParseUSDToNano(billedStr)
		if err != nil {
			return nil, false, &InputError{Msg: fmt.Sprintf("JSON row %d invalid billed_usd %q: %v", i+1, billedStr, err)}
		}
		cr, hasCR := anyInt(obj, opts.ColCacheRead, "cache_read_tokens", "cached_tokens")
		cw, _ := anyInt(obj, opts.ColCacheWrite, "cache_write_tokens", "cache_creation_tokens")
		rs, _ := anyInt(obj, opts.ColReasoning, "reasoning_tokens")
		if !hasCR {
			missingCache = true
		}
		prov := inferProvider(opts.Provider, model, opts.Pricing)
		direct := opts.Pricing.Compute(prov, model, pricing.Usage{
			InputTokens: inTok, OutputTokens: outTok, CacheReadTokens: cr, CacheWriteTokens: cw, ReasoningTokens: rs,
		})
		minND := direct.CostND
		if !hasCR {
			cacheUsage := pricing.Usage{InputTokens: inTok, OutputTokens: outTok, CacheReadTokens: inTok, ReasoningTokens: rs}
			if strings.EqualFold(prov, "anthropic") {
				cacheUsage.InputTokens = 0
			}
			minND = opts.Pricing.Compute(prov, model, cacheUsage).CostND
		}
		rows = append(rows, Row{
			Index:           i + 1,
			Timestamp:       anyStr(obj, opts.ColTimestamp, "timestamp", "ts", "date"),
			Provider:        prov,
			Model:           model,
			InputTokens:     inTok,
			OutputTokens:    outTok,
			CacheReadTokens: cr,
			BilledND:        billedND,
			DirectND:        direct.CostND,
			DirectMinND:     minND,
			DirectMaxND:     direct.CostND,
			MarkupND:        billedND - direct.CostND,
			MissingCacheCol: !hasCR,
			PricingSource:   direct.PricingSource,
		})
	}
	return rows, missingCache, nil
}

func inferProvider(explicit, model string, tbl *pricing.Table) string {
	if explicit != "" {
		return strings.ToLower(explicit)
	}
	r, src := tbl.Lookup("", model)
	if src == pricing.SourceTable && r.Provider != "" {
		return r.Provider
	}
	lm := strings.ToLower(model)
	switch {
	case strings.Contains(lm, "claude"):
		return "anthropic"
	case strings.Contains(lm, "gemini"):
		return "gemini"
	default:
		return "openai"
	}
}

func cell(rec []string, idx int) string {
	if idx < 0 || idx >= len(rec) {
		return ""
	}
	return rec[idx]
}

func parseInt64(s string) int64 {
	s = strings.TrimSpace(strings.ReplaceAll(s, ",", ""))
	if s == "" {
		return 0
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		f, err2 := strconv.ParseFloat(s, 64)
		if err2 != nil {
			return 0
		}
		return int64(f)
	}
	return v
}

func anyStr(obj map[string]any, keys ...string) string {
	for _, k := range keys {
		if k == "" {
			continue
		}
		v, ok := obj[k]
		if !ok || v == nil {
			continue
		}
		switch x := v.(type) {
		case string:
			return strings.TrimSpace(x)
		case float64:
			return strconv.FormatFloat(x, 'f', -1, 64)
		}
	}
	return ""
}

func anyInt(obj map[string]any, keys ...string) (int64, bool) {
	for _, k := range keys {
		if k == "" {
			continue
		}
		v, ok := obj[k]
		if !ok || v == nil {
			continue
		}
		switch x := v.(type) {
		case float64:
			return int64(x), true
		case string:
			return parseInt64(x), true
		}
	}
	return 0, false
}

func percentile(sorted []int64, pct float64) int64 {
	if len(sorted) == 0 {
		return 0
	}
	pos := (pct / 100.0) * float64(len(sorted)-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	if lo == hi {
		return sorted[lo]
	}
	return sorted[lo] + int64(math.Round((pos-float64(lo))*float64(sorted[hi]-sorted[lo])))
}

// Render formats Report as table, markdown, or json.
func Render(rep *Report, format string) (string, error) {
	switch strings.ToLower(format) {
	case "json":
		b, err := json.MarshalIndent(rep, "", "  ")
		return string(b) + "\n", err
	case "markdown", "md":
		var b strings.Builder
		fmt.Fprintf(&b, "## aguard Receipt Audit\n\n")
		fmt.Fprintf(&b, "- **Pricing version:** `%s` (effective `%s`)\n", rep.PricingVersion, rep.EffectiveDate)
		fmt.Fprintf(&b, "- **Rows:** %d\n", rep.RowCount)
		fmt.Fprintf(&b, "- **Billed USD:** %s\n", pricing.FormatNano(rep.TotalBilledND))
		fmt.Fprintf(&b, "- **Direct API USD:** %s\n", pricing.FormatNano(rep.TotalDirectND))
		if rep.MissingCacheNote != "" {
			fmt.Fprintf(&b, "- **Direct API Range (no cache col):** %s – %s\n", pricing.FormatNano(rep.TotalDirectMinND), pricing.FormatNano(rep.TotalDirectMaxND))
		}
		fmt.Fprintf(&b, "- **Markup USD:** %s\n", pricing.FormatNano(rep.TotalMarkupND))
		fmt.Fprintf(&b, "- **Effective Multiplier:** `%.2fx`\n", rep.EffectiveMultiplier)
		fmt.Fprintf(&b, "- **Variance (p50 / p95 / max):** %s / %s / %s (`max/p50 = %.1fx`)\n",
			pricing.FormatNano(rep.P50BilledND), pricing.FormatNano(rep.P95BilledND), pricing.FormatNano(rep.MaxBilledND), rep.MaxToP50Ratio)
		if rep.SubscriptionNote != "" {
			fmt.Fprintf(&b, "- **Subscription Check:** %s\n", rep.SubscriptionNote)
		}
		fmt.Fprintf(&b, "\n### Top 5 Outliers\n\n| Row | Model | Input | Output | Billed | Direct | Markup |\n| ---: | :--- | ---: | ---: | ---: | ---: | ---: |\n")
		for _, o := range rep.TopOutliers {
			fmt.Fprintf(&b, "| %d | %s | %d | %d | %s | %s | %s |\n",
				o.Index, o.Model, o.InputTokens, o.OutputTokens,
				pricing.FormatNano(o.BilledND), pricing.FormatNano(o.DirectND), pricing.FormatNano(o.MarkupND))
		}
		return b.String(), nil
	default:
		var b strings.Builder
		fmt.Fprintf(&b, "Receipt Audit (pricing_version=%s, effective=%s, rows=%d)\n", rep.PricingVersion, rep.EffectiveDate, rep.RowCount)
		fmt.Fprintf(&b, "  billed_usd           : %s\n", pricing.FormatNano(rep.TotalBilledND))
		fmt.Fprintf(&b, "  direct_api_usd       : %s\n", pricing.FormatNano(rep.TotalDirectND))
		if rep.MissingCacheNote != "" {
			fmt.Fprintf(&b, "  direct_api_range     : %s .. %s (%s)\n",
				pricing.FormatNano(rep.TotalDirectMinND), pricing.FormatNano(rep.TotalDirectMaxND), rep.MissingCacheNote)
		}
		fmt.Fprintf(&b, "  markup_usd           : %s\n", pricing.FormatNano(rep.TotalMarkupND))
		fmt.Fprintf(&b, "  effective_multiplier : %.2fx\n", rep.EffectiveMultiplier)
		fmt.Fprintf(&b, "  per_call_variance    : p50=%s  p95=%s  max=%s  (max/p50=%.1fx)\n",
			pricing.FormatNano(rep.P50BilledND), pricing.FormatNano(rep.P95BilledND), pricing.FormatNano(rep.MaxBilledND), rep.MaxToP50Ratio)
		if rep.SubscriptionNote != "" {
			fmt.Fprintf(&b, "  subscription_check   : %s\n", rep.SubscriptionNote)
		}
		fmt.Fprintf(&b, "\nTop %d Outliers:\n", len(rep.TopOutliers))
		fmt.Fprintf(&b, "  %-5s %-22s %10s %10s %12s %12s %12s\n", "ROW", "MODEL", "IN_TOK", "OUT_TOK", "BILLED", "DIRECT", "MARKUP")
		for _, o := range rep.TopOutliers {
			fmt.Fprintf(&b, "  %-5d %-22s %10d %10d %12s %12s %12s\n",
				o.Index, o.Model, o.InputTokens, o.OutputTokens,
				pricing.FormatNano(o.BilledND), pricing.FormatNano(o.DirectND), pricing.FormatNano(o.MarkupND))
		}
		return b.String(), nil
	}
}
