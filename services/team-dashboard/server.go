package teamdashboard

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/agent-guardrails/aguard/internal/redact"
	syncclient "github.com/agent-guardrails/aguard/internal/sync"
)

//go:embed static/index.html
var staticFS embed.FS

const (
	// BillingModel locks Track A to flat per-seat pricing with zero % token markup.
	BillingModel = "flat_per_seat"
	// SeatPriceUSDMin is the floor of the published per-seat tier.
	SeatPriceUSDMin = 15
	// SeatPriceUSDMax is the ceiling of the published per-seat tier.
	SeatPriceUSDMax = 29
	// TokenMarkupPct is permanently frozen at 0.
	TokenMarkupPct = 0

	maxIngestBytes = 4 * 1024 * 1024
)

// Role defines RBAC permissions scoped to a single org.
type Role string

const (
	RoleAdmin  Role = "admin"
	RoleMember Role = "member"
	RoleViewer Role = "viewer"
)

// TokenIdentity binds a bearer token hash to an org ID and RBAC role.
type TokenIdentity struct {
	OrgID string
	Role  Role
	Label string
}

// StoredBundle holds a signed pull-only policy bundle and its detached Ed25519 signature.
type StoredBundle struct {
	YAML []byte
	Sig  []byte
}

// CanaryAlert is the strict metadata-only canary alert payload ingested at POST /v1/orgs/{org}/canary-alerts.
type CanaryAlert struct {
	RunID        string `json:"run_id"`
	SuiteName    string `json:"suite_name"`
	SuiteSHA256  string `json:"suite_sha256"`
	Model        string `json:"model"`
	PassCount    int    `json:"pass_count"`
	FailCount    int    `json:"fail_count"`
	SkippedCount int    `json:"skipped_count"`
	BudgetHit    bool   `json:"budget_hit"`
	CostND       int64  `json:"cost_nd"`
	DurationMS   int64  `json:"duration_ms"`
	Status       string `json:"status"`
	CreatedAt    string `json:"created_at"`
}

// AuditEvent logs administrative and governance API actions per org.
type AuditEvent struct {
	TS     string `json:"ts"`
	OrgID  string `json:"org_id"`
	Actor  string `json:"actor"`
	Role   Role   `json:"role"`
	Action string `json:"action"`
	Detail string `json:"detail"`
}

type storedCall struct {
	MemberID string
	Call     syncclient.SyncCallRecord
}

type orgData struct {
	calls   []storedCall
	alerts  []CanaryAlert
	bundles []syncclient.SyncPolicyBundleMeta
	bundle  *StoredBundle
	audit   []AuditEvent
}

// Server implements the optional Track A metadata-only Team Governance API and embedded UI.
// Zero third-party runtime dependencies; zero prompt/source/secret storage; zero % token markup.
type Server struct {
	mu     sync.RWMutex
	tokens map[string]TokenIdentity // sha256(token) -> identity
	orgs   map[string]*orgData
	mux    *http.ServeMux
	uiHTML []byte
}

// New constructs a new Team Governance HTTP server.
func New() (*Server, error) {
	html, err := staticFS.ReadFile("static/index.html")
	if err != nil {
		return nil, err
	}
	s := &Server{
		tokens: make(map[string]TokenIdentity),
		orgs:   make(map[string]*orgData),
		mux:    http.NewServeMux(),
		uiHTML: html,
	}
	s.routes()
	return s, nil
}

func tokenHash(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}

// RegisterToken registers a bearer token scoped to orgID and role.
func (s *Server) RegisterToken(rawToken, orgID string, role Role, label string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokens[tokenHash(rawToken)] = TokenIdentity{
		OrgID: orgID,
		Role:  role,
		Label: label,
	}
	if _, ok := s.orgs[orgID]; !ok {
		s.orgs[orgID] = &orgData{}
	}
}

// SetOrgBundle stores a pull-only signed policy bundle and detached Ed25519 signature for orgID.
func (s *Server) SetOrgBundle(orgID string, bundleYAML, sigBytes []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	od := s.ensureOrgLocked(orgID)
	od.bundle = &StoredBundle{
		YAML: append([]byte(nil), bundleYAML...),
		Sig:  append([]byte(nil), sigBytes...),
	}
}

