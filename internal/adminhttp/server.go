package adminhttp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"approvalrouter/internal/availability"
	"approvalrouter/internal/cabinet"
	"approvalrouter/internal/catalog"
	"approvalrouter/internal/catalogpg"
	"approvalrouter/internal/impact"
	"approvalrouter/internal/jsoncheck"
	"approvalrouter/internal/operation"
	"approvalrouter/internal/publication"
	"approvalrouter/internal/responsibility"
	"approvalrouter/internal/review"
	"approvalrouter/internal/route"
)

type Server struct {
	Access       *Access
	Catalog      *catalogpg.Store
	Availability *availability.PGStore
	Preparation  publication.Service
	Review       review.Service
	Ready        func(context.Context) error
	Metrics      http.Handler
}

var ErrUnknownPerson = errors.New("person does not exist in active catalog")

func (s Server) Handler() http.Handler {
	// A forgotten account configuration must never open administrative writes.
	if s.Access == nil {
		s.Access = &Access{accounts: map[string]cabinet.Account{}, sessions: map[string]session{}}
	}
	return s.handler()
}

// handler is also used by package tests of the historical trusted API. The
// exported Handler and routerd always enforce authentication.
func (s Server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /admin/area-updates", s.areaUpdates)
	mux.HandleFunc("POST /admin/responsibility/preview", s.previewAuthority)
	mux.HandleFunc("GET /admin/responsibility", s.readAuthority)
	mux.HandleFunc("PUT /admin/responsibility", s.updateAuthority)
	mux.HandleFunc("PUT /admin/responsibility/grants", s.updateGrants)
	mux.HandleFunc("PUT /admin/responsibility/category-access", s.updateCategoryAccess)
	mux.HandleFunc("POST /admin/pull-requests/{id}/approve-area", s.approveArea)
	mux.HandleFunc("GET /admin/session", s.cabinetSession)
	mux.HandleFunc("POST /admin/session/login", s.cabinetLogin)
	mux.HandleFunc("POST /admin/session/logout", s.cabinetLogout)
	mux.HandleFunc("GET /admin/pull-requests", s.listPullRequests)
	mux.HandleFunc("POST /admin/pull-requests", s.submitPullRequest)
	mux.HandleFunc("GET /admin/pull-requests/{id}", s.getPullRequest)
	mux.HandleFunc("PUT /admin/pull-requests/{id}", s.editPullRequest)
	mux.HandleFunc("POST /admin/pull-requests/{id}/rebase", s.rebasePullRequest)
	mux.HandleFunc("POST /admin/pull-requests/{id}/prepare", s.preparePullRequest)
	mux.HandleFunc("POST /admin/pull-requests/{id}/accept", s.acceptPullRequest)
	mux.HandleFunc("POST /admin/pull-requests/{id}/reject", s.rejectPullRequest)
	mux.HandleFunc("POST /admin/pull-requests/{id}/comments", s.commentPullRequest)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if s.Ready == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "readiness is not configured"})
			return
		}
		if err := s.Ready(r.Context()); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
	})
	if s.Metrics != nil {
		mux.Handle("GET /metrics", s.Metrics)
	}
	mux.HandleFunc("POST /admin/impacts/{id}/cases/{case}/explain", s.explainImpact)
	mux.HandleFunc("POST /admin/impacts", s.analyzeImpact)
	mux.HandleFunc("GET /admin/impacts/{id}", s.getImpact)
	mux.HandleFunc("POST /admin/policy-scope", s.policyScope)
	mux.HandleFunc("POST /admin/policy-context", s.policyContext)
	mux.HandleFunc("POST /admin/layout-migration", s.layoutMigration)
	mux.HandleFunc("POST /admin/approver-roles", s.approverRoles)
	mux.HandleFunc("POST /admin/approval-problems", s.approvalProblems)
	mux.HandleFunc("GET /admin/research-scenarios", s.researchScenarios)
	mux.HandleFunc("PUT /admin/research-scenarios", s.updateResearchScenarios)
	mux.HandleFunc("POST /admin/policy-interactions", s.policyInteractions)
	mux.HandleFunc("POST /admin/drafts", s.createDraft)
	mux.HandleFunc("GET /admin/drafts", s.listDrafts)
	mux.HandleFunc("GET /admin/check-suite", s.checkSuite)
	mux.HandleFunc("GET /admin/inventory", s.inventory)
	mux.HandleFunc("GET /admin/drafts/{id}", s.getDraft)
	mux.HandleFunc("PUT /admin/drafts/{id}", s.updateDraft)
	mux.HandleFunc("POST /admin/prepare", s.prepare)
	mux.HandleFunc("POST /admin/previews", s.preview)
	mux.HandleFunc("GET /admin/previews", s.listPreviews)
	mux.HandleFunc("GET /admin/previews/{id}", s.getPreview)
	mux.HandleFunc("GET /admin/previews/{id}/bundle", s.reviewBundle)
	mux.HandleFunc("GET /admin/previews/{id}/freshness", s.previewFreshness)
	mux.HandleFunc("POST /admin/publish", s.publish)
	mux.HandleFunc("GET /admin/active", s.active)
	mux.HandleFunc("GET /admin/active/graph", s.activeGraph)
	mux.HandleFunc("GET /admin/versions/{id}", s.preparedVersion)
	mux.HandleFunc("POST /admin/versions/{id}/calculate", s.calculatePrepared)
	mux.HandleFunc("GET /admin/absences", s.listAbsences)
	mux.HandleFunc("GET /admin/absences/{id}", s.getAbsence)
	mux.HandleFunc("GET /admin/absence-drafts", s.listAbsenceDrafts)
	mux.HandleFunc("POST /admin/absence-drafts", s.createAbsenceDraft)
	mux.HandleFunc("GET /admin/absence-drafts/{id}", s.getAbsenceDraft)
	mux.HandleFunc("PUT /admin/absence-drafts/{id}", s.updateAbsenceDraft)
	mux.HandleFunc("POST /admin/absence-drafts/{id}/confirm", s.confirmAbsenceDraft)
	mux.HandleFunc("POST /admin/absences/confirm", s.confirmAbsence)
	mux.HandleFunc("POST /admin/absences/{id}/cancel", s.cancelAbsence)
	mux.Handle("GET /", http.FileServer(uiFiles()))
	return s.protect(mux)
}

