package adminhttp

// Totals are calculated before restricting case details. Aggregate status may
// be shared; foreign requests, resources and routes must remain hidden.
type checkCounts struct {
	Total   int `json:"total"`
	Passed  int `json:"passed"`
	Failed  int `json:"failed"`
	Changed int `json:"changed"`
}
type checkSummary struct {
	Global  checkCounts `json:"global"`
	Visible checkCounts `json:"visible"`
	Other   checkCounts `json:"other"`
}

func summarizeChecks(rows []any, visible func(map[string]any) bool) checkSummary {
	var summary checkSummary
	for _, raw := range rows {
		row, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		passed, _ := row["passed"].(bool)
		unavailable, _ := row["active_unavailable"].(bool)
		difference, _ := row["difference"].(map[string]any)
		changes, _ := difference["changes"].([]any)
		changed := unavailable || len(changes) > 0
		add := func(count *checkCounts) {
			count.Total++
			if passed {
				count.Passed++
			} else {
				count.Failed++
			}
			if changed {
				count.Changed++
			}
		}
		add(&summary.Global)
		if visible(row) {
			add(&summary.Visible)
		} else {
			add(&summary.Other)
		}
	}
	return summary
}
