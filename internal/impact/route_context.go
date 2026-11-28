package impact

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"

	"approvalrouter/internal/catalog"
	"approvalrouter/internal/pbac"
	"approvalrouter/internal/route"
)

// RouteContextSelection narrows a view, never the saved rule or layout.
type RouteContextSelection struct {
	LayoutID   string `json:"layout_id,omitempty"`
	PolicyID   string `json:"policy_id,omitempty"`
	ResourceID string `json:"resource_id,omitempty"`
	CategoryID string `json:"category_id,omitempty"`
	AccessID   string `json:"access_id,omitempty"`
}

type Compatibility struct {
	PolicyID string         `json:"policy_id"`
	Status   string         `json:"status"` // compatible, incompatible, unknown
	Witness  *route.Request `json:"witness,omitempty"`
	Pairs    []Pair         `json:"pairs"`
	Complete bool           `json:"complete"`
	Problem  string         `json:"problem,omitempty"`
}

type LayoutContext struct {
	LayoutID string          `json:"layout_id"`
	Status   string          `json:"status"`
	Witness  *route.Request  `json:"witness,omitempty"`
	Policies []Compatibility `json:"policies"`
	Complete bool            `json:"complete"`
	Problem  string          `json:"problem,omitempty"`
}

type RouteContext struct {
	Selection          RouteContextSelection          `json:"selection"`
	InputFingerprint   string                         `json:"input_fingerprint"`
	Layouts            []LayoutContext                `json:"layouts"`
	Complete           bool                           `json:"complete"`
	InspectedScenarios int                            `json:"inspected_scenarios"`
	ScenarioLimit      int                            `json:"scenario_limit"`
	AssignmentWarnings map[string][]AssignmentWarning `json:"assignment_warnings"`
	WarningsTruncated  bool                           `json:"warnings_truncated"`
	Problem            string                         `json:"problem,omitempty"`
}

// InspectRouteContext witnesses simultaneous predicates in Rego. A layout is
// represented as a condition-only item: research does not force layout choice,
// apply exceptions or resolve people. Only exhaustive, valid partitions justify
// hiding a policy. Invalid actions remain editable, invalid conditions unknown.
func InspectRouteContext(ctx context.Context, data []byte, selection RouteContextSelection, evaluator *pbac.Evaluator) (RouteContext, error) {
	return inspectRouteContext(ctx, data, selection, evaluator, MaxScenarios)
}