func decode(r *http.Request, target any) error {
	if err := r.Context().Err(); err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, (2<<20)+1))
	if err != nil {
		if contextErr := r.Context().Err(); contextErr != nil {
			return contextErr
		}
		var networkError net.Error
		if errors.As(err, &networkError) && networkError.Timeout() {
			return context.DeadlineExceeded
		}
		return err
	}
	if len(data) > 2<<20 {
		return errors.New("request body exceeds 2 MiB")
	}
	if err := jsoncheck.UniqueObjectKeys(data); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return errors.New("trailing JSON data")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, err error) {
	code := http.StatusInternalServerError
	switch {
	case errors.Is(err, ErrForbidden), errors.Is(err, responsibility.ErrDenied):
		code = http.StatusForbidden
	case errors.Is(err, context.DeadlineExceeded):
		code = http.StatusGatewayTimeout
	case errors.Is(err, context.Canceled):
		code = http.StatusRequestTimeout
	case errors.Is(err, operation.ErrOverloaded), errors.Is(err, route.ErrCalculationLimit):
		code = http.StatusTooManyRequests
	case errors.Is(err, operation.ErrStopping):
		code = http.StatusServiceUnavailable
	case errors.Is(err, catalogpg.ErrUnknownPullRequest), errors.Is(err, impact.ErrUnknownScenario), errors.Is(err, catalogpg.ErrUnknownImpact), errors.Is(err, catalogpg.ErrUnknownDraft), errors.Is(err, catalogpg.ErrUnknownReview), errors.Is(err, catalogpg.ErrUnknownVersion), errors.Is(err, availability.ErrUnknownPeriod), errors.Is(err, availability.ErrUnknownDraft), errors.Is(err, ErrUnknownPerson), errors.Is(err, route.ErrUnknownRequester), errors.Is(err, catalog.ErrUnknownResource):
		code = http.StatusNotFound
	case errors.Is(err, catalogpg.ErrInvalidPullRequest), errors.Is(err, catalogpg.ErrInvalidScenarios), errors.Is(err, catalogpg.ErrInvalidDraft), errors.Is(err, catalogpg.ErrInvalidReview), errors.Is(err, availability.ErrInvalidPeriod), errors.Is(err, review.ErrInvalidSuite), errors.Is(err, route.ErrInvalidRequest), errors.Is(err, catalog.ErrResourceNotRequestable), errors.Is(err, catalog.ErrAccessTypeUnavailable):
		code = http.StatusBadRequest
	case errors.Is(err, catalogpg.ErrAuthorityChanged), errors.Is(err, catalogpg.ErrPullRequestChanged), errors.Is(err, catalogpg.ErrPullRequestClosed), errors.Is(err, catalogpg.ErrDraftUnowned), errors.Is(err, catalogpg.ErrScenariosChanged), errors.Is(err, impact.ErrStaleReport), errors.Is(err, catalogpg.ErrDraftChanged), errors.Is(err, catalogpg.ErrDuplicateDraft), errors.Is(err, catalogpg.ErrDuplicateVersion),
		errors.Is(err, catalogpg.ErrReviewChanged), errors.Is(err, catalogpg.ErrReviewNotPassed), errors.Is(err, catalogpg.ErrReviewPublished),
		errors.Is(err, catalogpg.ErrVersionNotPrepared), errors.Is(err, catalogpg.ErrNoActiveVersion),
		errors.Is(err, availability.ErrDuplicatePeriod), errors.Is(err, availability.ErrAlreadyCancelled), errors.Is(err, availability.ErrDraftChanged), errors.Is(err, availability.ErrDuplicateDraft), errors.Is(err, review.ErrProjectionChanged), errors.Is(err, catalogpg.ErrUnknownOrigin):
		code = http.StatusConflict
	}
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

func (s Server) listDrafts(w http.ResponseWriter, r *http.Request) {
	var items []catalogpg.DraftSummary
	var err error
	if s.Access == nil {
		items, err = s.Catalog.ListDrafts(r.Context())
	} else {
		owner := requestActor(r.Context()).ID
		if requestActor(r.Context()).Role == "admin" && chief(r) {
			owner = ""
		}
		items, err = s.Catalog.ListOwnedDrafts(r.Context(), owner)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"drafts": items})
}

