package adminhttp

import (
	"approvalrouter/internal/responsibility"
	"testing"
)

func TestRequirementUpdatesHideForeignPolicyAndIncludeRemovedApplicablePolicy(t *testing.T) {
	before, _ := responsibility.Parse([]byte(`{"format_version":1,"resources":[{"id":"redis","category_id":"database","requestable":true},{"id":"warehouse","category_id":"warehouse","requestable":true}],"categories":[{"id":"database","name":"DB"},{"id":"warehouse","name":"WH"}],"policies":[{"id":"local","name":"Upstream DB policy","protected":true,"conditions":[{"kind":"category_eq","value":"database"}],"tasks":[]},{"id":"foreign","name":"Secret warehouse policy","conditions":[{"kind":"category_eq","value":"warehouse"}],"tasks":[]}]}`))
	after, _ := responsibility.Parse(responsibility.Encode(before))
	rows := responsibility.Rows(after, "policies")
	rows[1]["name"] = "Changed secret warehouse policy"
	after["policies"] = []any{rows[1]}
	c := responsibility.Config{Enabled: true, Areas: []responsibility.Area{{ID: "redis", RootID: "redis"}, {ID: "warehouse", RootID: "warehouse"}}, Grants: []responsibility.Grant{{AccountID: "a", AreaID: "redis", View: true}}}
	updates, err := visibleRequirementUpdates(c, "a", before, after)
	if err != nil || len(updates) != 1 || updates[0]["id"] != "local" || updates[0]["kind"] != "removed" {
		t.Fatalf("bad scoped updates: %v %v", updates, err)
	}
}
func TestRequirementChangesDetectStageReorderingOncePerStage(t *testing.T) {
	before := responsibility.Graph{"common_stages": []any{map[string]any{"id": "owner"}, map[string]any{"id": "security"}}}
	after := responsibility.Graph{"common_stages": []any{map[string]any{"id": "security"}, map[string]any{"id": "owner"}}}
	changes := requirementChanges(before, after)
	if len(changes) != 2 {
		t.Fatalf("reordering lost: %v", changes)
	}
}
