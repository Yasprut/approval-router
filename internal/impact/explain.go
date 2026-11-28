package impact

import (
	"approvalrouter/internal/availability"
	"approvalrouter/internal/pbac"
	"approvalrouter/internal/route"
	"context"
	"errors"
)

var ErrUnknownScenario = errors.New("scenario does not exist in saved impact report")

type ExplainedSide struct {
	Side
	Diagnostics *pbac.Decision     `json:"diagnostics,omitempty"`
	Trace       *route.SearchTrace `json:"trace,omitempty"`
}
type Explanation struct {
	ReportID     string        `json:"report_id"`
	ResultSHA256 string        `json:"result_sha256"`
	Scenario     Scenario      `json:"scenario"`
	Before       ExplainedSide `json:"before"`
	After        ExplainedSide `json:"after"`
}

func (s Service) Explain(ctx context.Context, id, scenarioID string) (Explanation, error) {
	report, err := s.Fresh(ctx, id)
	if err != nil {
		return Explanation{}, err
	}
	var row *Row
	for i := range report.Rows {
		if report.Rows[i].ID == scenarioID {
			row = &report.Rows[i]
			break
		}
	}
	if row == nil {
		return Explanation{}, ErrUnknownScenario
	}
	absences, err := s.Review.Availability.Pin(ctx)
	if err != nil {
		return Explanation{}, err
	}
	if absences.Revision() != report.AvailabilityRevision {
		return Explanation{}, ErrStaleReport
	}
	if row.Virtual {
		absences, err = absences.WithVirtualAbsences(report.VirtualAbsentUserIDs, availability.Date(report.AvailabilityDate))
		if err != nil {
			return Explanation{}, err
		}
	}
	explain := func(versionID string) (ExplainedSide, error) {
		if versionID == "" {
			return ExplainedSide{Side: Side{Status: "no_active_version"}}, nil
		}
		version, err := s.Review.Catalog.Prepared(ctx, versionID)
		if err != nil {
			return ExplainedSide{}, err
		}
		result, decision, trace, err := s.Review.Calculator.CalculatePinnedTraced(ctx, version, absences, row.Request, report.EvaluatedAt, s.Review.BusinessZone)
		if err != nil {
			if sideStatus(err) == "technical_failure" {
				return ExplainedSide{}, err
			}
			return ExplainedSide{Side: Side{Status: sideStatus(err), Error: err.Error()}}, nil
		}
		status := "unresolved"
		if result.IsReady() {
			status = "ready"
		}
		return ExplainedSide{Side: Side{Status: status, Result: &result}, Diagnostics: &decision, Trace: &trace}, nil
	}
	before, err := explain(report.BaseVersionID)
	if err != nil {
		return Explanation{}, err
	}
	after, err := explain(report.CandidateVersionID)
	if err != nil {
		return Explanation{}, err
	}
	if _, err = s.Fresh(ctx, id); err != nil {
		return Explanation{}, err
	}
	return Explanation{ReportID: id, ResultSHA256: report.ResultSHA256, Scenario: row.Scenario, Before: before, After: after}, nil
}