func (s *Server) ensureOrgLocked(orgID string) *orgData {
	od, ok := s.orgs[orgID]
	if !ok {
		od = &orgData{}
		s.orgs[orgID] = od
	}
	return od
}

// ServeHTTP dispatches HTTP requests.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /", s.handleIndex)
	s.mux.HandleFunc("GET /_health", s.handleHealth)
	s.mux.HandleFunc("POST /v1/sync", s.handleSync)
	s.mux.HandleFunc("GET /v1/orgs/{org}/spend", s.handleOrgSpend)
	s.mux.HandleFunc("GET /v1/orgs/{org}/bundle", s.handleOrgBundle)
	s.mux.HandleFunc("POST /v1/orgs/{org}/canary-alerts", s.handleCanaryAlerts)
	s.mux.HandleFunc("GET /v1/orgs/{org}/audit-log", s.handleAuditLog)
}

func (s *Server) authenticate(r *http.Request) (TokenIdentity, bool) {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		return TokenIdentity{}, false
	}
	tok := strings.TrimSpace(auth[len("bearer "):])
	if tok == "" {
		return TokenIdentity{}, false
	}
	gotHash := tokenHash(tok)

	s.mu.RLock()
	defer s.mu.RUnlock()
	for storedHash, ident := range s.tokens {
		if subtle.ConstantTimeCompare([]byte(gotHash), []byte(storedHash)) == 1 {
			return ident, true
		}
	}
	return TokenIdentity{}, false
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; connect-src 'self'")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(s.uiHTML)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":               "ok",
		"billing_model":        BillingModel,
		"seat_price_usd_range": fmt.Sprintf("%d-%d", SeatPriceUSDMin, SeatPriceUSDMax),
		"token_markup_pct":     TokenMarkupPct,
	})
}

func decodeStrictJSON(body []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	// Reject trailing garbage tokens.
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return fmt.Errorf("unexpected trailing JSON data")
	}
	return nil
}

func (s *Server) handleSync(w http.ResponseWriter, r *http.Request) {
	ident, ok := s.authenticate(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "missing or invalid bearer token"})
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxIngestBytes+1))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "failed to read request body"})
		return
	}
	if len(body) > maxIngestBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "payload exceeds 4 MB limit"})
		return
	}

	// Defense-in-depth: reject payloads containing recognizable secret material.
	if redact.Text(string(body)) != string(body) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "payload rejected: potential secret detected"})
		return
	}

	var payload syncclient.SyncPayload
	if err := decodeStrictJSON(body, &payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("strict allowlist violation: %v", err)})
		return
	}
	if payload.SchemaVersion != "1" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unsupported schema_version (expected \"1\")"})
		return
	}
	if strings.TrimSpace(payload.OrgID) == "" || payload.OrgID != ident.OrgID {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "cross-org access denied"})
		return
	}

	s.mu.Lock()
	od := s.ensureOrgLocked(ident.OrgID)
	for _, c := range payload.Calls {
		od.calls = append(od.calls, storedCall{
			MemberID: payload.MemberID,
			Call:     c,
		})
	}
	for _, cs := range payload.CanarySummaries {
		od.alerts = append(od.alerts, CanaryAlert{
			RunID:        cs.RunID,
			SuiteName:    cs.SuiteName,
			SuiteSHA256:  cs.SuiteSHA256,
			Model:        cs.Model,
			PassCount:    cs.PassCount,
			FailCount:    cs.FailCount,
			SkippedCount: cs.SkippedCount,
			BudgetHit:    cs.BudgetHit,
			CostND:       cs.CostND,
			DurationMS:   cs.DurationMS,
			Status:       cs.Status,
			CreatedAt:    cs.CreatedAt,
		})
	}
	od.bundles = append(od.bundles, payload.PolicyBundles...)
	od.audit = append(od.audit, AuditEvent{
		TS:     time.Now().UTC().Format(time.RFC3339Nano),
		OrgID:  ident.OrgID,
		Actor:  ident.Label,
		Role:   ident.Role,
		Action: "sync_ingest",
		Detail: fmt.Sprintf("calls=%d canaries=%d bundles=%d member=%s", len(payload.Calls), len(payload.CanarySummaries), len(payload.PolicyBundles), payload.MemberID),
	})
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"org_id":           ident.OrgID,
		"calls_ingested":   len(payload.Calls),
		"canaries_stored":  len(payload.CanarySummaries),
		"token_markup_pct": TokenMarkupPct,
	})
}

