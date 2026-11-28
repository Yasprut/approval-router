package adminhttp

import (
	"approvalrouter/internal/catalog"
	"approvalrouter/internal/impact"
	"approvalrouter/internal/responsibility"
	"encoding/json"
	"net/http"
)

func (s Server) layoutMigration(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Graph json.RawMessage `json:"graph"`
	}
	if err := decode(r, &input); err != nil {
		badRequest(w, err)
		return
	}
	result, err := impact.PreviewLayoutMigration(r.Context(), input.Graph, s.Review.Calculator.PBAC)
	if err != nil {
		badRequest(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s Server) policyContext(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Graph      json.RawMessage `json:"graph"`
		ResourceID string          `json:"resource_id"`
		CategoryID string          `json:"category_id"`
		LayoutID   string          `json:"layout_id"`
		PolicyID   string          `json:"policy_id"`
		AccessID   string          `json:"access_id"`
	}
	if err := decode(r, &input); err != nil {
		badRequest(w, err)
		return
	}
	if input.LayoutID != "" || input.PolicyID != "" {
		result, err := impact.InspectRouteContext(r.Context(), input.Graph, impact.RouteContextSelection{LayoutID: input.LayoutID, PolicyID: input.PolicyID, ResourceID: input.ResourceID, CategoryID: input.CategoryID, AccessID: input.AccessID}, s.Review.Calculator.PBAC)
		if err != nil {
			badRequest(w, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
		return
	}
	result, err := impact.InspectContext(r.Context(), input.Graph, input.ResourceID, input.CategoryID, s.Review.Calculator.PBAC)
	if err != nil {
		badRequest(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s Server) policyInteractions(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Graph    json.RawMessage `json:"graph"`
		PolicyID string          `json:"policy_id"`
	}
	if err := decode(r, &input); err != nil {
		badRequest(w, err)
		return
	}
	result, err := impact.InspectInteractions(r.Context(), input.Graph, input.PolicyID, s.Review.Calculator.PBAC)
	if err != nil {
		badRequest(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s Server) policyScope(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Graph    json.RawMessage `json:"graph"`
		PolicyID string          `json:"policy_id"`
	}
	if err := decode(r, &input); err != nil {
		badRequest(w, err)
		return
	}
	result, err := impact.PolicyScope(r.Context(), input.Graph, input.PolicyID, s.Review.Calculator.PBAC)
	if err != nil {
		badRequest(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s Server) analyzeImpact(w http.ResponseWriter, r *http.Request) {
	var input impact.Input
	if err := decode(r, &input); err != nil {
		badRequest(w, err)
		return
	}
	if err := s.authorizeVersion(r, input.CandidateVersionID); err != nil {
		writeError(w, err)
		return
	}
	service := impact.Service{Review: s.Review}
	if !chief(r) {
		version, e := s.Catalog.Prepared(r.Context(), input.CandidateVersionID)
		if e != nil {
			writeError(w, e)
			return
		}
		graph, e := responsibility.Parse(version.SnapshotJSON)
		if e != nil {
			writeError(w, e)
			return
		}
		c, account := authority(r.Context()).Config, requestActor(r.Context()).ID
		for _, id := range input.FocusResourceIDs {
			if !c.Can(account, c.ResourceArea(graph, id), "view") {
				writeError(w, ErrForbidden)
				return
			}
		}
		service.ScopeAccountID = account
		service.PlanProjection = func(g catalog.Graph) catalog.Graph {
			data, _ := json.Marshal(g)
			full, _ := responsibility.Parse(data)
			var projected catalog.Graph
			_ = json.Unmarshal(responsibility.Encode(c.Project(account, full).Graph), &projected)
			return projected
		}
	}
	result, err := service.Analyze(r.Context(), input)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, result)
}
func (s Server) getImpact(w http.ResponseWriter, r *http.Request) {
	result, err := (impact.Service{Review: s.Review}).Read(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.authorizeImpact(r, result); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s Server) explainImpact(w http.ResponseWriter, r *http.Request) {
	var input struct{}
	if err := decode(r, &input); err != nil {
		badRequest(w, err)
		return
	}
	report, err := (impact.Service{Review: s.Review}).Read(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.authorizeImpact(r, report); err != nil {
		writeError(w, err)
		return
	}
	result, err := (impact.Service{Review: s.Review}).Explain(r.Context(), r.PathValue("id"), r.PathValue("case"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s Server) authorizeImpact(r *http.Request, report impact.Report) error {
	if err := s.authorizeVersion(r, report.CandidateVersionID); err != nil {
		return err
	}
	if chief(r) {
		return nil
	}
	account, c := requestActor(r.Context()).ID, authority(r.Context()).Config
	if report.ScopeAccountID != account {
		return ErrForbidden
	}
	version, err := s.Catalog.Prepared(r.Context(), report.CandidateVersionID)
	if err != nil {
		return err
	}
	g, err := responsibility.Parse(version.SnapshotJSON)
	if err != nil {
		return err
	}
	for _, pair := range report.Plan.Pairs {
		if !c.Can(account, c.ResourceArea(g, pair.ResourceID), "view") {
			return ErrForbidden
		}
	}
	return nil
}
