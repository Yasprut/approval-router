package impact

import (
	"context"
	"fmt"
	"slices"

	"approvalrouter/internal/catalog"
	"approvalrouter/internal/pbac"
	"approvalrouter/internal/route"
)

type Interaction struct {
	PolicyID string         `json:"policy_id"`
	Status   string         `json:"status"` // interacts, no_intersection, unknown
	Witness  *route.Request `json:"witness,omitempty"`
}
type Interactions struct {
	PolicyID           string        `json:"policy_id"`
	Items              []Interaction `json:"items"`
	Complete           bool          `json:"complete"`
	InspectedScenarios int           `json:"inspected_scenarios"`
}

// Intersections are witnessed by Rego, never inferred from a second condition
// engine. Incomplete research leaves unwitnessed interactions unknown.
func InspectInteractions(ctx context.Context, data []byte, policyID string, evaluator *pbac.Evaluator) (Interactions, error) {
	parsed, graph, err := catalog.ParseResearchGraph(data)
	if err != nil {
		return Interactions{}, err
	}
	result := Interactions{PolicyID: policyID, Items: []Interaction{}}
	var items []catalog.Policy
	valid := map[string]bool{}
	found := false
	for _, policy := range graph.Policies {
		found = found || policy.ID == policyID
		if parsed.ValidateResearchConditions(policy.Conditions) == nil && parsed.ValidateResearchScope(policy.ResourceScope) == nil {
			items = append(items, catalog.Policy{ID: policy.ID, Conditions: policy.Conditions, ResourceScope: policy.ResourceScope})
			valid[policy.ID] = true
		}
		if policy.ID != policyID {
			result.Items = append(result.Items, Interaction{PolicyID: policy.ID, Status: "unknown"})
		}
	}
	if !found {
		return result, fmt.Errorf("policy does not exist in this graph")
	}
	if !valid[policyID] {
		return result, nil
	}
	contextResult, err := InspectContext(ctx, data, "", "", evaluator)
	if err != nil {
		return result, err
	}
	var pairs []Pair
	staticOverlap := map[string]bool{}
	for _, pair := range contextResult.Pairs {
		if !slices.Contains(pair.PolicyIDs, policyID) {
			continue
		}
		pairs = append(pairs, pair.Pair)
		for _, id := range pair.PolicyIDs {
			staticOverlap[id] = true
		}
	}
	// Remove irrelevant dynamic boundaries to spend the finite budget on the
	// current policy's intersections. This does not select approval tasks.
	boundaries := graph
	boundaries.Layouts = nil
	boundaries.Policies = nil
	for _, item := range items {
		if staticOverlap[item.ID] {
			boundaries.Policies = append(boundaries.Policies, item)
		}
	}
	plan, err := BuildPlanForPairs(boundaries, boundaries, "research", 512, false, pairs)
	if err != nil {
		return result, err
	}
	witnesses := map[string]*route.Request{}
	for _, scenario := range plan.Scenarios {
		ids, err := evaluator.ResearchPolicies(ctx, parsed, items, pbac.Request{ResourceID: scenario.Request.ResourceID, Access: scenario.Request.AccessTypeID, DurationDays: scenario.Request.DurationDays, Purpose: scenario.Request.Purpose}, false)
		if err != nil {
			return result, err
		}
		result.InspectedScenarios++
		if !slices.Contains(ids, policyID) {
			continue
		}
		for _, id := range ids {
			if witnesses[id] == nil {
				request := scenario.Request
				witnesses[id] = &request
			}
		}
	}
	result.Complete = contextResult.Complete && len(plan.Scenarios) == plan.TotalScenarios
	for index := range result.Items {
		item := &result.Items[index]
		if witnesses[item.PolicyID] != nil {
			item.Status = "interacts"
			item.Witness = witnesses[item.PolicyID]
		} else if valid[item.PolicyID] && (result.Complete || (contextResult.Complete && !staticOverlap[item.PolicyID])) {
			item.Status = "no_intersection"
		}
	}
	return result, nil
}
