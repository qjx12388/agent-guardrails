package canary

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"strings"

	"github.com/agent-guardrails/aguard/internal/pricing"
	"github.com/agent-guardrails/aguard/internal/store"
)

// JUnit XML structs matching standard CI parsers.
type junitTestSuites struct {
	XMLName  xml.Name         `xml:"testsuites"`
	Name     string           `xml:"name,attr"`
	Tests    int              `xml:"tests,attr"`
	Failures int              `xml:"failures,attr"`
	Skipped  int              `xml:"skipped,attr"`
	Time     string           `xml:"time,attr"`
	Suites   []junitTestSuite `xml:"testsuite"`
}

type junitTestSuite struct {
	Name     string          `xml:"name,attr"`
	Tests    int             `xml:"tests,attr"`
	Failures int             `xml:"failures,attr"`
	Skipped  int             `xml:"skipped,attr"`
	Time     string          `xml:"time,attr"`
	Cases    []junitTestCase `xml:"testcase"`
}

type junitTestCase struct {
	ClassName string        `xml:"classname,attr"`
	Name      string        `xml:"name,attr"`
	Time      string        `xml:"time,attr"`
	Failure   *junitFailure `xml:"failure,omitempty"`
}

type junitFailure struct {
	Message string `xml:"message,attr"`
	Type    string `xml:"type,attr"`
	Body    string `xml:",chardata"`
}

// RenderRun formats a canary RunReport in table, json, junit, or md.
func RenderRun(rep *RunReport, format string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "table":
		var sb strings.Builder
		fmt.Fprintf(&sb, "Canary Run %s (suite=%s, status=%s, model=%s)\n",
			rep.Run.ID, rep.Run.SuiteName, rep.Run.Status, rep.Run.Model)
		fmt.Fprintf(&sb, "  passed=%d failed=%d skipped=%d budget_hit=%v cost=%s duration=%dms\n",
			rep.Run.PassCount, rep.Run.FailCount, rep.Run.SkippedCount, rep.Run.BudgetHit,
			pricing.FormatNano(rep.Run.CostND), rep.Run.DurationMS)
		if len(rep.Results) > 0 {
			fmt.Fprintf(&sb, "\n%-22s %-24s %-7s %7s %10s %8s %s\n",
				"CASE", "MODEL", "RESULT", "TRIALS", "COST_USD", "TIME_MS", "DETAIL")
			for _, r := range rep.Results {
				resLabel := "PASS"
				if !r.Passed {
					resLabel = "FAIL"
				}
				detail := ""
				if r.ErrorMessage != "" {
					detail = r.ErrorMessage
				}
				fmt.Fprintf(&sb, "%-22s %-24s %-7s %3d/%-3d %10s %8d %s\n",
					r.CaseID, r.Model, resLabel, r.TrialsPassed, r.TrialsRun,
					pricing.FormatNano(r.CostND), r.DurationMS, detail)
			}
		}
		return sb.String(), nil

	case "json":
		b, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return "", err
		}
		return string(b) + "\n", nil

	case "junit":
		ts := junitTestSuite{
			Name:     rep.Run.SuiteName,
			Tests:    len(rep.Results),
			Failures: rep.Run.FailCount,
			Skipped:  rep.Run.SkippedCount,
			Time:     fmt.Sprintf("%.3f", float64(rep.Run.DurationMS)/1000.0),
		}
		for _, r := range rep.Results {
			tc := junitTestCase{
				ClassName: r.Model,
				Name:      r.CaseID,
				Time:      fmt.Sprintf("%.3f", float64(r.DurationMS)/1000.0),
			}
			if !r.Passed {
				failType := "assertion_failure"
				if rep.Run.BudgetHit {
					failType = "budget_exceeded"
				}
				msg := r.ErrorMessage
				if msg == "" {
					msg = fmt.Sprintf("pass rate %.2f below minimum %.2f", r.PassRate, r.PassRateMin)
				}
				tc.Failure = &junitFailure{
					Message: msg,
					Type:    failType,
					Body:    fmt.Sprintf("trials=%d/%d cost=%s assertions=%s", r.TrialsPassed, r.TrialsRun, pricing.FormatNano(r.CostND), r.AssertionsJSON),
				}
			}
			ts.Cases = append(ts.Cases, tc)
		}
		root := junitTestSuites{
			Name:     "aguard-canary",
			Tests:    ts.Tests,
			Failures: ts.Failures,
			Skipped:  ts.Skipped,
			Time:     ts.Time,
			Suites:   []junitTestSuite{ts},
		}
		out, err := xml.MarshalIndent(root, "", "  ")
		if err != nil {
			return "", err
		}
		return xml.Header + string(out) + "\n", nil

	case "md", "markdown":
		var sb strings.Builder
		fmt.Fprintf(&sb, "## Canary Run `%s` (%s)\n\n", rep.Run.ID, rep.Run.Status)
		fmt.Fprintf(&sb, "- **Suite:** `%s` (`%s`)\n", rep.Run.SuiteName, shortSHA(rep.Run.SuiteSHA256))
		fmt.Fprintf(&sb, "- **Model(s):** `%s`\n", rep.Run.Model)
		fmt.Fprintf(&sb, "- **Summary:** %d passed, %d failed, %d skipped | Cost: `%s` | Duration: `%dms` | Budget Hit: `%v`\n\n",
			rep.Run.PassCount, rep.Run.FailCount, rep.Run.SkippedCount,
			pricing.FormatNano(rep.Run.CostND), rep.Run.DurationMS, rep.Run.BudgetHit)
		sb.WriteString("| Case | Model | Result | Trials | Cost | Duration | Detail |\n")
		sb.WriteString("| :--- | :--- | :---: | :---: | ---: | ---: | :--- |\n")
		for _, r := range rep.Results {
			resLabel := "PASS"
			if !r.Passed {
				resLabel = "FAIL"
			}
			detail := strings.ReplaceAll(r.ErrorMessage, "|", `\|`)
			fmt.Fprintf(&sb, "| `%s` | `%s` | %s | %d/%d | %s | %dms | %s |\n",
				r.CaseID, r.Model, resLabel, r.TrialsPassed, r.TrialsRun,
				pricing.FormatNano(r.CostND), r.DurationMS, detail)
		}
		return sb.String(), nil

	default:
		return "", fmt.Errorf("unsupported format %q (expected table, json, junit, or md)", format)
	}
}

