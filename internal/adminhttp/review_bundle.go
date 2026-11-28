package adminhttp

import (
	"approvalrouter/internal/catalogpg"
	"approvalrouter/internal/impact"
	"approvalrouter/internal/route"
	"context"
	"errors"
	"net/http"
	"time"
)

// This read-only export binds human discussion to a saved mandatory preview.
// It neither records an approval nor makes a stale preview publishable.
func (s Server) reviewBundle(w http.ResponseWriter, r *http.Request) {
	if err := s.authorizeReview(r, r.PathValue("id")); err != nil {
		writeError(w, err)
		return
	}
	preview, err := s.Review.ReadPreview(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	candidate, err := s.Catalog.Prepared(r.Context(), preview.CandidateVersionID)
	if err != nil {
		writeError(w, err)
		return
	}
	var base *catalogpg.Version
	if preview.BaseActiveID != "" {
		value, err := s.Catalog.Prepared(r.Context(), preview.BaseActiveID)
		if err != nil {
			writeError(w, err)
			return
		}
		base = &value
	}
	var baseValue any
	if base != nil {
		baseValue = versionResponse(*base, nil)
	}
	stored, err := s.Catalog.ReadReview(r.Context(), preview.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	var analysis any
	if id := r.URL.Query().Get("impact_id"); id != "" {
		report, err := (impact.Service{Review: s.Review}).Read(r.Context(), id)
		if err != nil {
			writeError(w, err)
			return
		}
		if err := s.authorizeImpact(r, report); err != nil {
			writeError(w, err)
			return
		}
		if report.CandidateVersionID != preview.CandidateVersionID || report.BaseVersionID != preview.BaseActiveID || report.AvailabilityRevision != preview.AvailabilityRevision || report.AvailabilityDate != preview.AvailabilityDate {
			badRequest(w, route.ErrInvalidRequest)
			return
		}
		analysis = report
	}
	// The browser chooses a filename. Keeping Content-Type JSON also permits
	// opening a shared bundle URL without automatically initiating a download.
	stale, err := s.previewStaleReasons(r.Context(), preview.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"stale_reasons": stale, "format_version": 1, "purpose": "human_review_only", "preview": preview, "candidate": versionResponse(candidate, nil), "base": baseValue, "impact": analysis, "mandatory_result_bytes_base64": []byte(stored.ResultJSON), "publication_requires": "fresh_mandatory_preview_id_and_result_sha256"})
}

// Freshness is advisory UI feedback. Publish still performs its existing atomic
// ID, digest, source, availability and active-version checks in PostgreSQL.
func (s Server) previewStaleReasons(ctx context.Context, id string) ([]string, error) {
	p, err := s.Review.ReadPreview(ctx, id)
	if err != nil {
		return nil, err
	}
	record, err := s.Catalog.ReadReview(ctx, id)
	if err != nil {
		return nil, err
	}
	reasons := []string{}
	if p.PublishedAt != nil {
		return reasons, nil
	}
	active, err := s.Catalog.PinSnapshot(ctx)
	if err != nil && !errors.Is(err, catalogpg.ErrNoActiveVersion) {
		return nil, err
	}
	if active.Metadata().ID != p.BaseActiveID {
		reasons = append(reasons, "active_version_changed")
	}
	a, err := s.Availability.Pin(ctx)
	if err != nil {
		return nil, err
	}
	if a.Revision() != p.AvailabilityRevision {
		reasons = append(reasons, "availability_changed")
	}
	at := time.Now()
	if s.Review.Now != nil {
		at = s.Review.Now()
	}
	if s.Review.BusinessZone == nil {
		return nil, route.ErrInvalidRequest
	}
	if at.In(s.Review.BusinessZone).Format(time.DateOnly) != p.AvailabilityDate {
		reasons = append(reasons, "business_date_changed")
	}
	hash, err := s.Review.Suite.Hash()
	if err != nil {
		return nil, err
	}
	if hash != record.SuiteSHA256 {
		reasons = append(reasons, "suite_changed")
	}
	if p.DraftID != "" {
		d, err := s.Catalog.ReadDraft(ctx, p.DraftID)
		if err != nil {
			return nil, err
		}
		if d.Revision != p.DraftRevision {
			reasons = append(reasons, "draft_changed")
		}
	}
	return reasons, nil
}
func (s Server) previewFreshness(w http.ResponseWriter, r *http.Request) {
	if err := s.authorizeReview(r, r.PathValue("id")); err != nil {
		writeError(w, err)
		return
	}
	reasons, err := s.previewStaleReasons(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"stale_reasons": reasons})
}