func (s *Server) handleOrgSpend(w http.ResponseWriter, r *http.Request) {
	ident, ok := s.authenticate(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "missing or invalid bearer token"})
		return
	}
	orgID := r.PathValue("org")
	if orgID == "" || orgID != ident.OrgID {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "cross-org access denied"})
		return
	}

	s.mu.RLock()
	od := s.orgs[orgID]
	var calls []storedCall
	var alerts []CanaryAlert
	if od != nil {
		calls = append([]storedCall(nil), od.calls...)
		alerts = append([]CanaryAlert(nil), od.alerts...)
	}
	s.mu.RUnlock()

	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "csv" {
		var buf bytes.Buffer
		cw := csv.NewWriter(&buf)
		_ = cw.Write([]string{"org_id", "member_id", "session_id", "ts", "provider", "model", "requested_model", "routed_reason", "input_tokens", "output_tokens", "cache_read_tokens", "cache_write_tokens", "reasoning_tokens", "cost_nd", "usage_source", "pricing_source", "pricing_version", "breaker_state", "blocked_reason", "token_markup_pct"})
		for _, sc := range calls {
			c := sc.Call
			_ = cw.Write([]string{
				orgID, sc.MemberID, c.SessionID, c.TS, c.Provider, c.Model, c.RequestedModel, c.RoutedReason,
				strconv.FormatInt(c.InputTokens, 10),
				strconv.FormatInt(c.OutputTokens, 10),
				strconv.FormatInt(c.CacheReadTokens, 10),
				strconv.FormatInt(c.CacheWriteTokens, 10),
				strconv.FormatInt(c.ReasoningTokens, 10),
				strconv.FormatInt(c.CostND, 10),
				c.UsageSource, c.PricingSource, c.PricingVersion, c.BreakerState, c.BlockedReason,
				"0",
			})
		}
		cw.Flush()
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-spend.csv"`, orgID))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(buf.Bytes())
		return
	}

	type pmRow struct {
		Provider string `json:"provider"`
		Model    string `json:"model"`
		Calls    int64  `json:"calls"`
		CostND   int64  `json:"cost_nd"`
	}
	type memberRow struct {
		MemberID string `json:"member_id"`
		Calls    int64  `json:"calls"`
		CostND   int64  `json:"cost_nd"`
	}

	pmMap := map[string]*pmRow{}
	mMap := map[string]*memberRow{}
	var totalCostND, totalCalls, blockedCalls int64

	for _, sc := range calls {
		c := sc.Call
		if c.BlockedReason != "" {
			blockedCalls++
			continue
		}
		totalCalls++
		totalCostND += c.CostND
		pk := c.Provider + "/" + c.Model
		if pmMap[pk] == nil {
			pmMap[pk] = &pmRow{Provider: c.Provider, Model: c.Model}
		}
		pmMap[pk].Calls++
		pmMap[pk].CostND += c.CostND

		mid := sc.MemberID
		if mid == "" {
			mid = "anonymous"
		}
		if mMap[mid] == nil {
			mMap[mid] = &memberRow{MemberID: mid}
		}
		mMap[mid].Calls++
		mMap[mid].CostND += c.CostND
	}

	byPM := make([]pmRow, 0, len(pmMap))
	for _, r := range pmMap {
		byPM = append(byPM, *r)
	}
	sort.Slice(byPM, func(i, j int) bool { return byPM[i].CostND > byPM[j].CostND })

	byMember := make([]memberRow, 0, len(mMap))
	for _, r := range mMap {
		byMember = append(byMember, *r)
	}
	sort.Slice(byMember, func(i, j int) bool { return byMember[i].CostND > byMember[j].CostND })

	if alerts == nil {
		alerts = []CanaryAlert{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"schema_version":       "1",
		"org_id":               orgID,
		"billing_model":        BillingModel,
		"seat_price_usd_range": fmt.Sprintf("%d-%d", SeatPriceUSDMin, SeatPriceUSDMax),
		"token_markup_pct":     TokenMarkupPct,
		"total_cost_nd":        totalCostND,
		"total_calls":          totalCalls,
		"blocked_calls":        blockedCalls,
		"by_provider_model":    byPM,
		"by_member":            byMember,
		"canary_alerts":        alerts,
	})
}

