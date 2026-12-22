package breaker

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/agent-guardrails/aguard/internal/diagnostics"
	"github.com/agent-guardrails/aguard/internal/ignore"
	"github.com/agent-guardrails/aguard/internal/pricing"
	"github.com/agent-guardrails/aguard/internal/router"
	"github.com/agent-guardrails/aguard/internal/store"
)

const (
	ReasonPromptExceeded  = "budget_prompt_exceeded"
	ReasonSessionExceeded = "budget_session_exceeded"
	ReasonDayExceeded     = "budget_day_exceeded"
	ReasonLoopDetected    = "loop_detected"
	ReasonUnknownModel    = "unknown_model"

	ExitBudgetTrip = 42
	ExitLoopTrip   = 43
)

// Options configures a Breaker bound to a single session and SQLite store.
type Options struct {
	SessionID              string
	Store                  *store.Store
	Pricing                *pricing.Table
	Router                 *router.Router
	Logger                 *diagnostics.Logger
	MaxPromptND            int64
	MaxSessionND           int64
	MaxDayND               int64
	WarnRatio              float64
	DayResetTZ             string
	LoopDetect             bool
	LoopRepeatThreshold    int
	LoopRepeatWindow       time.Duration
	MaxRPM                 int
	NoProgressCalls        int
	NoProgressND           int64
	OnUnknownModel         string // warn|block
	DefaultMaxOutputTokens int64
	RepoRoot               string
	Exclude                []string
	OnWarn                 func(msg string)
	OnTrip                 func(reason string, exitCode int, msg string)
	NowFunc                func() time.Time
}

// ReserveRequest describes an incoming LLM API request before forwarding upstream.
type ReserveRequest struct {
	CallID          string
	Provider        string
	Model           string
	EndpointPath    string
	Body            []byte
	IsStream        bool
	MaxOutputTokens int64
	EstOverrideND   int64 // Optional test/deterministic override
}

// Decision describes whether a request may proceed upstream.
type Decision struct {
	Allowed        bool
	HTTPStatus     int
	Reason         string
	Message        string
	ExitCode       int
	DayBucket      string
	RequestSHA256  string
	EstCostND      int64
	PricingSource  string
	PricingVersion string
	SessionUsedND  int64
	DayUsedND      int64
	RequestedModel string
	RoutedFrom     string
	RoutedTo       string
	RoutedReason   string
}

// Breaker enforces spend caps atomically and detects runaway loops.
type Breaker struct {
	opts Options
	loc  *time.Location

	mu                sync.Mutex
	warnedSession     bool
	warnedDay         bool
	warnedModels      map[string]struct{}
	tripped           bool
	lastUserInput     time.Time
	consecutiveNoEdit int
	lastFingerprint   string
	matcher           *ignore.Matcher
}

// New constructs a Breaker.
func New(opts Options) *Breaker {
	if opts.WarnRatio <= 0 || opts.WarnRatio > 1 {
		opts.WarnRatio = 0.80
	}
	if opts.LoopRepeatThreshold <= 0 {
		opts.LoopRepeatThreshold = 3
	}
	if opts.LoopRepeatWindow <= 0 {
		opts.LoopRepeatWindow = 60 * time.Second
	}
	if opts.MaxRPM <= 0 {
		opts.MaxRPM = 40
	}
	if opts.NoProgressCalls <= 0 {
		opts.NoProgressCalls = 12
	}
	if opts.DefaultMaxOutputTokens <= 0 {
		opts.DefaultMaxOutputTokens = 4096
	}
	if opts.OnUnknownModel == "" {
		opts.OnUnknownModel = "warn"
	}
	if opts.NowFunc == nil {
		opts.NowFunc = time.Now
	}
	loc := time.UTC
	if opts.DayResetTZ != "" && !strings.EqualFold(opts.DayResetTZ, "UTC") {
		if l, err := time.LoadLocation(opts.DayResetTZ); err == nil {
			loc = l
		}
	}
	return &Breaker{
		opts:         opts,
		loc:          loc,
		warnedModels: make(map[string]struct{}),
		matcher:      ignore.Load(opts.RepoRoot, true, opts.Exclude),
	}
}

// TouchUserInput records recent user stdin activity to avoid false-positive burst trips.
func (b *Breaker) TouchUserInput() {
	b.mu.Lock()
	b.lastUserInput = b.opts.NowFunc()
	b.mu.Unlock()
}