func inspectRouteContext(ctx context.Context, data []byte, selection RouteContextSelection, evaluator *pbac.Evaluator, limit int) (RouteContext, error) {
	parsed, graph, err := catalog.ParseResearchGraph(data)
	if err != nil {
		return RouteContext{}, err
	}
	identity, _ := json.Marshal(selection)
	hash := sha256.New()
	hash.Write(data)
	hash.Write(identity)
	result := RouteContext{Selection: selection, InputFingerprint: hex.EncodeToString(hash.Sum(nil)), Layouts: []LayoutContext{}, Complete: true, ScenarioLimit: limit}
	if selection.AccessID != "" {
		known := false
		for _, category := range graph.Categories {
			for _, access := range category.AccessTypes {
				known = known || access.ID == selection.AccessID
			}
		}
		if !known {
			return result, fmt.Errorf("unknown context access type")
		}
		if selection.ResourceID != "" {
			if err := parsed.CheckRequestedAccess(selection.ResourceID, selection.AccessID); err != nil {
				return result, err
			}
		}
	}
	static, err := InspectContext(ctx, data, selection.ResourceID, selection.CategoryID, evaluator)
	if err != nil {
		return result, err
	}
	result.Complete = static.Complete
	result.AssignmentWarnings, result.WarningsTruncated = static.AssignmentWarnings, static.WarningsTruncated
	var focus *catalog.Policy
	for i := range graph.Policies {
		if graph.Policies[i].ID == selection.PolicyID {
			focus = &graph.Policies[i]
		}
	}
	if selection.PolicyID != "" && focus == nil {
		return result, fmt.Errorf("policy does not exist in this graph")
	}
	var policies []catalog.Policy
	for _, p := range graph.Policies {
		if static.InvalidConditions[p.ID] == "" {
			policies = append(policies, catalog.Policy{ID: "policy:" + p.ID, Conditions: p.Conditions, ResourceScope: p.ResourceScope})
		}
	}
	found := selection.LayoutID == ""
	for _, layout := range graph.Layouts {
		if selection.LayoutID != "" && layout.ID != selection.LayoutID {
			continue
		}
		found = true
		current := LayoutContext{LayoutID: layout.ID, Status: "unknown", Policies: []Compatibility{}, Problem: static.InvalidLayoutConditions[layout.ID]}
		focusProblem := ""
		if focus != nil {
			focusProblem = static.InvalidConditions[focus.ID]
		}
		var pairs []Pair
		staticPolicies := map[string]bool{}
		for _, pair := range static.Pairs {
			if !slices.Contains(pair.LayoutIDs, layout.ID) || (selection.AccessID != "" && pair.AccessID != selection.AccessID) ||
				(focus != nil && !slices.Contains(pair.PolicyIDs, focus.ID)) {
				continue
			}
			pairs = append(pairs, pair.Pair)
			for _, id := range pair.PolicyIDs {
				staticPolicies[id] = true
			}
		}
		for _, p := range graph.Policies {
			current.Policies = append(current.Policies, Compatibility{PolicyID: p.ID, Status: "unknown", Pairs: []Pair{}, Problem: static.InvalidConditions[p.ID]})
		}
		if current.Problem != "" || focusProblem != "" {
			if focusProblem != "" {
				current.Problem = focusProblem
			}
			result.Complete = false
			result.Layouts = append(result.Layouts, current)
			continue
		}
		items := []catalog.Policy{{ID: "layout:" + layout.ID, Conditions: layout.Conditions}}
		boundaries := graph
		boundaries.Layouts = []catalog.Layout{layout}
		boundaries.Policies = nil
		for _, p := range policies {
			if staticPolicies[p.ID[len("policy:"):]] {
				items = append(items, p)
				boundaries.Policies = append(boundaries.Policies, p)
			}
		}
		remaining := limit - result.InspectedScenarios
		// Build even when the shared budget is exhausted to distinguish an empty
		// static domain from unsearched dynamic conditions.
		plan, err := BuildPlanForPairs(boundaries, boundaries, "research", max(1, min(512, remaining)), false, pairs)
		if err != nil {
			return result, err
		}
		inspected := 0
		witnesses := map[string]*route.Request{}
		matchedPairs := map[string][]Pair{}
		for _, scenario := range plan.Scenarios {
			if result.InspectedScenarios >= limit {
				break
			}
			ids, err := evaluator.ResearchPolicies(ctx, parsed, items, pbac.Request{ResourceID: scenario.Request.ResourceID, Access: scenario.Request.AccessTypeID, DurationDays: scenario.Request.DurationDays, Purpose: scenario.Request.Purpose}, false)
			if err != nil {
				// A failed evaluation proves nothing. Retain already witnessed items.
				current.Problem = err.Error()
				break
			}
			inspected++
			result.InspectedScenarios++
			if !slices.Contains(ids, "layout:"+layout.ID) || (focus != nil && !slices.Contains(ids, "policy:"+focus.ID)) {
				continue
			}
			request := scenario.Request
			if current.Witness == nil {
				current.Witness, current.Status = &request, "compatible"
			}
			for _, id := range ids {
				if witnesses[id] == nil {
					witnesses[id] = &request
				}
				pair := Pair{request.ResourceID, request.AccessTypeID}
				if !slices.Contains(matchedPairs[id], pair) {
					matchedPairs[id] = append(matchedPairs[id], pair)
				}
			}
		}
		current.Complete = static.Complete && inspected == plan.TotalScenarios && current.Problem == ""
		if current.Complete && current.Witness == nil {
			current.Status = "incompatible"
			current.Problem = "Нет допустимой заявки, совместной для условий схемы и контекста на текущем графе. Проверьте условия или уточните область просмотра."
		}
		for i := range current.Policies {
			p := &current.Policies[i]
			p.Complete = p.Problem == "" && (current.Complete || (static.Complete && !staticPolicies[p.PolicyID]))
			if witness := witnesses["policy:"+p.PolicyID]; witness != nil {
				p.Status, p.Witness, p.Pairs = "compatible", witness, matchedPairs["policy:"+p.PolicyID]
			} else if p.Complete {
				p.Status = "incompatible"
			}
			if p.Problem != "" {
				result.Complete = false
			}
		}
		result.Complete = result.Complete && current.Complete
		result.Layouts = append(result.Layouts, current)
	}
	if !found {
		return result, fmt.Errorf("layout does not exist in this graph")
	}
	return result, nil
}
