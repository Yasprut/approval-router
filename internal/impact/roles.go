package impact

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"approvalrouter/internal/catalog"
	"approvalrouter/internal/pbac"
)

const rolePairLimit = 4096
const roleBindingLimit = 65536
const roleCandidateWorkLimit = 100000
const roleDetailLimit = 4096
const roleCountLimit = 256
const roleDetailByteLimit = 512 << 10

// RoleReport is an observation of original assignments in a potential area,
// not proof of a ready route or a new publication gate.
type RoleReport struct {
	GraphSHA256      string         `json:"graph_sha256"`
	Source           string         `json:"source"`
	ExactResourceID  string         `json:"exact_resource_id,omitempty"`
	Complete         bool           `json:"complete"`
	DetailsComplete  bool           `json:"details_complete"`
	InspectedPairs   int            `json:"inspected_pairs"`
	TargetCount      int            `json:"target_count"`
	BindingCount     int            `json:"binding_count"`
	NoUsingTargets   []string       `json:"no_using_targets"`
	UnorderedTargets []string       `json:"unordered_targets"`
	Roles            []RoleCoverage `json:"roles"`
}
type RoleCoverage struct {
	ID               string        `json:"id"`
	ExaminedTargets  int           `json:"examined_targets"`
	CoveredTargets   int           `json:"covered_targets"`
	ExaminedBindings int           `json:"examined_bindings"`
	CoveredBindings  int           `json:"covered_bindings"`
	Details          []RoleBinding `json:"details"`
}
type RoleBinding struct {
	TargetID        string   `json:"target_id"`
	ResourceID      string   `json:"resource_id"`
	Code            string   `json:"code"`
	PeopleCount     int      `json:"people_count"`
	PeopleIDs       []string `json:"people_ids"`
	GroupIDs        []string `json:"group_ids"`
	EmptyGroupIDs   []string `json:"empty_group_ids"`
	DetailsComplete bool     `json:"details_complete"`
}

