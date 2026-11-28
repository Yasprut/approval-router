package adminhttp

import (
	"approvalrouter/internal/catalogpg"
	"approvalrouter/internal/responsibility"
	"net/http"
	"reflect"
)

func (s Server) researchScenarios(w http.ResponseWriter, r *http.Request) {
	out, err := s.Catalog.ResearchScenarios(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
func (s Server) updateResearchScenarios(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ExpectedRevision *int64                       `json:"expected_revision"`
		Scenarios        []catalogpg.ResearchScenario `json:"scenarios"`
	}
	if err := decode(r, &input); err != nil {
		badRequest(w, err)
		return
	}
	if input.ExpectedRevision == nil || input.Scenarios == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "expected_revision and scenarios array are required"})
		return
	}
	d := authority(r.Context())
	if d.Config.Enabled && !d.Config.Chief(requestActor(r.Context()).ID) {
		g, e := s.scopeInputGraph(r, nil)
		if e != nil {
			writeError(w, e)
			return
		}
		set, e := s.Catalog.ResearchScenarios(r.Context())
		if e != nil {
			writeError(w, e)
			return
		}
		if set.Revision != *input.ExpectedRevision {
			writeError(w, catalogpg.ErrScenariosChanged)
			return
		}
		submitted := map[string]catalogpg.ResearchScenario{}
		for _, item := range input.Scenarios {
			if !d.Config.Can(requestActor(r.Context()).ID, d.Config.ResourceArea(g, item.Request.ResourceID), "edit") {
				writeError(w, responsibility.ErrDenied)
				return
			}
			submitted[item.ID] = item
		}
		merged := []catalogpg.ResearchScenario{}
		for _, item := range set.Scenarios {
			if !d.Config.Can(requestActor(r.Context()).ID, d.Config.ResourceArea(g, item.Request.ResourceID), "view") {
				if _, exists := submitted[item.ID]; exists {
					writeError(w, responsibility.ErrDenied)
					return
				}
				merged = append(merged, item)
			} else if next, exists := submitted[item.ID]; exists {
				if !reflect.DeepEqual(item, next) && !d.Config.Can(requestActor(r.Context()).ID, d.Config.ResourceArea(g, item.Request.ResourceID), "edit") {
					writeError(w, responsibility.ErrDenied)
					return
				}
				merged = append(merged, next)
				delete(submitted, item.ID)
			} else if !d.Config.Can(requestActor(r.Context()).ID, d.Config.ResourceArea(g, item.Request.ResourceID), "edit") {
				writeError(w, responsibility.ErrDenied)
				return
			}
		}
		for _, item := range submitted {
			merged = append(merged, item)
		}
		input.Scenarios = merged
	}
	out, err := s.Catalog.UpdateResearchScenarios(r.Context(), *input.ExpectedRevision, input.Scenarios)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