// DayBucket returns YYYY-MM-DD in configured timezone.
func (b *Breaker) DayBucket(t time.Time) string {
	return t.In(b.loc).Format("2006-01-02")
}

// NormalizedBodyHash hashes a request body with volatile top-level ID/timestamp fields stripped.
func NormalizedBodyHash(body []byte) string {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		sum := sha256.Sum256(nil)
		return hex.EncodeToString(sum[:])
	}
	var obj map[string]any
	if err := json.Unmarshal(trimmed, &obj); err == nil && obj != nil {
		for _, k := range []string{"request_id", "client_request_id", "timestamp", "id", "user_agent", "trace_id"} {
			delete(obj, k)
		}
		if canon, err := json.Marshal(obj); err == nil {
			sum := sha256.Sum256(canon)
			return hex.EncodeToString(sum[:])
		}
	}
	sum := sha256.Sum256(trimmed)
	return hex.EncodeToString(sum[:])
}

// EstimateInputTokens returns a conservative token estimate from raw JSON payload bytes.
func EstimateInputTokens(body []byte) int64 {
	if len(body) == 0 {
		return 0
	}
	n := int64((len(body) + 3) / 4)
	if n < 1 {
		return 1
	}
	return n
}

// CheckAndReserve runs loop detection and atomic pre-flight spend reservation.
func (b *Breaker) CheckAndReserve(req ReserveRequest) (*Decision, error) {
	now := b.opts.NowFunc().UTC()
	dayBucket := b.DayBucket(now)
	ts := now.Format(time.RFC3339Nano)
	reqHash := NormalizedBodyHash(req.Body)

	requestedModel := req.Model
	effectiveModel := req.Model
	var routeDec router.Decision
	if b.opts.Router != nil && b.opts.Router.HasRule(req.Provider, req.Model) {
		sessUsed, dayUsed, terr := b.opts.Store.CurrentTotals(b.opts.SessionID, dayBucket)
		if terr == nil {
			routeDec = b.opts.Router.Evaluate(req.Provider, req.Model, sessUsed, b.opts.MaxSessionND, dayUsed, b.opts.MaxDayND)
			if routeDec.Routed {
				effectiveModel = routeDec.ToModel
				if b.opts.Router.ShouldWarnOnce(routeDec) {
					wmsg := fmt.Sprintf("model fallback (%s): routing %s -> %s (%s)", routeDec.Scope, routeDec.FromModel, routeDec.ToModel, routeDec.Reason)
					if b.opts.OnWarn != nil {
						b.opts.OnWarn(wmsg)
					}
				}
				if b.opts.Logger != nil {
					b.opts.Logger.Log("model_fallback", "warn", "router",
						fmt.Sprintf("routed %s -> %s (%s)", routeDec.FromModel, routeDec.ToModel, routeDec.Reason),
						map[string]any{
							"provider":        req.Provider,
							"scope":           routeDec.Scope,
							"at_ratio":        routeDec.AtRatio,
							"requested_model": routeDec.FromModel,
							"routed_to":       routeDec.ToModel,
							"reason":          routeDec.Reason,
							"session_used_nd": sessUsed,
							"day_used_nd":     dayUsed,
							"redacted":        true,
						})
				}
			}
		}
	}

	var routedReasonNull sql.NullString
	if routeDec.Routed {
		routedReasonNull = toNullString(routeDec.Reason)
	}

	_, pricingSrc := b.opts.Pricing.Lookup(req.Provider, effectiveModel)
	if pricingSrc == pricing.SourceFallback {
		if b.opts.OnUnknownModel == "block" {
			msg := fmt.Sprintf("aguard blocked request: unknown model %q for provider %s (--on-unknown-model=block)", effectiveModel, req.Provider)
			_ = b.opts.Store.RecordBlockedCall(store.APICall{
				ID:             req.CallID,
				SessionID:      b.opts.SessionID,
				DayBucket:      dayBucket,
				TS:             ts,
				Provider:       req.Provider,
				Model:          effectiveModel,
				RequestedModel: requestedModel,
				RoutedReason:   routedReasonNull,
				EndpointPath:   req.EndpointPath,
				RequestSHA256:  reqHash,
				HTTPStatus:     400,
				IsStream:       req.IsStream,
				PricingSource:  pricing.SourceFallback,
				PricingVersion: b.opts.Pricing.Version,
				BlockedReason:  toNullString(ReasonUnknownModel),
			}, "")
			return &Decision{
				Allowed:        false,
				HTTPStatus:     400,
				Reason:         ReasonUnknownModel,
				Message:        msg,
				DayBucket:      dayBucket,
				RequestSHA256:  reqHash,
				PricingSource:  pricing.SourceFallback,
				PricingVersion: b.opts.Pricing.Version,
				RequestedModel: requestedModel,
				RoutedFrom:     routeDec.FromModel,
				RoutedTo:       routeDec.ToModel,
				RoutedReason:   routeDec.Reason,
			}, nil
		}
		b.warnUnknownModel(req.Provider, effectiveModel)
	}

	estOut := req.MaxOutputTokens
	if estOut <= 0 {
		estOut = b.opts.DefaultMaxOutputTokens
	}
	estND := req.EstOverrideND
	if estND <= 0 {
		estIn := EstimateInputTokens(req.Body)
		costRes := b.opts.Pricing.EstimateWorstCase(req.Provider, effectiveModel, estIn, estOut)
		estND = costRes.CostND
		pricingSrc = costRes.PricingSource
	}

	// Cap pre-flight output estimate at prompt cap only when user did not explicitly specify max_tokens?
	// No: per FR-03 we check exact worst-case against caps and fail closed when exceeded.
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.opts.LoopDetect {
		if reason, msg := b.checkLoopLocked(now, reqHash); reason != "" {
			_ = b.opts.Store.RecordBlockedCall(store.APICall{
				ID:             req.CallID,
				SessionID:      b.opts.SessionID,
				DayBucket:      dayBucket,
				TS:             ts,
				Provider:       req.Provider,
				Model:          effectiveModel,
				RequestedModel: requestedModel,
				RoutedReason:   routedReasonNull,
				EndpointPath:   req.EndpointPath,
				RequestSHA256:  reqHash,
				HTTPStatus:     429,
				IsStream:       req.IsStream,
				ReservedND:     estND,
				PricingSource:  pricingSrc,
				PricingVersion: b.opts.Pricing.Version,
				BlockedReason:  toNullString(reason),
			}, "loop_trip")
			b.opts.Logger.Log("loop_trip", "error", "breaker", msg, map[string]any{
				"reason":         reason,
				"request_sha256": reqHash,
				"model":          effectiveModel,
				"provider":       req.Provider,
			})
			b.fireTripLocked(reason, ExitLoopTrip, msg)
			return &Decision{
				Allowed:        false,
				HTTPStatus:     429,
				Reason:         reason,
				Message:        msg,
				ExitCode:       ExitLoopTrip,
				DayBucket:      dayBucket,
				RequestSHA256:  reqHash,
				EstCostND:      estND,
				PricingSource:  pricingSrc,
				PricingVersion: b.opts.Pricing.Version,
				RequestedModel: requestedModel,
				RoutedFrom:     routeDec.FromModel,
				RoutedTo:       routeDec.ToModel,
				RoutedReason:   routeDec.Reason,
			}, nil
		}
	}

	res, err := b.opts.Store.ReserveCall(store.ReserveParams{
		CallID:         req.CallID,
		SessionID:      b.opts.SessionID,
		DayBucket:      dayBucket,
		TS:             ts,
		Provider:       req.Provider,
		Model:          effectiveModel,
		RequestedModel: requestedModel,
		RoutedReason:   routeDec.Reason,
		EndpointPath:   req.EndpointPath,
		RequestSHA256:  reqHash,
		IsStream:       req.IsStream,
		EstCostND:      estND,
		MaxPromptND:    b.opts.MaxPromptND,
		MaxSessionND:   b.opts.MaxSessionND,
		MaxDayND:       b.opts.MaxDayND,
		PricingSource:  pricingSrc,
		PricingVersion: b.opts.Pricing.Version,
	})
	if err != nil {
		return nil, err
	}

	if !res.Allowed {
		var msg string
		switch res.Reason {
		case ReasonPromptExceeded:
			msg = fmt.Sprintf("aguard blocked request: prompt estimate %s exceeds per-prompt cap %s. Lower max_tokens or raise --max-prompt-usd.",
				pricing.FormatNano(estND), pricing.FormatNano(b.opts.MaxPromptND))
		case ReasonSessionExceeded:
			msg = fmt.Sprintf("aguard blocked request: session cap %s reached (committed %s + reserved %s). Run `aguard spend` or raise --max-session-usd.",
				pricing.FormatNano(b.opts.MaxSessionND), pricing.FormatNano(res.PriorSessionND), pricing.FormatNano(estND))
		case ReasonDayExceeded:
			msg = fmt.Sprintf("aguard blocked request: daily cap %s reached (committed %s + reserved %s). Run `aguard spend --today` or raise --max-day-usd.",
				pricing.FormatNano(b.opts.MaxDayND), pricing.FormatNano(res.PriorDayND), pricing.FormatNano(estND))
		}
		b.opts.Logger.Log("budget_trip", "error", "breaker", msg, map[string]any{
			"reason":          res.Reason,
			"est_cost_nd":     estND,
			"session_used_nd": res.PriorSessionND,
			"day_used_nd":     res.PriorDayND,
			"max_prompt_nd":   b.opts.MaxPromptND,
			"max_session_nd":  b.opts.MaxSessionND,
			"max_day_nd":      b.opts.MaxDayND,
			"model":           effectiveModel,
			"requested_model": requestedModel,
			"provider":        req.Provider,
		})
		b.fireTripLocked(res.Reason, ExitBudgetTrip, msg)
		return &Decision{
			Allowed:        false,
			HTTPStatus:     429,
			Reason:         res.Reason,
			Message:        msg,
			ExitCode:       ExitBudgetTrip,
			DayBucket:      dayBucket,
			RequestSHA256:  reqHash,
			EstCostND:      estND,
			PricingSource:  pricingSrc,
			PricingVersion: b.opts.Pricing.Version,
			SessionUsedND:  res.PriorSessionND,
			DayUsedND:      res.PriorDayND,
			RequestedModel: requestedModel,
			RoutedFrom:     routeDec.FromModel,
			RoutedTo:       routeDec.ToModel,
			RoutedReason:   routeDec.Reason,
		}, nil
	}

	b.checkWarnLocked(res.SessionUsedND, res.DayUsedND)

	return &Decision{
		Allowed:        true,
		HTTPStatus:     200,
		DayBucket:      dayBucket,
		RequestSHA256:  reqHash,
		EstCostND:      estND,
		PricingSource:  pricingSrc,
		PricingVersion: b.opts.Pricing.Version,
		SessionUsedND:  res.SessionUsedND,
		DayUsedND:      res.DayUsedND,
		RequestedModel: requestedModel,
		RoutedFrom:     routeDec.FromModel,
		RoutedTo:       routeDec.ToModel,
		RoutedReason:   routeDec.Reason,
	}, nil
}