func (s *Server) handleOrgBundle(w http.ResponseWriter, r *http.Request) {
	ident, ok := s.authenticate(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "missing or invalid bearer token"})
		return
	}
	orgID := r.PathValue("org")
	if orgID == "" || orgID != ident.OrgID {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "cross-org access denied"})
		return
	}
	s.mu.RLock()
	od := s.orgs[orgID]
	var b *StoredBundle
	if od != nil && od.bundle != nil {
		cp := *od.bundle
		b = &cp
	}
	s.mu.RUnlock()

	if b == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "no signed policy bundle published for org"})
		return
	}
	if r.URL.Query().Get("sig") == "1" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(b.Sig)
		return
	}
	if strings.EqualFold(r.URL.Query().Get("format"), "json") {
		writeJSON(w, http.StatusOK, map[string]any{
			"schema_version": "1",
			"org_id":         orgID,
			"bundle_yaml":    string(b.YAML),
			"signature":      string(b.Sig),
		})
		return
	}
	w.Header().Set("Content-Type", "application/x-yaml")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b.YAML)
}

func (s *Server) handleCanaryAlerts(w http.ResponseWriter, r *http.Request) {
	ident, ok := s.authenticate(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "missing or invalid bearer token"})
		return
	}
	orgID := r.PathValue("org")
	if orgID == "" || orgID != ident.OrgID {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "cross-org access denied"})
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 256*1024+1))
	if err != nil || len(body) > 256*1024 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid or oversized alert payload"})
		return
	}
	if redact.Text(string(body)) != string(body) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "alert rejected: potential secret detected"})
		return
	}
	var alert CanaryAlert
	if err := decodeStrictJSON(body, &alert); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("strict metadata-only alert violation: %v", err)})
		return
	}
	if alert.RunID == "" || alert.Model == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "run_id and model are required"})
		return
	}
	if alert.CreatedAt == "" {
		alert.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}

	s.mu.Lock()
	od := s.ensureOrgLocked(orgID)
	od.alerts = append(od.alerts, alert)
	od.audit = append(od.audit, AuditEvent{
		TS:     time.Now().UTC().Format(time.RFC3339Nano),
		OrgID:  orgID,
		Actor:  ident.Label,
		Role:   ident.Role,
		Action: "canary_alert",
		Detail: fmt.Sprintf("run_id=%s model=%s status=%s fail=%d", alert.RunID, alert.Model, alert.Status, alert.FailCount),
	})
	s.mu.Unlock()

	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "run_id": alert.RunID})
}

func (s *Server) handleAuditLog(w http.ResponseWriter, r *http.Request) {
	ident, ok := s.authenticate(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "missing or invalid bearer token"})
		return
	}
	orgID := r.PathValue("org")
	if orgID == "" || orgID != ident.OrgID {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "cross-org access denied"})
		return
	}
	if ident.Role != RoleAdmin {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "admin role required"})
		return
	}
	s.mu.RLock()
	od := s.orgs[orgID]
	var events []AuditEvent
	if od != nil {
		events = append([]AuditEvent(nil), od.audit...)
	}
	s.mu.RUnlock()
	if events == nil {
		events = []AuditEvent{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"schema_version": "1",
		"org_id":         orgID,
		"events":         events,
	})
}
