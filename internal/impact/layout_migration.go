package impact

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

	"approvalrouter/internal/catalog"
	"approvalrouter/internal/pbac"
)

type LayoutMigrationChoice struct {
	ResourceID string   `json:"resource_id"`
	AccessID   string   `json:"access_id"`
	LayoutIDs  []string `json:"layout_ids"`
	Problem    string   `json:"problem"`
}
type LayoutMigration struct {
	Graph     catalog.Graph           `json:"graph"`
	Assigned  int                     `json:"assigned"`
	Choices   []LayoutMigrationChoice `json:"choices"`
	Inspected int                     `json:"inspected"`
}

// Migration is a bounded preview of old Rego selection. Only a unique winner
// across every representative becomes an assignment; it never publishes data.
func PreviewLayoutMigration(ctx context.Context, data []byte, evaluator *pbac.Evaluator) (LayoutMigration, error) {
	parsed, err := catalog.ParseGraph(data)
	if err != nil {
		return LayoutMigration{}, err
	}
	var graph catalog.Graph
	if err := json.Unmarshal(data, &graph); err != nil {
		return LayoutMigration{}, err
	}
	result := LayoutMigration{Graph: graph, Choices: []LayoutMigrationChoice{}}
	if graph.PolicySemanticsVersion >= catalog.AssignedLayoutPolicySemanticsVersion {
		return result, nil
	}
	boundaries := graph
	boundaries.Policies = nil // Only layout conditions influence legacy selection.
	for i, resource := range graph.Resources {
		if !resource.Requestable {
			continue
		}
		accesses, err := parsed.RequestableAccessTypes(resource.ID)
		if err != nil {
			return result, err
		}
		assigned := map[string]string{}
		for _, access := range accesses {
			plan, err := BuildPlanForPairs(boundaries, boundaries, "research", 512, false, []Pair{{resource.ID, access}})
			if err != nil {
				return result, err
			}
			ids := map[string]bool{}
			complete := len(plan.Scenarios) == plan.TotalScenarios
			missing := false
			for _, scenario := range plan.Scenarios {
				if result.Inspected >= 8192 {
					complete = false
					break
				}
				decision, err := evaluator.EvaluateGraphBrief(ctx, "migration", parsed, pbac.Request{ResourceID: resource.ID, Access: access, DurationDays: scenario.Request.DurationDays, Purpose: scenario.Request.Purpose})
				if err != nil {
					return result, err
				}
				result.Inspected++
				if decision.SelectedLayoutID == "" {
					missing = true
					for _, id := range decision.MatchedLayoutIDs {
						ids[id] = true
					}
				} else {
					ids[decision.SelectedLayoutID] = true
				}
			}
			if complete && !missing && len(ids) == 1 {
				for id := range ids {
					assigned[access] = id
				}
				result.Assigned++
			} else {
				choice := LayoutMigrationChoice{ResourceID: resource.ID, AccessID: access, LayoutIDs: []string{}, Problem: "Прежние условия не дают одного порядка для всех заявок; назначьте схему явно."}
				if !complete {
					choice.Problem = "Исследование ограничено; назначение не предложено автоматически."
				}
				for id := range ids {
					choice.LayoutIDs = append(choice.LayoutIDs, id)
				}
				sort.Strings(choice.LayoutIDs)
				result.Choices = append(result.Choices, choice)
			}
		}
		result.Graph.Resources[i].AccessLayoutIDs = assigned
		if len(assigned) == len(accesses) && len(accesses) > 0 {
			first := assigned[accesses[0]]
			same := true
			for _, id := range assigned {
				same = same && id == first
			}
			if same {
				result.Graph.Resources[i].LayoutID = first
				result.Graph.Resources[i].AccessLayoutIDs = nil
			}
		}
	}
	result.Graph.PolicySemanticsVersion = catalog.AssignedLayoutPolicySemanticsVersion
	for i := range result.Graph.Layouts {
		result.Graph.Layouts[i].Conditions = nil
		result.Graph.Layouts[i].ReplacesLayoutIDs = nil
	}
	// Suggest a category default only when existing general assignments agree.
	for i, category := range result.Graph.Categories {
		id, same := "", true
		for _, resource := range result.Graph.Resources {
			if resource.CategoryID != category.ID || !resource.Requestable {
				continue
			}
			if resource.LayoutID == "" || (id != "" && id != resource.LayoutID) {
				same = false
			}
			id = resource.LayoutID
		}
		if same {
			result.Graph.Categories[i].DefaultLayoutID = id
		}
	}
	if err := result.Graph.Validate(); err != nil {
		return result, fmt.Errorf("migration preview: %w", err)
	}
	return result, nil
}
