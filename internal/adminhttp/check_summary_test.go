package adminhttp

import "testing"

func TestCheckSummaryIncludesHiddenFailureAndChanges(t *testing.T) {
	rows := []any{
		map[string]any{"id": "redis", "passed": true, "difference": map[string]any{"changes": nil}},
		map[string]any{"id": "foreign", "passed": false, "difference": map[string]any{"changes": []any{map[string]any{"kind": "removed"}}}},
	}
	s := summarizeChecks(rows, func(row map[string]any) bool { return row["id"] == "redis" })
	if s.Global.Total != 2 || s.Global.Failed != 1 || s.Visible.Passed != 1 || s.Visible.Changed != 0 || s.Other.Failed != 1 || s.Other.Changed != 1 {
		t.Fatalf("wrong summary: %+v", s)
	}
}