func badRequest(w http.ResponseWriter, err error) {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
}

func (s Server) createDraft(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ID            string          `json:"id"`
		BaseVersionID string          `json:"base_version_id"`
		Graph         json.RawMessage `json:"graph"`
	}
	if err := decode(r, &input); err != nil {
		badRequest(w, err)
		return
	}
	if s.Access != nil && requestActor(r.Context()).Role != "admin" {
		base, err := s.draftCommonBase(r, input.BaseVersionID)
		if err != nil {
			writeError(w, err)
			return
		}
		if err = s.authorizeCommonChanges(r, base, input.Graph); err != nil {
			writeError(w, err)
			return
		}
	}
	var draft catalogpg.Draft
	var err error
	if s.Access == nil {
		draft, err = s.Catalog.CreateDraft(r.Context(), input.ID, input.Graph)
	} else {
		draft, err = s.Catalog.CreateOwnedDraft(r.Context(), input.ID, requestActor(r.Context()).ID, input.BaseVersionID, input.Graph)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	s.writeDraft(w, r, http.StatusCreated, draft)
}

func draftResponse(draft catalogpg.Draft) any {
	return struct {
		ID          string          `json:"id"`
		Revision    int64           `json:"revision"`
		GraphSHA256 string          `json:"graph_sha256"`
		Graph       json.RawMessage `json:"graph"`
	}{
		ID: draft.ID, Revision: draft.Revision, GraphSHA256: draft.GraphSHA256, Graph: draft.GraphJSON}
}

