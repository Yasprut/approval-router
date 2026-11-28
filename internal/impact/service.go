package impact

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"approvalrouter/internal/availability"
	"approvalrouter/internal/catalog"
	"approvalrouter/internal/catalogpg"
	"approvalrouter/internal/review"
	"approvalrouter/internal/route"
	"approvalrouter/internal/routediff"
)

const ReportVersion = 1
const AnalysisTimeout = 20 * time.Second
const ResultBudget = 7 << 20 // Leave space for metadata under the storage bound.

type Input struct {
	CandidateVersionID   string   `json:"candidate_version_id"`
	RequesterID          string   `json:"requester_id"`
	MaxScenarios         int      `json:"max_scenarios,omitempty"`
	VirtualAbsentUserIDs []string `json:"virtual_absent_user_ids,omitempty"`
	FocusResourceIDs     []string `json:"focus_resource_ids,omitempty"`
}
type Side struct {
	Status string        `json:"status"`
	Result *route.Result `json:"result,omitempty"`
	Error  string        `json:"error,omitempty"`
}
type Row struct {
	Scenario
	Before     Side                 `json:"before"`
	After      Side                 `json:"after"`
	Difference routediff.Difference `json:"difference"`
	Failed     bool                 `json:"failed"`
}
type Report struct {
	FormatVersion        int       `json:"format_version"`
	ID                   string    `json:"id"`
	CandidateVersionID   string    `json:"candidate_version_id"`
	CandidateSHA256      string    `json:"candidate_sha256"`
	BaseVersionID        string    `json:"base_version_id"`
	BaseSHA256           string    `json:"base_sha256"`
	DraftID              string    `json:"draft_id,omitempty"`
	DraftRevision        int64     `json:"draft_revision,omitempty"`
	AvailabilityRevision uint64    `json:"availability_revision"`
	AvailabilityDate     string    `json:"availability_date"`
	EvaluatedAt          time.Time `json:"evaluated_at"`
	VirtualAbsentUserIDs []string  `json:"virtual_absent_user_ids"`
	FocusResourceIDs     []string  `json:"focus_resource_ids,omitempty"`
	ComparisonVersion    int       `json:"comparison_version"`
	Plan                 Plan      `json:"plan"`
	Rows                 []Row     `json:"rows"`
	Complete             bool      `json:"complete"`
	Completed            int       `json:"completed"`
	Failed               int       `json:"failed"`
	Skipped              int       `json:"skipped"`
	IncompleteReason     string    `json:"incomplete_reason,omitempty"`
	ElapsedMillis        int64     `json:"elapsed_millis"`
	ResultSHA256         string    `json:"result_sha256,omitempty"` // digest of persisted bytes, excluding this field
	ScopeAccountID       string    `json:"scope_account_id,omitempty"`
	StaleReasons         []string  `json:"stale_reasons,omitempty"` // live freshness, never rewrites saved bytes
}
type Service struct {
	Review  review.Service
	Timeout time.Duration
	// Only the planning projection is restricted. Calculations retain full snapshots.
	PlanProjection func(catalog.Graph) catalog.Graph
	ScopeAccountID string
}

