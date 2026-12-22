package store

import (
	"database/sql"
	"fmt"
	"time"
)

// CanaryRun represents a row in canary_runs (schema v2).
type CanaryRun struct {
	ID           string `json:"id"`
	SuiteName    string `json:"suite_name"`
	SuiteSHA256  string `json:"suite_sha256"`
	Model        string `json:"model"`
	ModelsJSON   string `json:"models_json"`
	GitSHA       string `json:"git_sha"`
	PassCount    int    `json:"pass_count"`
	FailCount    int    `json:"fail_count"`
	SkippedCount int    `json:"skipped_count"`
	BudgetHit    bool   `json:"budget_hit"`
	CostND       int64  `json:"cost_nd"`
	DurationMS   int64  `json:"duration_ms"`
	Status       string `json:"status"` // passed|failed|budget_exceeded
	CreatedAt    string `json:"created_at"`
}

// CanaryCaseResult represents a row in canary_case_results (schema v2).
type CanaryCaseResult struct {
	ID             string  `json:"id"`
	RunID          string  `json:"run_id"`
	CaseID         string  `json:"case_id"`
	Model          string  `json:"model"`
	ExecMode       string  `json:"exec_mode"`
	TrialsRun      int     `json:"trials_run"`
	TrialsPassed   int     `json:"trials_passed"`
	PassRate       float64 `json:"pass_rate"`
	PassRateMin    float64 `json:"pass_rate_min"`
	Passed         bool    `json:"passed"`
	CostND         int64   `json:"cost_nd"`
	Calls          int64   `json:"calls"`
	InputTokens    int64   `json:"input_tokens"`
	OutputTokens   int64   `json:"output_tokens"`
	DurationMS     int64   `json:"duration_ms"`
	AssertionsJSON string  `json:"assertions_json"`
	ErrorMessage   string  `json:"error_message"`
	FilesTouched   string  `json:"files_touched"`
}

// PricingVersion represents a row in pricing_versions.
type PricingVersion struct {
	Version       string `json:"version"`
	EffectiveDate string `json:"effective_date"`
	SourcePath    string `json:"source_path"`
	LoadedAt      string `json:"loaded_at"`
	SigVerified   bool   `json:"sig_verified"`
	KeyID         string `json:"key_id,omitempty"`
	SHA256        string `json:"sha256,omitempty"`
}

// SchemaVersion returns the highest applied migration version.
func (s *Store) SchemaVersion() (int, error) {
	var v int
	err := s.db.QueryRow("SELECT COALESCE(MAX(version), 0) FROM schema_migrations").Scan(&v)
	return v, err
}

