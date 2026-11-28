package adminhttp

import "net/http"

// The suite is exposed for advice, not editable through this endpoint. Its hash
// and the existing publication guard continue to come from the server suite.
func (s Server) checkSuite(w http.ResponseWriter, r *http.Request) {
	hash, err := s.Review.Suite.Hash()
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"suite_sha256": hash, "checks": s.Review.Suite.Checks})
}
func (s Server) inventory(w http.ResponseWriter, r *http.Request) {
	after := r.URL.Query().Get("after")
	if len(after) > 1000 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "inventory cursor is too long"})
		return
	}
	inventory, err := s.Catalog.Inventory(r.Context(), after)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, inventory)
}