func (s Server) getDraft(w http.ResponseWriter, r *http.Request) {
	if err := s.authorizeDraft(r, r.PathValue("id"), false); err != nil {
		writeError(w, err)
		return
	}
	draft, err := s.Catalog.ReadDraft(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	s.writeDraft(w, r, http.StatusOK, draft)
}

func (s Server) updateDraft(w http.ResponseWriter, r *http.Request) {
	if err := s.authorizeDraft(r, r.PathValue("id"), false); err != nil {
		writeError(w, err)
		return
	}
	var input struct {
		ExpectedRevision int64           `json:"expected_revision"`
		Graph            json.RawMessage `json:"graph"`
	}
	if err := decode(r, &input); err != nil {
		badRequest(w, err)
		return
	}
	current, err := s.Catalog.ReadDraft(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	if err = s.authorizeCommonChanges(r, current.GraphJSON, input.Graph); err != nil {
		writeError(w, err)
		return
	}
	draft, err := s.Catalog.UpdateDraft(r.Context(), r.PathValue("id"), input.ExpectedRevision, input.Graph)
	if err != nil {
		writeError(w, err)
		return
	}
	s.writeDraft(w, r, http.StatusOK, draft)
}

func (s Server) prepare(w http.ResponseWriter, r *http.Request) {
	var input struct {
		VersionID        string `json:"version_id"`
		DraftID          string `json:"draft_id"`
		ExpectedRevision int64  `json:"expected_revision"`
	}
	if err := decode(r, &input); err != nil {
		badRequest(w, err)
		return
	}
	if err := s.authorizeDraft(r, input.DraftID, false); err != nil {
		writeError(w, err)
		return
	}
	version, err := s.Preparation.PrepareDraft(r.Context(), input.VersionID, input.DraftID, input.ExpectedRevision)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"version_id": version.ID, "snapshot_sha256": version.SnapshotSHA256, "openfga_store_id": version.OpenFGAStoreID, "draft_id": input.DraftID, "draft_revision": input.ExpectedRevision})
}

func versionResponse(version catalogpg.Version, source *catalogpg.PreparedSource) any {
	return map[string]any{"version_id": version.ID, "snapshot_sha256": version.SnapshotSHA256, "graph": json.RawMessage(version.SnapshotJSON), "source": source}
}

func (s Server) preparedVersion(w http.ResponseWriter, r *http.Request) {
	if err := s.authorizeVersion(r, r.PathValue("id")); err != nil {
		writeError(w, err)
		return
	}
	v, err := s.Catalog.Prepared(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	source, err := s.Catalog.ReadPreparedSource(r.Context(), v.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, versionResponse(v, source))
}

func (s Server) activeGraph(w http.ResponseWriter, r *http.Request) {
	v, err := s.Catalog.Pin(r.Context())
	if errors.Is(err, catalogpg.ErrNoActiveVersion) {
		writeJSON(w, http.StatusOK, map[string]any{"active": nil})
		return
	}
	if err != nil {
		writeError(w, err)
		return
	}
	source, err := s.Catalog.ReadPreparedSource(r.Context(), v.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"active": versionResponse(v, source)})
}

