// Package review verifies prepared catalog versions against a fixed server
// check suite and persists the exact preview approved for publication.
package review

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"approvalrouter/internal/availability"
	"approvalrouter/internal/catalog"
	"approvalrouter/internal/catalogpg"
	"approvalrouter/internal/jsoncheck"
	"approvalrouter/internal/rebac/openfga"
	"approvalrouter/internal/route"
	"approvalrouter/internal/routediff"
)

var ErrInvalidSuite = errors.New("invalid mandatory route check suite")
var ErrProjectionChanged = errors.New("prepared OpenFGA projection changed")

type Check struct {
	ID         string            `json:"id"`
	Request    route.Request     `json:"request"`
	Expect     string            `json:"expect"` // ready or unresolved
	ReasonCode string            `json:"reason_code,omitempty"`
	Route      *RouteExpectation `json:"route,omitempty"`
}
type Suite struct {
	Checks []Check `json:"checks"`
}

func ParseSuite(data []byte) (Suite, error) {
	if err := jsoncheck.UniqueObjectKeys(data); err != nil {
		return Suite{}, fmt.Errorf("%w: %v", ErrInvalidSuite, err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var suite Suite
	if err := decoder.Decode(&suite); err != nil {
		return Suite{}, fmt.Errorf("%w: %v", ErrInvalidSuite, err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return Suite{}, ErrInvalidSuite
	}
	if len(suite.Checks) == 0 {
		return Suite{}, ErrInvalidSuite
	}
	seen := map[string]bool{}
	for _, check := range suite.Checks {
		if check.ID == "" || check.ID != strings.TrimSpace(check.ID) || seen[check.ID] ||
			check.Request.RequesterID == "" || check.Request.ResourceID == "" || check.Request.AccessTypeID == "" ||
			(check.Request.DurationDays != nil && *check.Request.DurationDays == 0) ||
			(check.Expect != "ready" && check.Expect != "unresolved") ||
			(check.Expect == "ready" && check.ReasonCode != "") ||
			(check.Expect == "unresolved" && check.ReasonCode == "") {
			return Suite{}, fmt.Errorf("%w: check %q", ErrInvalidSuite, check.ID)
		}
		if check.Route != nil {
			if check.Expect != "ready" || check.Route.validate() != nil {
				return Suite{}, fmt.Errorf("%w: route %q", ErrInvalidSuite, check.ID)
			}
		}
		seen[check.ID] = true
	}
	return suite, nil
}

func (suite Suite) Hash() (string, error) {
	encoded, err := json.Marshal(suite)
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256(encoded)
	return hex.EncodeToString(hash[:]), nil
}

type CaseResult struct {
	FormatVersion      int                   `json:"format_version,omitempty"`
	ExpectedRoute      *RouteExpectation     `json:"expected_route,omitempty"`
	Difference         *routediff.Difference `json:"difference,omitempty"`
	ID                 string                `json:"id"`
	Expected           string                `json:"expected"`
	ExpectedReasonCode string                `json:"expected_reason_code,omitempty"`
	Passed             bool                  `json:"passed"`
	Changed            bool                  `json:"changed"`
	Active             *route.Result         `json:"active,omitempty"`
	ActiveUnavailable  string                `json:"active_unavailable,omitempty"`
	Candidate          route.Result          `json:"candidate"`
}

type Preview struct {
	ID                   string       `json:"id"`
	CandidateVersionID   string       `json:"candidate_version_id"`
	BaseActiveID         string       `json:"base_active_id"`
	AvailabilityRevision uint64       `json:"availability_revision"`
	AvailabilityDate     string       `json:"availability_date"`
	EvaluatedAt          time.Time    `json:"evaluated_at"`
	Passed               bool         `json:"passed"`
	ResultSHA256         string       `json:"result_sha256"`
	Cases                []CaseResult `json:"cases"`
	PublishedAt          *time.Time   `json:"published_at,omitempty"`
	DraftID              string       `json:"draft_id,omitempty"`
	DraftRevision        int64        `json:"draft_revision,omitempty"`
}

type Service struct {
	// WarmVersion fills runtime caches before the active pointer can switch.
	// It never replaces the fresh projection gate on either side of warming.
	WarmVersion  func(context.Context, catalogpg.Version) error
	Catalog      *catalogpg.Store
	Availability *availability.PGStore
	Calculator   route.Calculator
	OpenFGA      openfga.Client
	Suite        Suite
	BusinessZone *time.Location
	Now          func() time.Time
}

func (s Service) currentTime() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s Service) verifyProjection(ctx context.Context, candidate catalogpg.Version) error {
	actualHash, count, modelHash, err := s.OpenFGA.Verify(ctx, candidate.OpenFGAStoreID, candidate.OpenFGAModelID)
	if err != nil {
		return err
	}
	if actualHash != candidate.ExpectedProjectionSHA256 || count != candidate.ExpectedRelationshipCount || modelHash != candidate.ExpectedModelSHA256 {
		return ErrProjectionChanged
	}
	return nil
}

// VerifyPrepared applies the same projection integrity gate to optional tests.
func (s Service) VerifyPrepared(ctx context.Context, candidate catalogpg.Version) error {
	return s.verifyProjection(ctx, candidate)
}

func (s Service) verifyAndWarm(ctx context.Context, candidate catalogpg.Version) error {
	if err := s.verifyProjection(ctx, candidate); err != nil {
		return err
	}
	if s.WarmVersion == nil {
		return nil
	}
	if err := s.WarmVersion(ctx, candidate); err != nil {
		return err
	}
	return s.verifyProjection(ctx, candidate)
}

func (s Service) Preview(ctx context.Context, candidateID string) (Preview, error) {
	if s.Catalog == nil || s.Availability == nil || s.BusinessZone == nil || s.Calculator.PBAC == nil || s.Calculator.Relations == nil || len(s.Suite.Checks) == 0 {
		return Preview{}, ErrInvalidSuite
	}
	at := s.currentTime()
	candidate, err := s.Catalog.Prepared(ctx, candidateID)
	if err != nil {
		return Preview{}, err
	}
	if err := s.verifyAndWarm(ctx, candidate); err != nil {
		return Preview{}, err
	}
	active, err := s.Catalog.Pin(ctx)
	if errors.Is(err, catalogpg.ErrNoActiveVersion) {
		active = catalogpg.Version{}
	}
	if err != nil && !errors.Is(err, catalogpg.ErrNoActiveVersion) {
		return Preview{}, err
	}
	absences, err := s.Availability.Pin(ctx)
	if err != nil {
		return Preview{}, err
	}
	var candidateGraph, activeGraph catalog.Graph
	if err := json.Unmarshal(candidate.SnapshotJSON, &candidateGraph); err != nil {
		return Preview{}, err
	}
	if active.ID != "" {
		if err := json.Unmarshal(active.SnapshotJSON, &activeGraph); err != nil {
			return Preview{}, err
		}
	}
	beforeBasis, afterBasis := routediff.NewBasis(activeGraph), routediff.NewBasis(candidateGraph)
	on := at.In(s.BusinessZone).Format(time.DateOnly)
	preview := Preview{CandidateVersionID: candidate.ID, BaseActiveID: active.ID,
		AvailabilityRevision: absences.Revision(), AvailabilityDate: on, EvaluatedAt: at, Passed: true}
	for _, check := range s.Suite.Checks {
		calculated, err := s.Calculator.CalculatePinned(ctx, candidate, absences, check.Request, at, s.BusinessZone)
		if err != nil {
			return Preview{}, fmt.Errorf("candidate check %q: %w", check.ID, err)
		}
		caseResult := CaseResult{FormatVersion: 2, ExpectedRoute: check.Route, ID: check.ID, Expected: check.Expect, ExpectedReasonCode: check.ReasonCode,
			Candidate: calculated, Passed: matches(check, calculated), Changed: true}
		if active.ID != "" {
			previous, err := s.Calculator.CalculatePinned(ctx, active, absences, check.Request, at, s.BusinessZone)
			if err != nil {
				if !errors.Is(err, catalog.ErrUnknownResource) && !errors.Is(err, route.ErrUnknownRequester) &&
					!errors.Is(err, catalog.ErrAccessTypeUnavailable) && !errors.Is(err, catalog.ErrResourceNotRequestable) {
					return Preview{}, fmt.Errorf("active check %q: %w", check.ID, err)
				}
				caseResult.ActiveUnavailable = err.Error()
			} else {
				caseResult.Active = &previous
				difference := routediff.ComparePrepared(&previous, calculated, beforeBasis, afterBasis, check.Request.ResourceID)
				caseResult.Difference = &difference
				caseResult.Changed = difference.Structural
			}
		}
		if caseResult.Active == nil && caseResult.ActiveUnavailable == "" {
			difference := routediff.ComparePrepared(nil, calculated, beforeBasis, afterBasis, check.Request.ResourceID)
			caseResult.Difference = &difference
		}
		preview.Passed = preview.Passed && caseResult.Passed
		preview.Cases = append(preview.Cases, caseResult)
	}
	identifier := make([]byte, 16)
	if _, err := rand.Read(identifier); err != nil {
		return Preview{}, err
	}
	preview.ID = hex.EncodeToString(identifier)
	content, err := json.Marshal(preview.Cases)
	if err != nil {
		return Preview{}, err
	}
	hash := sha256.Sum256(content)
	preview.ResultSHA256 = hex.EncodeToString(hash[:])
	suiteHash, err := s.Suite.Hash()
	if err != nil {
		return Preview{}, err
	}
	if err := s.Catalog.SaveReview(ctx, catalogpg.Review{ID: preview.ID, CandidateVersionID: candidate.ID,
		CandidateSnapshotSHA256: candidate.SnapshotSHA256, BaseActiveID: active.ID, SuiteSHA256: suiteHash,
		AvailabilityRevision: absences.Revision(), AvailabilityDate: on, EvaluatedAt: at,
		ResultJSON: content, ResultSHA256: preview.ResultSHA256, Passed: preview.Passed}); err != nil {
		return Preview{}, err
	}
	if source, err := s.Catalog.ReadPreparedSource(ctx, candidate.ID); err != nil {
		return Preview{}, err
	} else if source != nil {
		preview.DraftID, preview.DraftRevision = source.DraftID, source.DraftRevision
	}
	return preview, nil
}

func matches(check Check, result route.Result) bool {
	if check.Expect == "ready" {
		return result.IsReady() && (check.Route == nil || check.Route.matches(result))
	}
	if result.IsReady() || len(result.Reasons) == 0 {
		return false
	}
	for _, reason := range result.Reasons {
		if reason.Code == check.ReasonCode {
			return true
		}
	}
	return false
}

// Publish requires the caller to present the exact digest returned by Preview.
// The database then atomically verifies review, active ID, and availability.
func (s Service) Publish(ctx context.Context, reviewID, approvedResultSHA256 string) error {
	return s.publish(ctx, reviewID, approvedResultSHA256, nil)
}

func (s Service) PublishPullRequest(ctx context.Context, reviewID, approvedResultSHA256 string, approval catalogpg.PullRequestApproval) error {
	return s.publish(ctx, reviewID, approvedResultSHA256, &approval)
}

func (s Service) publish(ctx context.Context, reviewID, approvedResultSHA256 string, approval *catalogpg.PullRequestApproval) error {
	if s.Catalog == nil || s.BusinessZone == nil || len(s.Suite.Checks) == 0 {
		return ErrInvalidSuite
	}
	review, err := s.Catalog.ReadReview(ctx, reviewID)
	if err != nil {
		return err
	}
	if !review.Passed {
		return catalogpg.ErrReviewNotPassed
	}
	candidate, err := s.Catalog.Prepared(ctx, review.CandidateVersionID)
	if err != nil {
		return err
	}
	if candidate.SnapshotSHA256 != review.CandidateSnapshotSHA256 {
		return catalogpg.ErrReviewChanged
	}
	if err := s.verifyAndWarm(ctx, candidate); err != nil {
		return err
	}
	suiteHash, err := s.Suite.Hash()
	if err != nil {
		return err
	}
	on := s.currentTime().In(s.BusinessZone).Format(time.DateOnly)
	if approval != nil {
		return s.Catalog.ActivateReviewedPullRequest(ctx, reviewID, approvedResultSHA256, suiteHash, on, *approval)
	}
	return s.Catalog.ActivateReviewed(ctx, reviewID, approvedResultSHA256, suiteHash, on)
}

func (s Service) ReadPreview(ctx context.Context, id string) (Preview, error) {
	if s.Catalog == nil {
		return Preview{}, ErrInvalidSuite
	}
	record, err := s.Catalog.ReadReview(ctx, id)
	if err != nil {
		return Preview{}, err
	}
	hash := sha256.Sum256(record.ResultJSON)
	if hex.EncodeToString(hash[:]) != record.ResultSHA256 {
		return Preview{}, catalogpg.ErrInvalidReview
	}
	var cases []CaseResult
	if err := json.Unmarshal(record.ResultJSON, &cases); err != nil {
		return Preview{}, err
	}
	result := Preview{ID: record.ID, CandidateVersionID: record.CandidateVersionID, BaseActiveID: record.BaseActiveID,
		AvailabilityRevision: record.AvailabilityRevision, AvailabilityDate: record.AvailabilityDate,
		EvaluatedAt: record.EvaluatedAt, Passed: record.Passed, ResultSHA256: record.ResultSHA256,
		Cases: cases, PublishedAt: record.PublishedAt}
	if source, err := s.Catalog.ReadPreparedSource(ctx, record.CandidateVersionID); err != nil {
		return Preview{}, err
	} else if source != nil {
		result.DraftID, result.DraftRevision = source.DraftID, source.DraftRevision
	}
	return result, nil
}
