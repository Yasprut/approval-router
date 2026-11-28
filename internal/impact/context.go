package impact

import (
	"context"
	"fmt"
	"strings"

	"approvalrouter/internal/catalog"
	"approvalrouter/internal/pbac"
)

type ContextPair struct {
	Pair
	PolicyIDs []string `json:"policy_ids"`
	LayoutIDs []string `json:"layout_ids"`
}
type PolicyContext struct {
	Pairs                   []ContextPair                  `json:"pairs"`
	InvalidConditions       map[string]string              `json:"invalid_conditions"`
	InvalidLayoutConditions map[string]string              `json:"invalid_layout_conditions"`
	AssignmentWarnings      map[string][]AssignmentWarning `json:"assignment_warnings"`
	WarningsTruncated       bool                           `json:"warnings_truncated"`
	Complete                bool                           `json:"complete"`
	InspectedPairs          int                            `json:"inspected_pairs"`
}

// InspectContext uses only policy conditions. Broken conditions remain visible
// as unknown; unfinished tasks do not prevent exploring a new rule's scope.
func InspectContext(ctx context.Context, data []byte, resourceID, categoryID string, evaluator *pbac.Evaluator) (PolicyContext, error) {
	parsed, graph, err := catalog.ParseResearchGraph(data)
	if err != nil {
		return PolicyContext{}, err
	}
	result := PolicyContext{Pairs: []ContextPair{}, InvalidConditions: map[string]string{}, InvalidLayoutConditions: map[string]string{}, AssignmentWarnings: map[string][]AssignmentWarning{}, Complete: true}
	if resourceID != "" {
		found := false
		for _, r := range graph.Resources {
			found = found || r.ID == resourceID
		}
		if !found {
			return PolicyContext{}, catalog.ErrUnknownResource
		}
	}
	if categoryID != "" {
		found := false
		for _, c := range graph.Categories {
			found = found || c.ID == categoryID
		}
		if !found {
			return PolicyContext{}, fmt.Errorf("unknown context category")
		}
	}
	var items []catalog.Policy
	warningCount := 0
	linkCount := 0
	for _, policy := range graph.Policies {
		if err := parsed.ValidateResearchScope(policy.ResourceScope); err != nil {
			result.InvalidConditions[policy.ID] = err.Error()
			continue
		}
		if err := parsed.ValidateResearchConditions(policy.Conditions); err != nil {
			result.InvalidConditions[policy.ID] = err.Error()
			continue
		}
		items = append(items, catalog.Policy{ID: "policy:" + policy.ID, Conditions: policy.Conditions, ResourceScope: policy.ResourceScope})
	}
	for _, layout := range graph.Layouts {
		if graph.PolicySemanticsVersion >= catalog.AssignedLayoutPolicySemanticsVersion {
			continue
		}
		if err := parsed.ValidateResearchConditions(layout.Conditions); err != nil {
			result.InvalidLayoutConditions[layout.ID] = err.Error()
			continue
		}
		items = append(items, catalog.Policy{ID: "layout:" + layout.ID, Conditions: layout.Conditions})
	}
	for _, resource := range graph.Resources {
		if !resource.Requestable || (resourceID != "" && resource.ID != resourceID) || (categoryID != "" && resource.CategoryID != categoryID) {
			continue
		}
		accesses, err := parsed.RequestableAccessTypes(resource.ID)
		if err != nil {
			return PolicyContext{}, err
		}
		for _, access := range accesses {
			if result.InspectedPairs == 4096 {
				result.Complete = false
				return result, nil
			}
			result.InspectedPairs++
			ids, err := evaluator.ResearchPolicies(ctx, parsed, items, pbac.Request{ResourceID: resource.ID, Access: access}, true)
			if err != nil {
				return PolicyContext{}, err
			}
			if linkCount+len(ids) > 65536 {
				result.Complete = false
				return result, nil
			}
			linkCount += len(ids)
			pair := ContextPair{Pair: Pair{resource.ID, access}, PolicyIDs: []string{}, LayoutIDs: []string{}}
			for _, id := range ids {
				if strings.HasPrefix(id, "layout:") {
					pair.LayoutIDs = append(pair.LayoutIDs, strings.TrimPrefix(id, "layout:"))
				} else {
					pair.PolicyIDs = append(pair.PolicyIDs, strings.TrimPrefix(id, "policy:"))
				}
			}
			if graph.PolicySemanticsVersion >= catalog.AssignedLayoutPolicySemanticsVersion {
				assigned := graph.AssignedLayout(resource.ID, access)
				for _, layout := range graph.Layouts {
					if layout.ID == assigned {
						pair.LayoutIDs = append(pair.LayoutIDs, assigned)
					}
				}
			}
			result.Pairs = append(result.Pairs, pair)
			for _, policy := range graph.Policies {
				matched := false
				for _, id := range pair.PolicyIDs {
					matched = matched || id == policy.ID
				}
				if !matched {
					continue
				}
				warnings := Scope{Warnings: result.AssignmentWarnings[policy.ID]}
				for _, task := range policy.Tasks {
					if task.RoleID == "" {
						continue
					}
					targets := []string{resource.ID}
					if task.Source == "reverse_uses" {
						targets = nil
						for _, use := range graph.Uses {
							if use.ProviderID == resource.ID {
								targets = append(targets, use.ConsumerID)
							}
						}
						if len(targets) == 0 {
							warnings.warn(AssignmentWarning{TaskID: task.ID, ResourceID: resource.ID, Code: "no_using_resources"})
						}
					}
					for _, target := range targets {
						assignments := parsed.AssignmentsFor(target, task.RoleID)
						if len(assignments) == 0 {
							warnings.warn(AssignmentWarning{TaskID: task.ID, ResourceID: target, Code: "no_assignment"})
						}
						for _, assignment := range assignments {
							if assignment.SubjectKind == "group" && len(parsed.GroupMemberships(assignment.SubjectID)) == 0 {
								warnings.warn(AssignmentWarning{TaskID: task.ID, ResourceID: target, GroupID: assignment.SubjectID, Code: "empty_group"})
							}
						}
					}
				}
				added := len(warnings.Warnings) - len(result.AssignmentWarnings[policy.ID])
				if warningCount+added <= 2048 {
					warningCount += added
					result.AssignmentWarnings[policy.ID] = warnings.Warnings
				} else {
					result.WarningsTruncated = true
				}
			}
		}
	}
	return result, nil
}