func (b *Breaker) checkLoopLocked(now time.Time, reqHash string) (string, string) {
	// 1. Identical request hash repeat within rolling window.
	winStart := now.Add(-b.opts.LoopRepeatWindow).Format(time.RFC3339Nano)
	priorSame, err := b.opts.Store.CountRecentHash(b.opts.SessionID, reqHash, winStart)
	if err == nil && priorSame+1 >= b.opts.LoopRepeatThreshold {
		return ReasonLoopDetected, fmt.Sprintf(
			"aguard blocked request: loop detected (%d identical request bodies in %s). Pass --no-loop-detect to override.",
			priorSame+1, b.opts.LoopRepeatWindow,
		)
	}

	// 2. Rapid burst RPM without recent user stdin input.
	minuteStart := now.Add(-60 * time.Second).Format(time.RFC3339Nano)
	recentCalls, err := b.opts.Store.CountRecentCalls(b.opts.SessionID, minuteStart)
	noRecentInput := b.lastUserInput.IsZero() || now.Sub(b.lastUserInput) > 60*time.Second
	if err == nil && noRecentInput && recentCalls+1 > b.opts.MaxRPM {
		return ReasonLoopDetected, fmt.Sprintf(
			"aguard blocked request: loop detected (rate %d req/min exceeds --max-rpm=%d). Pass --max-rpm or --no-loop-detect to override.",
			recentCalls+1, b.opts.MaxRPM,
		)
	}

	// 3. No-progress burn loop: >= K consecutive calls & >= $X spend with zero workspace edits.
	if b.opts.RepoRoot != "" && b.opts.NoProgressCalls > 0 {
		fp := workspaceFingerprint(b.opts.RepoRoot, b.matcher)
		if b.lastFingerprint == "" || fp != b.lastFingerprint {
			b.lastFingerprint = fp
			b.consecutiveNoEdit = 1
		} else {
			b.consecutiveNoEdit++
			if b.consecutiveNoEdit >= b.opts.NoProgressCalls {
				sessND, _, err := b.opts.Store.CurrentTotals(b.opts.SessionID, b.DayBucket(now))
				if err == nil && sessND >= b.opts.NoProgressND {
					return ReasonLoopDetected, fmt.Sprintf(
						"aguard blocked request: no-progress burn loop (%d consecutive calls, %s spent with zero workspace edits). Pass --no-loop-detect to override.",
						b.consecutiveNoEdit, pricing.FormatNano(sessND),
					)
				}
			}
		}
	}

	return "", ""
}

