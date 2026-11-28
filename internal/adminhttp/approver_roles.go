package adminhttp

import (
	"approvalrouter/internal/catalog"
	"approvalrouter/internal/impact"
	"encoding/json"
	"net/http"
)

func (s Server) approverRoles(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Graph  json.RawMessage `json:"graph"`
		Policy catalog.Policy  `json:"policy"`
		Source string          `json:"source"`
	}
	if err := decode(r, &input); err != nil {
		badRequest(w, err)
		return
	}
	result, err := impact.InspectRoles(r.Context(), input.Graph, input.Policy, input.Source, s.Review.Calculator.PBAC)
	if err != nil {
		badRequest(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
