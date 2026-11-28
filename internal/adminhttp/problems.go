package adminhttp

import (
	"approvalrouter/internal/impact"
	"context"
	"encoding/json"
	"net/http"
	"time"
)

func (s Server) approvalProblems(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Graph  json.RawMessage `json:"graph"`
		Before json.RawMessage `json:"before,omitempty"`
	}
	if err := decode(r, &input); err != nil {
		badRequest(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	out, err := impact.CompareApprovalProblems(ctx, input.Graph, input.Before, s.Review.Calculator.PBAC)
	if err != nil {
		badRequest(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