func (b *Breaker) checkWarnLocked(sessionUsedND, dayUsedND int64) {
	if !b.warnedSession && b.opts.MaxSessionND > 0 {
		if float64(sessionUsedND) >= float64(b.opts.MaxSessionND)*b.opts.WarnRatio {
			b.warnedSession = true
			_ = b.opts.Store.UpdateSessionBreakerState(b.opts.SessionID, "warn")
			msg := fmt.Sprintf("warning: session spend %s reached %.0f%% of cap %s",
				pricing.FormatNano(sessionUsedND), b.opts.WarnRatio*100, pricing.FormatNano(b.opts.MaxSessionND))
			b.opts.Logger.Log("budget_warn", "warn", "breaker", msg, map[string]any{
				"scope": "session", "used_nd": sessionUsedND, "cap_nd": b.opts.MaxSessionND,
			})
			if b.opts.OnWarn != nil {
				b.opts.OnWarn(msg)
			}
		}
	}
	if !b.warnedDay && b.opts.MaxDayND > 0 {
		if float64(dayUsedND) >= float64(b.opts.MaxDayND)*b.opts.WarnRatio {
			b.warnedDay = true
			msg := fmt.Sprintf("warning: daily spend %s reached %.0f%% of cap %s",
				pricing.FormatNano(dayUsedND), b.opts.WarnRatio*100, pricing.FormatNano(b.opts.MaxDayND))
			b.opts.Logger.Log("budget_warn", "warn", "breaker", msg, map[string]any{
				"scope": "day", "used_nd": dayUsedND, "cap_nd": b.opts.MaxDayND,
			})
			if b.opts.OnWarn != nil {
				b.opts.OnWarn(msg)
			}
		}
	}
}