func (s Server) calculatePrepared(w http.ResponseWriter, r *http.Request) {
	if err := s.authorizeVersion(r, r.PathValue("id")); err != nil {
		writeError(w, err)
		return
	}
	var input struct {
		route.Request
		VirtualAbsentUserIDs []string `json:"virtual_absent_user_ids,omitempty"`
	}
	if err := decode(r, &input); err != nil {
		badRequest(w, err)
		return
	}
	request := input.Request
	if request.RequesterID == "" || strings.TrimSpace(request.RequesterID) != request.RequesterID ||
		request.ResourceID == "" || strings.TrimSpace(request.ResourceID) != request.ResourceID ||
		request.AccessTypeID == "" || strings.TrimSpace(request.AccessTypeID) != request.AccessTypeID ||
		(request.DurationDays != nil && *request.DurationDays == 0) ||
		(request.Purpose != "" && strings.TrimSpace(request.Purpose) != request.Purpose) {
		badRequest(w, route.ErrInvalidRequest)
		return
	}
	v, err := s.Catalog.Prepared(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.Review.VerifyPrepared(r.Context(), v); err != nil {
		writeError(w, err)
		return
	}
	absences, err := s.Availability.Pin(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	at := time.Now()
	if s.Review.Now != nil {
		at = s.Review.Now()
	}
	if len(input.VirtualAbsentUserIDs) > 0 {
		parsed, parseErr := catalog.ParseGraph(v.SnapshotJSON)
		if parseErr != nil {
			writeError(w, parseErr)
			return
		}
		seen := map[string]bool{}
		if len(input.VirtualAbsentUserIDs) > 32 || s.Review.BusinessZone == nil {
			badRequest(w, route.ErrInvalidRequest)
			return
		}
		for _, id := range input.VirtualAbsentUserIDs {
			if !parsed.HasPerson(id) || seen[id] {
				badRequest(w, route.ErrInvalidRequest)
				return
			}
			seen[id] = true
		}
		absences, err = absences.WithVirtualAbsences(input.VirtualAbsentUserIDs, availability.Date(at.In(s.Review.BusinessZone).Format(time.DateOnly)))
		if err != nil {
			badRequest(w, err)
			return
		}
	}
	result, diagnostics, err := s.Review.Calculator.CalculatePinnedExplained(r.Context(), v, absences, request, at, s.Review.BusinessZone)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"version_id": v.ID, "result": result, "diagnostics": diagnostics, "virtual_absent_user_ids": input.VirtualAbsentUserIDs})
}

func (s Server) preview(w http.ResponseWriter, r *http.Request) {
	var input struct {
		CandidateVersionID string `json:"candidate_version_id"`
	}
	if err := decode(r, &input); err != nil {
		badRequest(w, err)
		return
	}
	if err := s.authorizeVersion(r, input.CandidateVersionID); err != nil {
		writeError(w, err)
		return
	}
	result, err := s.Review.Preview(r.Context(), input.CandidateVersionID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, result)
}

func (s Server) getPreview(w http.ResponseWriter, r *http.Request) {
	if err := s.authorizeReview(r, r.PathValue("id")); err != nil {
		writeError(w, err)
		return
	}
	result, err := s.Review.ReadPreview(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s Server) listPreviews(w http.ResponseWriter, r *http.Request) {
	items, err := s.Catalog.ListReviews(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	if s.Access != nil && (requestActor(r.Context()).Role != "admin" || !chief(r)) {
		visible := []catalogpg.ReviewSummary{}
		for _, item := range items {
			if s.authorizeVersion(r, item.CandidateVersionID) == nil {
				visible = append(visible, item)
			}
		}
		items = visible
	}
	writeJSON(w, http.StatusOK, map[string]any{"previews": items})
}

func (s Server) publish(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ReviewID             string `json:"review_id"`
		ApprovedResultSHA256 string `json:"approved_result_sha256"`
	}
	if err := decode(r, &input); err != nil {
		badRequest(w, err)
		return
	}
	if err := s.Review.Publish(r.Context(), input.ReviewID, input.ApprovedResultSHA256); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "published", "review_id": input.ReviewID})
}

func (s Server) active(w http.ResponseWriter, r *http.Request) {
	version, err := s.Catalog.Pin(r.Context())
	if errors.Is(err, catalogpg.ErrNoActiveVersion) {
		writeJSON(w, http.StatusOK, map[string]any{"active": nil})
		return
	}
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"active": map[string]string{"version_id": version.ID, "snapshot_sha256": version.SnapshotSHA256}})
}

func (s Server) confirmAbsence(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ID       string `json:"id"`
		PersonID string `json:"person_id"`
		StartsOn string `json:"starts_on"`
		EndsOn   string `json:"ends_on"`
	}
	if err := decode(r, &input); err != nil {
		badRequest(w, err)
		return
	}
	if err := s.knownActivePerson(r.Context(), input.PersonID); err != nil {
		writeError(w, err)
		return
	}
	revision, err := s.Availability.Confirm(r.Context(), availability.Period{ID: input.ID, PersonID: input.PersonID, StartsOn: availability.Date(input.StartsOn), EndsOn: availability.Date(input.EndsOn)})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"availability_revision": revision})
}