func (s Service) now() time.Time {
	if s.Review.Now != nil {
		return s.Review.Now()
	}
	return time.Now()
}
func decodeGraph(v catalogpg.Version) (catalog.Graph, error) {
	var g catalog.Graph
	err := json.Unmarshal(v.SnapshotJSON, &g)
	return g, err
}
func sideStatus(err error) string {
	switch {
	case errors.Is(err, catalog.ErrUnknownResource):
		return "resource_removed"
	case errors.Is(err, catalog.ErrAccessTypeUnavailable):
		return "access_unavailable"
	case errors.Is(err, catalog.ErrResourceNotRequestable):
		return "not_requestable"
	case errors.Is(err, route.ErrUnknownRequester):
		return "requester_unavailable"
	default:
		return "technical_failure"
	}
}
func (s Service) calculate(ctx context.Context, snapshot catalogpg.Snapshot, absences availability.Snapshot, request route.Request, at time.Time) (Side, bool) {
	if snapshot.Metadata().ID == "" {
		return Side{Status: "no_active_version"}, false
	}
	result, err := s.Review.Calculator.CalculateSnapshot(ctx, snapshot, absences, request, at, s.Review.BusinessZone)
	if err != nil {
		status := sideStatus(err)
		return Side{Status: status, Error: err.Error()}, status == "technical_failure"
	}
	status := "unresolved"
	if result.IsReady() {
		status = "ready"
	}
	return Side{Status: status, Result: &result}, false
}
func compact(side *Side) {
	if side.Result == nil {
		return
	}
	for i := range side.Result.Ready {
		for j := range side.Result.Ready[i].Tasks {
			side.Result.Ready[i].Tasks[j].Evidence = nil
		}
	}
}
func (s Service) Analyze(parent context.Context, input Input) (Report, error) {
	started := time.Now()
	timeout := s.Timeout
	if timeout == 0 {
		timeout = AnalysisTimeout
	}
	if timeout < 0 || timeout > AnalysisTimeout {
		return Report{}, route.ErrInvalidRequest
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	if input.MaxScenarios == 0 {
		input.MaxScenarios = MaxScenarios
	}
	if input.MaxScenarios < 1 || input.MaxScenarios > MaxScenarios || len(input.VirtualAbsentUserIDs) > 32 {
		return Report{}, route.ErrInvalidRequest
	}
	if s.Review.BusinessZone == nil || s.Review.Catalog == nil || s.Review.Availability == nil {
		return Report{}, route.ErrInvalidRequest
	}
	candidate, err := s.Review.Catalog.PreparedSnapshot(ctx, input.CandidateVersionID)
	if err != nil {
		return Report{}, err
	}
	if err = s.Review.VerifyPrepared(ctx, candidate.Metadata()); err != nil {
		return Report{}, err
	}
	before, err := s.Review.Catalog.PinSnapshot(ctx)
	if err != nil && !errors.Is(err, catalogpg.ErrNoActiveVersion) {
		return Report{}, err
	}
	at := s.now()
	absences, err := s.Review.Availability.Pin(ctx)
	if err != nil {
		return Report{}, err
	}
	afterGraph, err := decodeGraph(candidate.Version())
	if err != nil {
		return Report{}, err
	}
	var beforeGraph catalog.Graph
	if before.Metadata().ID != "" {
		beforeGraph, err = decodeGraph(before.Version())
		if err != nil {
			return Report{}, err
		}
	}
	people := map[string]bool{}
	for _, g := range []catalog.Graph{beforeGraph, afterGraph} {
		for _, p := range g.People {
			people[p.ID] = true
		}
	}
	if !people[input.RequesterID] {
		return Report{}, route.ErrUnknownRequester
	}
	seen := map[string]bool{}
	for _, id := range input.VirtualAbsentUserIDs {
		if !people[id] || seen[id] {
			return Report{}, route.ErrInvalidRequest
		}
		seen[id] = true
	}
	on := at.In(s.Review.BusinessZone).Format(time.DateOnly)
	virtual, err := absences.WithVirtualAbsences(input.VirtualAbsentUserIDs, availability.Date(on))
	if err != nil {
		return Report{}, err
	}
	planBefore, planAfter := beforeGraph, afterGraph
	if s.PlanProjection != nil {
		planBefore, planAfter = s.PlanProjection(beforeGraph), s.PlanProjection(afterGraph)
	}
	plan, err := BuildPlan(planBefore, planAfter, input.RequesterID, input.MaxScenarios, len(input.VirtualAbsentUserIDs) > 0)
	if len(input.FocusResourceIDs) > 0 {
		if len(input.FocusResourceIDs) > 32 {
			return Report{}, route.ErrInvalidRequest
		}
		selected := map[string]bool{}
		for _, id := range input.FocusResourceIDs {
			found := false
			for _, g := range []catalog.Graph{beforeGraph, afterGraph} {
				for _, resource := range g.Resources {
					found = found || resource.ID == id
				}
			}
			if !found || selected[id] {
				return Report{}, route.ErrInvalidRequest
			}
			selected[id] = true
		}
		var allowed []Pair
		for _, pair := range plan.Pairs {
			if selected[pair.ResourceID] {
				allowed = append(allowed, pair.Pair)
			}
		}
		plan, err = BuildPlanForPairs(beforeGraph, afterGraph, input.RequesterID, input.MaxScenarios, len(input.VirtualAbsentUserIDs) > 0, allowed)
	}
	if err != nil {
		return Report{}, err
	}
	// Scenario inputs are retained on rows. Plan metadata describes both the
	// generated universe and omitted scenarios without duplicating every request.
	scenarios := plan.Scenarios
	plan.Scenarios = nil
	report := Report{FormatVersion: ReportVersion, ScopeAccountID: s.ScopeAccountID, CandidateVersionID: input.CandidateVersionID, CandidateSHA256: candidate.Metadata().SnapshotSHA256, BaseVersionID: before.Metadata().ID, BaseSHA256: before.Metadata().SnapshotSHA256,
		AvailabilityRevision: absences.Revision(), AvailabilityDate: on, EvaluatedAt: at, ComparisonVersion: routediff.FormatVersion, VirtualAbsentUserIDs: input.VirtualAbsentUserIDs, Plan: plan, Rows: []Row{}}
	report.FocusResourceIDs = append([]string(nil), input.FocusResourceIDs...)
	source, err := s.Review.Catalog.ReadPreparedSource(ctx, input.CandidateVersionID)
	if err != nil {
		return Report{}, err
	}
	if source != nil {
		report.DraftID = source.DraftID
		report.DraftRevision = source.DraftRevision
	}
	beforeBasis, afterBasis := routediff.NewBasis(beforeGraph), routediff.NewBasis(afterGraph)
	size := 0
	for _, scenario := range scenarios {
		if err := ctx.Err(); err != nil {
			report.IncompleteReason = err.Error()
			break
		}
		availabilityView := absences
		if scenario.Virtual {
			availabilityView = virtual
		}
		row := Row{Scenario: scenario}
		var failedBefore, failedAfter bool
		row.Before, failedBefore = s.calculate(ctx, before, availabilityView, scenario.Request, at)
		row.After, failedAfter = s.calculate(ctx, candidate, availabilityView, scenario.Request, at)
		row.Failed = failedBefore || failedAfter
		if !row.Failed {
			if row.After.Result != nil && row.Before.Result != nil {
				row.Difference = routediff.ComparePrepared(row.Before.Result, *row.After.Result, beforeBasis, afterBasis, scenario.Request.ResourceID)
			} else {
				row.Difference = routediff.Difference{FormatVersion: routediff.FormatVersion, Structural: row.Before.Status != row.After.Status, Changes: []routediff.Change{}}
				if row.Difference.Structural {
					row.Difference.Changes = append(row.Difference.Changes, routediff.Change{Kind: "availability", Before: row.Before.Status, After: row.After.Status})
				}
			}
		}
		compact(&row.Before)
		compact(&row.After)
		for i := range row.Difference.Changes {
			if row.Difference.Changes[i].Task != nil {
				row.Difference.Changes[i].Task.Evidence = nil
			}
		}
		data, err := json.Marshal(row)
		if err != nil {
			return Report{}, err
		}
		if size+len(data) > ResultBudget {
			report.IncompleteReason = "result_size_limit"
			break
		}
		size += len(data)
		report.Rows = append(report.Rows, row)
		if row.Failed {
			report.Failed++
			report.IncompleteReason = "technical_failure"
			break
		}
		report.Completed++
	}
	report.Skipped = plan.TotalScenarios - report.Completed - report.Failed
	report.Complete = report.Completed == plan.TotalScenarios && report.Failed == 0
	if !report.Complete && report.IncompleteReason == "" {
		report.IncompleteReason = "scenario_limit"
	}
	report.ElapsedMillis = time.Since(started).Milliseconds()
	if err := parent.Err(); err != nil {
		return Report{}, err
	} // Client cancellation is technical failure, not successful research.
	identifier := make([]byte, 16)
	if _, err = rand.Read(identifier); err != nil {
		return Report{}, err
	}
	report.ID = hex.EncodeToString(identifier)
	data, err := json.Marshal(report)
	if err != nil {
		return Report{}, err
	}
	report.ResultSHA256, err = s.Review.Catalog.SaveImpact(parent, report.ID, data)
	if err != nil {
		return Report{}, err
	}
	report.StaleReasons, err = s.freshness(parent, report)
	return report, err
}
func (s Service) freshness(ctx context.Context, r Report) ([]string, error) {
	reasons := []string{}
	active, err := s.Review.Catalog.PinSnapshot(ctx)
	if err != nil && !errors.Is(err, catalogpg.ErrNoActiveVersion) {
		return nil, err
	}
	if active.Metadata().ID != r.BaseVersionID || active.Metadata().SnapshotSHA256 != r.BaseSHA256 {
		reasons = append(reasons, "active_version_changed")
	}
	candidate, err := s.Review.Catalog.Prepared(ctx, r.CandidateVersionID)
	if err != nil {
		return nil, err
	}
	if candidate.SnapshotSHA256 != r.CandidateSHA256 {
		reasons = append(reasons, "candidate_changed")
	}
	a, err := s.Review.Availability.Pin(ctx)
	if err != nil {
		return nil, err
	}
	if a.Revision() != r.AvailabilityRevision {
		reasons = append(reasons, "availability_changed")
	}
	if s.now().In(s.Review.BusinessZone).Format(time.DateOnly) != r.AvailabilityDate {
		reasons = append(reasons, "business_date_changed")
	}
	source, err := s.Review.Catalog.ReadPreparedSource(ctx, r.CandidateVersionID)
	if err != nil {
		return nil, err
	}
	if r.DraftID != "" {
		if source == nil || source.DraftID != r.DraftID || source.DraftRevision != r.DraftRevision {
			reasons = append(reasons, "source_changed")
		}
		draft, err := s.Review.Catalog.ReadDraft(ctx, r.DraftID)
		if err != nil {
			return nil, err
		}
		if draft.Revision != r.DraftRevision {
			reasons = append(reasons, "draft_changed")
		}
	}
	if r.FormatVersion != ReportVersion || r.ComparisonVersion != routediff.FormatVersion || r.Plan.GeneratorVersion != GeneratorVersion {
		reasons = append(reasons, "format_changed")
	}
	return reasons, nil
}
func (s Service) Read(ctx context.Context, id string) (Report, error) {
	data, digest, err := s.Review.Catalog.ReadImpact(ctx, id)
	if err != nil {
		return Report{}, err
	}
	var report Report
	if err = json.Unmarshal(data, &report); err != nil {
		return Report{}, err
	}
	report.ResultSHA256 = digest
	report.StaleReasons, err = s.freshness(ctx, report)
	return report, err
}

var ErrStaleReport = errors.New("impact report is stale; rerun analysis")

func (s Service) Fresh(ctx context.Context, id string) (Report, error) {
	r, err := s.Read(ctx, id)
	if err == nil && len(r.StaleReasons) > 0 {
		return Report{}, fmt.Errorf("%w: %v", ErrStaleReport, r.StaleReasons)
	}
	return r, err
}