// CreateCanaryRun persists a canary run and its case results atomically.
func (s *Store) CreateCanaryRun(run CanaryRun, results []CanaryCaseResult) error {
	if run.CreatedAt == "" {
		run.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	budgetInt := 0
	if run.BudgetHit {
		budgetInt = 1
	}
	if _, err := tx.Exec(
		`INSERT INTO canary_runs(id, suite_name, suite_sha256, model, models_json, git_sha,
		                         pass_count, fail_count, skipped_count, budget_hit, cost_nd,
		                         duration_ms, status, created_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		run.ID, run.SuiteName, run.SuiteSHA256, run.Model, run.ModelsJSON, run.GitSHA,
		run.PassCount, run.FailCount, run.SkippedCount, budgetInt, run.CostND,
		run.DurationMS, run.Status, run.CreatedAt,
	); err != nil {
		return err
	}

	stmt, err := tx.Prepare(
		`INSERT INTO canary_case_results(id, run_id, case_id, model, exec_mode, trials_run, trials_passed,
		                                 pass_rate, pass_rate_min, passed, cost_nd, calls, input_tokens,
		                                 output_tokens, duration_ms, assertions_json, error_message, files_touched)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
	)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, r := range results {
		passedInt := 0
		if r.Passed {
			passedInt = 1
		}
		if _, err := stmt.Exec(
			r.ID, run.ID, r.CaseID, r.Model, r.ExecMode, r.TrialsRun, r.TrialsPassed,
			r.PassRate, r.PassRateMin, passedInt, r.CostND, r.Calls, r.InputTokens,
			r.OutputTokens, r.DurationMS, r.AssertionsJSON, r.ErrorMessage, r.FilesTouched,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// GetCanaryRun fetches a canary run by exact ID or unique prefix match (>=4 chars).
func (s *Store) GetCanaryRun(idOrPrefix string) (*CanaryRun, error) {
	scanRun := func(row interface{ Scan(...any) error }) (*CanaryRun, error) {
		var r CanaryRun
		var budgetInt int
		err := row.Scan(
			&r.ID, &r.SuiteName, &r.SuiteSHA256, &r.Model, &r.ModelsJSON, &r.GitSHA,
			&r.PassCount, &r.FailCount, &r.SkippedCount, &budgetInt, &r.CostND,
			&r.DurationMS, &r.Status, &r.CreatedAt,
		)
		if err != nil {
			return nil, err
		}
		r.BudgetHit = budgetInt == 1
		return &r, nil
	}

	r, err := scanRun(s.db.QueryRow(
		`SELECT id, suite_name, suite_sha256, model, models_json, git_sha,
		        pass_count, fail_count, skipped_count, budget_hit, cost_nd,
		        duration_ms, status, created_at
		 FROM canary_runs WHERE id = ?`, idOrPrefix,
	))
	if err == sql.ErrNoRows && len(idOrPrefix) >= 4 {
		rows, qerr := s.db.Query(
			`SELECT id, suite_name, suite_sha256, model, models_json, git_sha,
			        pass_count, fail_count, skipped_count, budget_hit, cost_nd,
			        duration_ms, status, created_at
			 FROM canary_runs WHERE id LIKE ? LIMIT 2`, idOrPrefix+"%",
		)
		if qerr != nil {
			return nil, qerr
		}
		defer rows.Close()
		var matches []*CanaryRun
		for rows.Next() {
			mr, serr := scanRun(rows)
			if serr != nil {
				return nil, serr
			}
			matches = append(matches, mr)
		}
		if len(matches) == 1 {
			return matches[0], nil
		}
		if len(matches) > 1 {
			return nil, fmt.Errorf("ambiguous canary run prefix %q", idOrPrefix)
		}
	}
	if err != nil {
		return nil, err
	}
	return r, nil
}

// GetCanaryCaseResults returns all case results for a canary run.
func (s *Store) GetCanaryCaseResults(runID string) ([]CanaryCaseResult, error) {
	rows, err := s.db.Query(
		`SELECT id, run_id, case_id, model, exec_mode, trials_run, trials_passed,
		        pass_rate, pass_rate_min, passed, cost_nd, calls, input_tokens,
		        output_tokens, duration_ms, assertions_json, error_message, files_touched
		 FROM canary_case_results WHERE run_id = ? ORDER BY model ASC, case_id ASC`, runID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CanaryCaseResult
	for rows.Next() {
		var r CanaryCaseResult
		var passedInt int
		if err := rows.Scan(
			&r.ID, &r.RunID, &r.CaseID, &r.Model, &r.ExecMode, &r.TrialsRun, &r.TrialsPassed,
			&r.PassRate, &r.PassRateMin, &passedInt, &r.CostND, &r.Calls, &r.InputTokens,
			&r.OutputTokens, &r.DurationMS, &r.AssertionsJSON, &r.ErrorMessage, &r.FilesTouched,
		); err != nil {
			return nil, err
		}
		r.Passed = passedInt == 1
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListCanaryRuns returns the most recent canary runs.
func (s *Store) ListCanaryRuns(limit int) ([]CanaryRun, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.Query(
		`SELECT id, suite_name, suite_sha256, model, models_json, git_sha,
		        pass_count, fail_count, skipped_count, budget_hit, cost_nd,
		        duration_ms, status, created_at
		 FROM canary_runs ORDER BY created_at DESC LIMIT ?`, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CanaryRun
	for rows.Next() {
		var r CanaryRun
		var budgetInt int
		if err := rows.Scan(
			&r.ID, &r.SuiteName, &r.SuiteSHA256, &r.Model, &r.ModelsJSON, &r.GitSHA,
			&r.PassCount, &r.FailCount, &r.SkippedCount, &budgetInt, &r.CostND,
			&r.DurationMS, &r.Status, &r.CreatedAt,
		); err != nil {
			return nil, err
		}
		r.BudgetHit = budgetInt == 1
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListPricingVersions returns recorded pricing versions newest first.
func (s *Store) ListPricingVersions() ([]PricingVersion, error) {
	rows, err := s.db.Query(
		`SELECT version, effective_date, source_path, loaded_at, sig_verified, key_id, sha256
		 FROM pricing_versions ORDER BY loaded_at DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PricingVersion
	for rows.Next() {
		var pv PricingVersion
		var sigInt int
		if err := rows.Scan(&pv.Version, &pv.EffectiveDate, &pv.SourcePath, &pv.LoadedAt, &sigInt, &pv.KeyID, &pv.SHA256); err != nil {
			return nil, err
		}
		pv.SigVerified = sigInt == 1
		out = append(out, pv)
	}
	return out, rows.Err()
}