// InspectRoles uses the same Rego predicates as policy research. Facts may
// contain unfinished policy actions, but references/relationships are checked.
func InspectRoles(ctx context.Context, data []byte, policy catalog.Policy, source string, evaluator *pbac.Evaluator) (RoleReport, error) {
	report := RoleReport{Source: source, Complete: true, DetailsComplete: true, Roles: []RoleCoverage{}, NoUsingTargets: []string{}, UnorderedTargets: []string{}}
	digest := sha256.Sum256(data)
	report.GraphSHA256 = hex.EncodeToString(digest[:])
	if source != "target" && source != "reverse_uses" {
		return report, fmt.Errorf("unknown approver source")
	}
	parsed, graph, err := catalog.ParseResearchGraph(data)
	if err != nil {
		return report, err
	}
	if err = parsed.ValidateResearchScope(policy.ResourceScope); err != nil {
		return report, err
	}
	if err = parsed.ValidateResearchConditions(policy.Conditions); err != nil {
		return report, err
	}
	// Exact intent comes from rule data, never the current UI viewing context.
	for _, c := range policy.Conditions {
		if c.Kind == "resource_eq" {
			var id string
			if err := json.Unmarshal(c.Value, &id); err != nil {
				return report, err
			}
			report.ExactResourceID = id
			break
		}
	}
	if report.ExactResourceID == "" && policy.ResourceScope != nil && policy.ResourceScope.Mode == "selected" {
		ids := append([]string(nil), policy.ResourceScope.SelectedResourceIDs...)
		if policy.ResourceScope.IncludeRoot {
			ids = append(ids, policy.ResourceScope.RootID)
		}
		if len(ids) == 1 {
			report.ExactResourceID = ids[0]
		}
	}
	consumers := map[string][]string{}
	for _, use := range graph.Uses {
		consumers[use.ProviderID] = append(consumers[use.ProviderID], use.ConsumerID)
	}
	type target struct {
		id        string
		resources []string
	}
	targets := []target{}
	items := []catalog.Policy{{ID: "role-area", Conditions: policy.Conditions, ResourceScope: policy.ResourceScope}}
	for _, r := range graph.Resources {
		if !r.Requestable || report.ExactResourceID != "" && r.ID != report.ExactResourceID {
			continue
		}
		accesses, e := parsed.RequestableAccessTypes(r.ID)
		if e != nil {
			return report, e
		}
		matched := false
		for _, access := range accesses {
			if err := ctx.Err(); err != nil {
				return report, err
			}
			if report.InspectedPairs >= rolePairLimit {
				report.Complete = false
				break
			}
			report.InspectedPairs++
			ids, e := evaluator.ResearchPolicies(ctx, parsed, items, pbac.Request{ResourceID: r.ID, Access: access}, true)
			if e != nil {
				return report, e
			}
			if len(ids) > 0 {
				matched = true
				break
			}
		}
		if !report.Complete {
			break
		}
		if !matched {
			continue
		}
		resources := []string{r.ID}
		if source == "reverse_uses" {
			resources = consumers[r.ID]
			if len(resources) == 0 {
				report.NoUsingTargets = append(report.NoUsingTargets, r.ID)
			}
			if _, e := parsed.UsingResources(r.ID); e != nil && len(resources) > 0 {
				report.UnorderedTargets = append(report.UnorderedTargets, r.ID)
			}
		}
		if report.BindingCount+len(resources) > rolePairLimit {
			report.Complete = false
			break
		}
		report.BindingCount += len(resources)
		targets = append(targets, target{r.ID, resources})
	}
	report.TargetCount = len(targets)
	roles := graph.Roles
	if len(roles) > roleCountLimit {
		roles = roles[:roleCountLimit]
		report.Complete = false
	}
	cache := map[[2]string]RoleBinding{}
	candidateWork, bindingWork, detailCount, detailBytes := 0, 0, 0, 0
	for _, role := range roles {
		coverage := RoleCoverage{ID: role.ID, Details: []RoleBinding{}}
		for _, t := range targets {
			covered := len(t.resources) > 0
			finished := true
			for _, resourceID := range t.resources {
				if err := ctx.Err(); err != nil {
					return report, err
				}
				if bindingWork >= roleBindingLimit {
					report.Complete = false
					finished = false
					break
				}
				bindingWork++
				key := [2]string{resourceID, role.ID}
				binding, found := cache[key]
				if !found {
					assignments := parsed.AssignmentsFor(resourceID, role.ID)
					cost := len(assignments)
					for _, a := range assignments {
						if a.SubjectKind == "group" {
							cost += len(parsed.GroupMemberships(a.SubjectID))
						}
					}
					if candidateWork+cost > roleCandidateWorkLimit {
						report.Complete = false
						finished = false
						break
					}
					candidateWork += cost
					people := parsed.AssignedPeople(resourceID, role.ID)
					binding = RoleBinding{ResourceID: resourceID, Code: "assigned", PeopleCount: len(people), PeopleIDs: people, GroupIDs: []string{}, EmptyGroupIDs: []string{}, DetailsComplete: true}
					for _, a := range assignments {
						if a.SubjectKind == "group" {
							binding.GroupIDs = append(binding.GroupIDs, a.SubjectID)
							if len(parsed.GroupMemberships(a.SubjectID)) == 0 {
								binding.EmptyGroupIDs = append(binding.EmptyGroupIDs, a.SubjectID)
							}
						}
					}
					if len(people) == 0 {
						binding.Code = "no_assignment"
						if len(assignments) > 0 {
							binding.Code = "empty_group"
						}
					}
					if len(binding.PeopleIDs) > 64 {
						binding.PeopleIDs = binding.PeopleIDs[:64]
						binding.DetailsComplete = false
					}
					if len(binding.GroupIDs) > 32 {
						binding.GroupIDs = binding.GroupIDs[:32]
						binding.DetailsComplete = false
					}
					if len(binding.EmptyGroupIDs) > 32 {
						binding.EmptyGroupIDs = binding.EmptyGroupIDs[:32]
						binding.DetailsComplete = false
					}
					cache[key] = binding
				}
				coverage.ExaminedBindings++
				if binding.PeopleCount > 0 {
					coverage.CoveredBindings++
				} else {
					covered = false
				}
				if len(coverage.Details) < 64 && detailCount < roleDetailLimit {
					binding.TargetID = t.id
					encoded, _ := json.Marshal(binding)
					if detailBytes+len(encoded) > roleDetailByteLimit {
						report.DetailsComplete = false
						continue
					}
					detailBytes += len(encoded)
					coverage.Details = append(coverage.Details, binding)
					detailCount++
					if !binding.DetailsComplete {
						report.DetailsComplete = false
					}
				} else {
					report.DetailsComplete = false
				}
			}
			if !finished {
				break
			}
			coverage.ExaminedTargets++
			if covered {
				coverage.CoveredTargets++
			}
		}
		report.Roles = append(report.Roles, coverage)
	}
	return report, nil
}
