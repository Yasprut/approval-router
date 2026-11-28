package adminhttp

import (
	"approvalrouter/internal/responsibility"
	"encoding/json"
	"strings"
	"testing"
)

func TestScopedImpactMasksForeignDifferenceDetails(t *testing.T) {
	g := responsibility.Graph{"resources": []any{map[string]any{"id": "redis", "name": "Redis"}, map[string]any{"id": "warehouse", "name": "Foreign warehouse"}}}
	c := responsibility.Config{Enabled: true, Areas: []responsibility.Area{{ID: "redis", RootID: "redis"}, {ID: "warehouse", RootID: "warehouse"}}, Grants: []responsibility.Grant{{AccountID: "a", AreaID: "redis", View: true}}}
	value := map[string]any{"changes": []any{
		map[string]any{"kind": "name", "before": "resource:redis: Old Redis", "after": "New Redis"},
		map[string]any{"kind": "name", "before": "resource:warehouse: Secret old name", "after": "Secret new name"},
		map[string]any{"kind": "candidates", "before": []any{"secret-person"}, "task": map[string]any{"ApprovalResourceID": "warehouse", "CandidateUserIDs": []any{"secret-person"}, "Evidence": []any{"secret-evidence"}}},
	}, "before": map[string]any{"status": "technical_failure", "error": "secret failure detail"}}
	result := filterScopedValue(value, "", c, "a", g, c.Project("a", g))
	data, _ := json.Marshal(result)
	if strings.Contains(string(data), "secret") || strings.Contains(string(data), "Secret") || !strings.Contains(string(data), "Old Redis") || !strings.Contains(string(data), "external-approver") {
		t.Fatalf("bad scoped details: %s", data)
	}
	if len(result.(map[string]any)["changes"].([]any)) != 2 {
		t.Fatal("foreign label must be hidden, foreign obligation retained")
	}
}