// DiffCaseEntry represents one case comparison between two canary runs.
type DiffCaseEntry struct {
	CaseID          string  `json:"case_id"`
	Model           string  `json:"model"`
	OtherModel      string  `json:"other_model,omitempty"`
	Status          string  `json:"status"` // regression|improved|unchanged_pass|unchanged_fail|added|removed|model_changed
	Run1Passed      bool    `json:"run1_passed"`
	Run2Passed      bool    `json:"run2_passed"`
	Run1PassRate    float64 `json:"run1_pass_rate"`
	Run2PassRate    float64 `json:"run2_pass_rate"`
	CostDeltaND     int64   `json:"cost_delta_nd"`
	DurationDeltaMS int64   `json:"duration_delta_ms"`
}

// DiffReport summarizes drift between run1 (baseline) and run2 (candidate).
type DiffReport struct {
	SchemaVersion        string          `json:"schema_version"`
	Run1ID               string          `json:"run1_id"`
	Run2ID               string          `json:"run2_id"`
	Run1Model            string          `json:"run1_model"`
	Run2Model            string          `json:"run2_model"`
	Regressions          int             `json:"regressions"`
	Improvements         int             `json:"improvements"`
	UnchangedPass        int             `json:"unchanged_pass"`
	UnchangedFail        int             `json:"unchanged_fail"`
	TotalCostDeltaND     int64           `json:"total_cost_delta_nd"`
	TotalDurationDeltaMS int64           `json:"total_duration_delta_ms"`
	Cases                []DiffCaseEntry `json:"cases"`
}

// DiffRuns compares run1 (baseline) against run2 (candidate), flagging pass->fail
// on the same pinned model ID as a regression and fail->pass as improved.
func DiffRuns(r1 *store.CanaryRun, c1 []store.CanaryCaseResult, r2 *store.CanaryRun, c2 []store.CanaryCaseResult) *DiffReport {
	type key struct {
		caseID string
		model  string
	}
	m1 := make(map[key]store.CanaryCaseResult, len(c1))
	m2 := make(map[key]store.CanaryCaseResult, len(c2))
	byCase1 := make(map[string][]store.CanaryCaseResult)
	byCase2 := make(map[string][]store.CanaryCaseResult)

	for _, r := range c1 {
		m1[key{r.CaseID, r.Model}] = r
		byCase1[r.CaseID] = append(byCase1[r.CaseID], r)
	}
	for _, r := range c2 {
		m2[key{r.CaseID, r.Model}] = r
		byCase2[r.CaseID] = append(byCase2[r.CaseID], r)
	}

	rep := &DiffReport{
		SchemaVersion:        "1",
		Run1ID:               r1.ID,
		Run2ID:               r2.ID,
		Run1Model:            r1.Model,
		Run2Model:            r2.Model,
		TotalCostDeltaND:     r2.CostND - r1.CostND,
		TotalDurationDeltaMS: r2.DurationMS - r1.DurationMS,
	}

	seen := make(map[key]bool)
	for _, a := range c1 {
		k := key{a.CaseID, a.Model}
		seen[k] = true
		if b, ok := m2[k]; ok {
			entry := DiffCaseEntry{
				CaseID:          a.CaseID,
				Model:           a.Model,
				Run1Passed:      a.Passed,
				Run2Passed:      b.Passed,
				Run1PassRate:    a.PassRate,
				Run2PassRate:    b.PassRate,
				CostDeltaND:     b.CostND - a.CostND,
				DurationDeltaMS: b.DurationMS - a.DurationMS,
			}
			switch {
			case a.Passed && !b.Passed:
				entry.Status = "regression"
				rep.Regressions++
			case !a.Passed && b.Passed:
				entry.Status = "improved"
				rep.Improvements++
			case a.Passed && b.Passed:
				entry.Status = "unchanged_pass"
				rep.UnchangedPass++
			default:
				entry.Status = "unchanged_fail"
				rep.UnchangedFail++
			}
			rep.Cases = append(rep.Cases, entry)
			continue
		}
		// If same case exists in run2 under a different model, report model_changed.
		if alts := byCase2[a.CaseID]; len(alts) == 1 && len(byCase1[a.CaseID]) == 1 {
			b := alts[0]
			seen[key{b.CaseID, b.Model}] = true
			rep.Cases = append(rep.Cases, DiffCaseEntry{
				CaseID:          a.CaseID,
				Model:           b.Model,
				OtherModel:      a.Model,
				Status:          "model_changed",
				Run1Passed:      a.Passed,
				Run2Passed:      b.Passed,
				Run1PassRate:    a.PassRate,
				Run2PassRate:    b.PassRate,
				CostDeltaND:     b.CostND - a.CostND,
				DurationDeltaMS: b.DurationMS - a.DurationMS,
			})
			continue
		}
		rep.Cases = append(rep.Cases, DiffCaseEntry{
			CaseID:       a.CaseID,
			Model:        a.Model,
			Status:       "removed",
			Run1Passed:   a.Passed,
			Run1PassRate: a.PassRate,
		})
	}
	for _, b := range c2 {
		k := key{b.CaseID, b.Model}
		if seen[k] {
			continue
		}
		rep.Cases = append(rep.Cases, DiffCaseEntry{
			CaseID:       b.CaseID,
			Model:        b.Model,
			Status:       "added",
			Run2Passed:   b.Passed,
			Run2PassRate: b.PassRate,
		})
	}
	return rep
}