func (b *Breaker) warnUnknownModel(provider, model string) {
	key := provider + ":" + model
	b.mu.Lock()
	if _, seen := b.warnedModels[key]; seen {
		b.mu.Unlock()
		return
	}
	b.warnedModels[key] = struct{}{}
	b.mu.Unlock()

	msg := fmt.Sprintf("unknown model %q (%s); using conservative fallback pricing rate", model, provider)
	b.opts.Logger.Log("pricing_fallback", "warn", "pricing", msg, map[string]any{
		"provider": provider, "model": model,
	})
	if b.opts.OnWarn != nil {
		b.opts.OnWarn(msg)
	}
}

func (b *Breaker) fireTripLocked(reason string, exitCode int, msg string) {
	if b.tripped {
		return
	}
	b.tripped = true
	if b.opts.OnTrip != nil {
		cb := b.opts.OnTrip
		go cb(reason, exitCode, msg)
	}
}

// workspaceFingerprint hashes relative path + size + mtime for non-excluded files
// (fast stat-only walk bounded to detect whether the agent modified the workspace).
func workspaceFingerprint(root string, matcher *ignore.Matcher) string {
	h := sha256.New()
	count := 0
	const maxStatFiles = 5000
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if count >= maxStatFiles {
			return fs.SkipAll
		}
		rel, err := filepath.Rel(root, p)
		if err != nil || rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if matcher.IsExcluded(rel, d.IsDir()) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		info, err := os.Lstat(p)
		if err != nil {
			return nil
		}
		_, _ = fmt.Fprintf(h, "%s|%d|%d\n", rel, info.Size(), info.ModTime().UnixNano())
		count++
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))
}

func toNullString(s string) sql.NullString {
	if s == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: s, Valid: true}
}
