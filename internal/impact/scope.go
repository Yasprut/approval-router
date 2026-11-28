// Package impact provides bounded administrative research, separate from the
// mandatory publication checks and the working gRPC response.
package impact

import (
	"approvalrouter/internal/catalog"
	"approvalrouter/internal/pbac"
	"context"
	"encoding/json"
	"errors"
	"strings"
)

type Pair struct {
	ResourceID string `json:"resource_id"`
	AccessID   string `json:"access_id"`
}
type AssignmentWarning struct {
	TaskID     string `json:"task_id"`
	ResourceID string `json:"resource_id"`
	Code       string `json:"code"`
	GroupID    string `json:"group_id,omitempty"`
}
type Scope struct {
	PolicyID       string              `json:"policy_id"`
	Pairs          []Pair              `json:"pairs"`
	PairCount      int                 `json:"pair_count"`
	Dependencies   []catalog.Condition `json:"request_dependencies"`
	Warnings       []AssignmentWarning `json:"warnings"`
	Complete       bool                `json:"complete"`
	InspectedPairs int                 `json:"inspected_pairs"`
}

func PolicyScope(ctx context.Context, data []byte, policyID string, evaluator *pbac.Evaluator) (Scope, error) {
	parsed, err := catalog.ParseGraph(data)
	if err != nil {
		return Scope{}, err
	}
	var g catalog.Graph
	if err = json.Unmarshal(data, &g); err != nil {
		return Scope{}, err
	}
	var policy *catalog.Policy
	for i := range g.Policies {
		if g.Policies[i].ID == policyID {
			policy = &g.Policies[i]
			break
		}
	}
	if policy == nil {
		return Scope{}, errors.New("policy does not exist in this graph")
	}
	result := Scope{PolicyID: policyID, Pairs: []Pair{}, Warnings: []AssignmentWarning{}, Dependencies: []catalog.Condition{}, Complete: true}
	for _, c := range policy.Conditions {
		if strings.HasPrefix(c.Kind, "purpose_") || strings.HasPrefix(c.Kind, "duration_") {
			result.Dependencies = append(result.Dependencies, c)
		}
	}
	for _, r := range parsed.RequestableResourceIDs() {
		accesses, _ := parsed.RequestableAccessTypes(r)
		for _, a := range accesses {
			if err := ctx.Err(); err != nil {
				return Scope{}, err
			}
			if result.InspectedPairs == 4096 {
				result.Complete = false
				return result, nil
			}
			result.InspectedPairs++
			ids, err := evaluator.PotentialPolicyIDs(ctx, parsed, r, a)
			if err != nil {
				return Scope{}, err
			}
			matched := false
			for _, id := range ids {
				matched = matched || id == policyID
			}
			if !matched {
				continue
			}
			result.PairCount++
			if len(result.Pairs) < 256 {
				result.Pairs = append(result.Pairs, Pair{r, a})
			}
			for _, t := range policy.Tasks {
				resources := []string{r}
				if t.Source == "reverse_uses" {
					resources = nil
					for _, u := range g.Uses {
						if u.ProviderID == r {
							resources = append(resources, u.ConsumerID)
						}
					}
					if len(resources) == 0 {
						result.warn(AssignmentWarning{TaskID: t.ID, ResourceID: r, Code: "no_using_resources"})
					}
				}
				for _, target := range resources {
					assignments := parsed.AssignmentsFor(target, t.RoleID)
					if len(assignments) == 0 {
						result.warn(AssignmentWarning{TaskID: t.ID, ResourceID: target, Code: "no_assignment"})
					}
					for _, assignment := range assignments {
						if assignment.SubjectKind == "group" && len(parsed.GroupMemberships(assignment.SubjectID)) == 0 {
							result.warn(AssignmentWarning{TaskID: t.ID, ResourceID: target, Code: "empty_group", GroupID: assignment.SubjectID})
						}
					}
				}
			}
		}
	}
	return result, nil
}
func (s *Scope) warn(w AssignmentWarning) {
	if len(s.Warnings) >= 256 {
		return
	}
	for _, prior := range s.Warnings {
		if prior == w {
			return
		}
	}
	s.Warnings = append(s.Warnings, w)
}