func (s Server) knownActivePerson(ctx context.Context, personID string) error {
	version, err := s.Catalog.Pin(ctx)
	if err != nil {
		return err
	}
	graph, err := catalog.ParseGraph(version.SnapshotJSON)
	if err != nil {
		return err
	}
	for _, id := range graph.PersonIDs() {
		if id == personID {
			return nil
		}
	}
	return fmt.Errorf("person %q: %w", personID, ErrUnknownPerson)
}

func (s Server) cancelAbsence(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ReturnedOn string `json:"returned_on"`
	}
	if err := decode(r, &input); err != nil {
		badRequest(w, err)
		return
	}
	revision, err := s.Availability.CancelRemaining(r.Context(), r.PathValue("id"), availability.Date(input.ReturnedOn))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"availability_revision": revision})
}

func absencePeriodResponse(p availability.Period) any {
	return map[string]any{"id": p.ID, "person_id": p.PersonID, "starts_on": p.StartsOn, "ends_on": p.EndsOn, "returned_on": p.ReturnedOn}
}

func (s Server) listAbsences(w http.ResponseWriter, r *http.Request) {
	revision, items, err := s.Availability.ListConfirmed(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	periods := make([]any, 0, len(items))
	for _, p := range items {
		periods = append(periods, absencePeriodResponse(p))
	}
	writeJSON(w, http.StatusOK, map[string]any{"availability_revision": revision, "periods": periods})
}

func (s Server) getAbsence(w http.ResponseWriter, r *http.Request) {
	p, err := s.Availability.ReadConfirmed(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, absencePeriodResponse(p))
}

func (s Server) listAbsenceDrafts(w http.ResponseWriter, r *http.Request) {
	items, err := s.Availability.ListDrafts(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"drafts": items})
}

func (s Server) getAbsenceDraft(w http.ResponseWriter, r *http.Request) {
	d, err := s.Availability.ReadDraft(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

type absenceDraftInput struct {
	PersonID string `json:"person_id"`
	StartsOn string `json:"starts_on"`
	EndsOn   string `json:"ends_on"`
}

func absenceFromInput(id string, input absenceDraftInput) availability.Period {
	return availability.Period{ID: id, PersonID: input.PersonID, StartsOn: availability.Date(input.StartsOn), EndsOn: availability.Date(input.EndsOn)}
}

func (s Server) createAbsenceDraft(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ID string `json:"id"`
		absenceDraftInput
	}
	if err := decode(r, &input); err != nil {
		badRequest(w, err)
		return
	}
	if err := s.knownActivePerson(r.Context(), input.PersonID); err != nil {
		writeError(w, err)
		return
	}
	d, err := s.Availability.CreateDraft(r.Context(), absenceFromInput(input.ID, input.absenceDraftInput))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, d)
}

func (s Server) updateAbsenceDraft(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ExpectedRevision int64 `json:"expected_revision"`
		absenceDraftInput
	}
	if err := decode(r, &input); err != nil {
		badRequest(w, err)
		return
	}
	if err := s.knownActivePerson(r.Context(), input.PersonID); err != nil {
		writeError(w, err)
		return
	}
	d, err := s.Availability.UpdateDraft(r.Context(), absenceFromInput(r.PathValue("id"), input.absenceDraftInput), input.ExpectedRevision)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (s Server) confirmAbsenceDraft(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ExpectedRevision int64 `json:"expected_revision"`
	}
	if err := decode(r, &input); err != nil {
		badRequest(w, err)
		return
	}
	d, err := s.Availability.ReadDraft(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.knownActivePerson(r.Context(), d.PersonID); err != nil {
		writeError(w, err)
		return
	}
	revision, err := s.Availability.ConfirmDraft(r.Context(), d.ID, input.ExpectedRevision)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"availability_revision": revision})
}