// RenderDiff formats a DiffReport in table, json, or md.
func RenderDiff(d *DiffReport, format string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "table":
		var sb strings.Builder
		fmt.Fprintf(&sb, "Canary Diff %s -> %s\n", d.Run1ID, d.Run2ID)
		fmt.Fprintf(&sb, "  models: %s -> %s\n", d.Run1Model, d.Run2Model)
		fmt.Fprintf(&sb, "  regressions=%d improvements=%d unchanged_pass=%d unchanged_fail=%d cost_delta=%s latency_delta=%+dms\n",
			d.Regressions, d.Improvements, d.UnchangedPass, d.UnchangedFail,
			formatSignedNano(d.TotalCostDeltaND), d.TotalDurationDeltaMS)
		if len(d.Cases) > 0 {
			fmt.Fprintf(&sb, "\n%-22s %-24s %-15s %10s %10s\n", "CASE", "MODEL", "STATUS", "COST_DELTA", "LAT_DELTA")
			for _, c := range d.Cases {
				fmt.Fprintf(&sb, "%-22s %-24s %-15s %10s %+8dms\n",
					c.CaseID, c.Model, c.Status, formatSignedNano(c.CostDeltaND), c.DurationDeltaMS)
			}
		}
		return sb.String(), nil

	case "json":
		b, err := json.MarshalIndent(d, "", "  ")
		if err != nil {
			return "", err
		}
		return string(b) + "\n", nil

	case "md", "markdown":
		var sb strings.Builder
		fmt.Fprintf(&sb, "## Canary Diff `%s` → `%s`\n\n", d.Run1ID, d.Run2ID)
		fmt.Fprintf(&sb, "- **Models:** `%s` → `%s`\n", d.Run1Model, d.Run2Model)
		fmt.Fprintf(&sb, "- **Summary:** %d regression(s), %d improved, %d unchanged pass, %d unchanged fail\n",
			d.Regressions, d.Improvements, d.UnchangedPass, d.UnchangedFail)
		fmt.Fprintf(&sb, "- **Deltas:** Cost `%s` | Latency `%+dms`\n\n",
			formatSignedNano(d.TotalCostDeltaND), d.TotalDurationDeltaMS)
		sb.WriteString("| Case | Model | Status | Run1 | Run2 | Cost Δ | Latency Δ |\n")
		sb.WriteString("| :--- | :--- | :--- | :---: | :---: | ---: | ---: |\n")
		for _, c := range d.Cases {
			r1 := passLabel(c.Run1Passed)
			r2 := passLabel(c.Run2Passed)
			fmt.Fprintf(&sb, "| `%s` | `%s` | `%s` | %s | %s | %s | %+dms |\n",
				c.CaseID, c.Model, c.Status, r1, r2, formatSignedNano(c.CostDeltaND), c.DurationDeltaMS)
		}
		return sb.String(), nil

	default:
		return "", fmt.Errorf("unsupported format %q (expected table, json, or md)", format)
	}
}

func passLabel(ok bool) string {
	if ok {
		return "PASS"
	}
	return "FAIL"
}

func formatSignedNano(nd int64) string {
	if nd > 0 {
		return "+" + pricing.FormatNano(nd)
	}
	return pricing.FormatNano(nd)
}

func shortSHA(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}
