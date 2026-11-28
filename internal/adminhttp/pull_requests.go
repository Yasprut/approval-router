package adminhttp

import (
	"encoding/json"
	"errors"
	"net/http"

	"approvalrouter/internal/catalogmerge"
	"approvalrouter/internal/catalogpg"
	"approvalrouter/internal/responsibility"
	"approvalrouter/internal/review"
)

func (s Server) listPullRequests(w http.ResponseWriter, r *http.Request) {
	items, next, err := s.Catalog.ListPullRequests(r.Context(), r.URL.Query().Get("after"))
	if err != nil {
		writeError(w, err)
		return
	}
	if authority(r.Context()).Config.Enabled {
		visible := []catalogpg.PullRequestSummary{}
		for _, item := range items {
			p, e := s.Catalog.ReadPullRequest(r.Context(), item.ID)
			if e == nil && s.authorizeAreaPR(r, p, "view") == nil {
				visible = append(visible, item)
			}
		}
		items = visible
	}
	writeJSON(w, 200, map[string]any{"pull_requests": items, "next": next})
}
func (s Server) submitPullRequest(w http.ResponseWriter, r *http.Request) {
	var input struct {
		DraftID          string `json:"draft_id"`
		ExpectedRevision int64  `json:"expected_revision"`
		Title            string `json:"title"`
		Description      string `json:"description"`
	}
	if err := decode(r, &input); err != nil {
		badRequest(w, err)
		return
	}
	if err := s.authorizeDraft(r, input.DraftID, true); err != nil {
		writeError(w, err)
		return
	}
	id, err := randomToken()
	if err != nil {
		writeError(w, err)
		return
	}
	p, err := s.Catalog.SubmitPullRequest(r.Context(), "pr-"+id[:24], input.DraftID, requestActor(r.Context()).ID, input.Title, input.Description, input.ExpectedRevision)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 201, p)
}
func (s Server) getPullRequest(w http.ResponseWriter, r *http.Request) {
	p, err := s.Catalog.ReadPullRequest(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.authorizeAreaPR(r, p, "view"); err != nil {
		writeError(w, err)
		return
	}
	changes, err := catalogmerge.Diff(p.BaseGraphJSON, p.GraphJSON)
	if err != nil {
		writeError(w, err)
		return
	}
	events, err := s.Catalog.PullRequestEvents(r.Context(), p.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	active, err := s.Catalog.Pin(r.Context())
	if err != nil && !errors.Is(err, catalogpg.ErrNoActiveVersion) {
		writeError(w, err)
		return
	}
	conflicts := []catalogmerge.Conflict{}
	mergeError := ""
	current := []byte(catalogpg.EmptyBranchGraph)
	if active.ID != "" {
		current = active.SnapshotJSON
	}
	if p.Status == "open" && active.ID != p.BaseVersionID {
		merged, mergeErr := catalogmerge.Merge(p.BaseGraphJSON, current, p.GraphJSON, nil)
		conflicts = merged.Conflicts
		if conflicts == nil {
			conflicts = []catalogmerge.Conflict{}
		}
		if mergeErr != nil {
			mergeError = mergeErr.Error()
		}
	}
	var preview *review.Preview
	stale := []string{}
	if p.ReviewID != "" {
		value, err := s.Review.ReadPreview(r.Context(), p.ReviewID)
		if err != nil {
			writeError(w, err)
			return
		}
		preview = &value
		stale, err = s.previewStaleReasons(r.Context(), p.ReviewID)
		if err != nil {
			writeError(w, err)
			return
		}
	}
	warnings, err := commonChangeWarnings(p.BaseGraphJSON, p.GraphJSON)
	if err != nil {
		writeError(w, err)
		return
	}
	d := authority(r.Context())
	areas := []string{}
	approvals := []catalogpg.AreaApproval{}
	if d.Config.Enabled {
		areas = requiredAreas(d, p)
		approvals, err = s.Catalog.AreaApprovals(r.Context(), p, d.Revision)
		if err != nil {
			writeError(w, err)
			return
		}
	}
	writeJSON(w, 200, map[string]any{"required_areas": areas, "area_approvals": approvals, "authority_revision": d.Revision, "common_warnings": warnings, "pull_request": p, "changes": changes, "events": events, "events_limit": 200, "active_version_id": active.ID, "base_stale": p.Status == "open" && p.BaseVersionID != active.ID, "conflicts": conflicts, "merge_error": mergeError, "preview": preview, "stale_reasons": stale})
}
func (s Server) editPullRequest(w http.ResponseWriter, r *http.Request) {
	p, err := s.Catalog.ReadPullRequest(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	if err = s.authorizeProposal(r, p); err != nil {
		writeError(w, err)
		return
	}
	var input struct {
		ExpectedRevision int64           `json:"expected_revision"`
		Title            string          `json:"title"`
		Description      string          `json:"description"`
		Graph            json.RawMessage `json:"graph"`
	}
	if err = decode(r, &input); err != nil {
		badRequest(w, err)
		return
	}
	if err = s.authorizeCommonChanges(r, p.GraphJSON, input.Graph); err != nil {
		writeError(w, err)
		return
	}
	p, err = s.Catalog.EditPullRequest(r.Context(), p.ID, requestActor(r.Context()).ID, input.Title, input.Description, input.ExpectedRevision, input.Graph)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, p)
}
func (s Server) rebasePullRequest(w http.ResponseWriter, r *http.Request) {
	p, err := s.Catalog.ReadPullRequest(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	if err = s.authorizeProposal(r, p); err != nil {
		writeError(w, err)
		return
	}
	var input struct {
		ExpectedRevision int64             `json:"expected_revision"`
		ExpectedActiveID string            `json:"expected_active_id"`
		Resolutions      map[string]string `json:"resolutions"`
	}
	if err = decode(r, &input); err != nil {
		badRequest(w, err)
		return
	}
	if s.Access != nil && requestActor(r.Context()).Role != "admin" {
		current, err := s.draftCommonBase(r, input.ExpectedActiveID)
		if err != nil {
			writeError(w, err)
			return
		}
		merged, err := catalogmerge.Merge(p.BaseGraphJSON, current, p.GraphJSON, input.Resolutions)
		if err != nil {
			badRequest(w, err)
			return
		}
		if len(merged.Conflicts) == 0 {
			if err = s.authorizeCommonChanges(r, current, merged.Graph); err != nil {
				writeError(w, err)
				return
			}
		}
	}
	p, conflicts, err := s.Catalog.RebasePullRequest(r.Context(), p.ID, requestActor(r.Context()).ID, input.ExpectedActiveID, input.ExpectedRevision, input.Resolutions)
	if err != nil {
		writeError(w, err)
		return
	}
	if len(conflicts) > 0 {
		writeJSON(w, 409, map[string]any{"error": "Выберите решение для каждого пересечения изменений", "conflicts": conflicts})
		return
	}
	writeJSON(w, 200, p)
}
func (s Server) preparePullRequest(w http.ResponseWriter, r *http.Request) {
	if requestActor(r.Context()).Role != "admin" {
		writeError(w, ErrForbidden)
		return
	}
	var input struct {
		ExpectedRevision int64 `json:"expected_revision"`
	}
	if err := decode(r, &input); err != nil {
		badRequest(w, err)
		return
	}
	p, err := s.Catalog.ReadPullRequest(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.authorizeAreaPR(r, p, "review"); err != nil {
		writeError(w, err)
		return
	}
	if p.Status != "open" {
		writeError(w, catalogpg.ErrPullRequestClosed)
		return
	}
	if p.Revision != input.ExpectedRevision {
		writeError(w, catalogpg.ErrPullRequestChanged)
		return
	}
	active, err := s.Catalog.Pin(r.Context())
	if err != nil && !errors.Is(err, catalogpg.ErrNoActiveVersion) {
		writeError(w, err)
		return
	}
	if p.BaseVersionID != active.ID {
		writeError(w, catalogpg.ErrPullRequestChanged)
		return
	}
	changes, err := catalogmerge.Diff(p.BaseGraphJSON, p.GraphJSON)
	if err != nil {
		writeError(w, err)
		return
	}
	if len(changes) == 0 {
		writeError(w, catalogpg.ErrInvalidPullRequest)
		return
	}
	token, err := randomToken()
	if err != nil {
		writeError(w, err)
		return
	}
	v, err := s.Preparation.Prepare(r.Context(), "pr-version-"+token[:24], p.GraphJSON)
	if err != nil {
		writeError(w, err)
		return
	}
	preview, err := s.Review.Preview(r.Context(), v.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	p, err = s.Catalog.AttachPullRequestReview(r.Context(), p.ID, requestActor(r.Context()).ID, v.ID, preview.ID, active.ID, input.ExpectedRevision)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 201, map[string]any{"pull_request": p, "preview": preview})
}
func (s Server) acceptPullRequest(w http.ResponseWriter, r *http.Request) {
	if requestActor(r.Context()).Role != "admin" {
		writeError(w, ErrForbidden)
		return
	}
	var input struct {
		ExpectedRevision         int64  `json:"expected_revision"`
		ReviewID                 string `json:"review_id"`
		ApprovedResultSHA256     string `json:"approved_result_sha256"`
		AcknowledgeCommonChanges bool   `json:"acknowledge_common_changes"`
	}
	if err := decode(r, &input); err != nil {
		badRequest(w, err)
		return
	}
	p, err := s.Catalog.ReadPullRequest(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	// A lost HTTP response can be recovered by reading this same PR. Do not
	// replay or create a second publication after the transaction committed.
	if p.Status == "published" && p.ReviewID == input.ReviewID {
		stored, err := s.Catalog.ReadReview(r.Context(), p.ReviewID)
		if err == nil && stored.ResultSHA256 == input.ApprovedResultSHA256 {
			writeJSON(w, 200, p)
			return
		}
	}
	if p.Status != "open" {
		writeError(w, catalogpg.ErrPullRequestClosed)
		return
	}
	if p.Revision != input.ExpectedRevision || p.ReviewID != input.ReviewID {
		writeError(w, catalogpg.ErrPullRequestChanged)
		return
	}
	warnings, err := commonChangeWarnings(p.BaseGraphJSON, p.GraphJSON)
	if err != nil {
		writeError(w, err)
		return
	}
	if len(warnings) > 0 && !input.AcknowledgeCommonChanges {
		badRequest(w, errors.New("Подтвердите рассмотрение общих требований, исключений и изменений их охвата"))
		return
	}
	d := authority(r.Context())
	required := []string{}
	if d.Config.Enabled {
		if p.AuthorID == requestActor(r.Context()).ID {
			writeError(w, responsibility.ErrDenied)
			return
		}
		if err = s.authorizeAreaPR(r, p, "publish"); err != nil {
			writeError(w, err)
			return
		}
		required = requiredAreas(d, p)
	}
	err = s.Review.PublishPullRequest(r.Context(), input.ReviewID, input.ApprovedResultSHA256, catalogpg.PullRequestApproval{ID: p.ID, Revision: input.ExpectedRevision, ActorID: requestActor(r.Context()).ID, CommonChangesAcknowledged: len(warnings) > 0 && input.AcknowledgeCommonChanges, AuthorityRevision: d.Revision, RequiredAreas: required})
	if err != nil {
		writeError(w, err)
		return
	}
	p, err = s.Catalog.ReadPullRequest(r.Context(), p.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, p)
}
func (s Server) rejectPullRequest(w http.ResponseWriter, r *http.Request) {
	if requestActor(r.Context()).Role != "admin" {
		writeError(w, ErrForbidden)
		return
	}
	var input struct {
		ExpectedRevision int64  `json:"expected_revision"`
		Message          string `json:"message"`
	}
	if err := decode(r, &input); err != nil {
		badRequest(w, err)
		return
	}
	p, err := s.Catalog.RejectPullRequest(r.Context(), r.PathValue("id"), requestActor(r.Context()).ID, input.Message, input.ExpectedRevision)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, p)
}
func (s Server) commentPullRequest(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Message string `json:"message"`
	}
	if err := decode(r, &input); err != nil {
		badRequest(w, err)
		return
	}
	if err := s.Catalog.CommentPullRequest(r.Context(), r.PathValue("id"), requestActor(r.Context()).ID, input.Message); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 201, map[string]bool{"saved": true})
}
