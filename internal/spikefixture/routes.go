package spikefixture

import (
	"fmt"
	"time"
)

type RequestExample struct {
	RequesterID  string `json:"requester_id"`
	ResourceID   string `json:"resource_id"`
	Access       string `json:"access"`
	DurationDays int    `json:"duration_days"`
	Purpose      string `json:"purpose"`
	OnDate       string `json:"on_date"`
}

type AbsenceExample struct {
	PersonID string `json:"person_id"`
	StartsOn string `json:"starts_on"`
	EndsOn   string `json:"ends_on"`
}

type TaskExample struct {
	Reason       string   `json:"reason"`
	Mode         string   `json:"mode"`
	CandidateIDs []string `json:"candidate_ids"`
}

type StageExample struct {
	Tasks []TaskExample `json:"tasks"`
}

type RouteCase struct {
	ID                string           `json:"id"`
	SnapshotID        string           `json:"snapshot_id"`
	Request           RequestExample   `json:"request"`
	ConfirmedAbsences []AbsenceExample `json:"confirmed_absences"`
	ExpectedStatus    string           `json:"expected_status"`
	SelectedLayoutID  string           `json:"selected_layout_id"`
	MatchingPolicyIDs []string         `json:"matching_policy_ids"`
	ExpectedStages    []StageExample   `json:"expected_stages"`
	ExpectedIssues    []string         `json:"expected_issues"`
}

type RouteExamples struct {
	Status         string      `json:"status"`
	BaseSnapshotID string      `json:"base_snapshot_id"`
	Cases          []RouteCase `json:"cases"`
}

func LoadRoutes(path string, graph Graph) (RouteExamples, error) {
	var routes RouteExamples
	if err := decodeFile(path, &routes); err != nil {
		return RouteExamples{}, err
	}
	if err := ValidateRoutes(routes, graph); err != nil {
		return RouteExamples{}, err
	}
	return routes, nil
}

func ValidateRoutes(routes RouteExamples, graph Graph) error {
	if routes.BaseSnapshotID == "" {
		return fmt.Errorf("route examples have no base snapshot ID")
	}
	people := make(map[string]bool, len(graph.People))
	for _, person := range graph.People {
		people[person.ID] = true
	}
	resources := make(map[string]Resource, len(graph.Resources))
	for _, resource := range graph.Resources {
		resources[resource.ID] = resource
	}
	seenCases := make(map[string]bool)
	for _, route := range routes.Cases {
		if route.ID == "" || seenCases[route.ID] {
			return fmt.Errorf("empty or duplicate route case ID %q", route.ID)
		}
		seenCases[route.ID] = true
		resource, found := resources[route.Request.ResourceID]
		if !people[route.Request.RequesterID] || !found || !resource.Requestable || route.Request.Access == "" || route.Request.DurationDays < 0 {
			return fmt.Errorf("route case %q has an invalid request", route.ID)
		}
		if _, err := time.Parse(time.DateOnly, route.Request.OnDate); err != nil {
			return fmt.Errorf("route case %q has an invalid request date: %w", route.ID, err)
		}
		switch route.ExpectedStatus {
		case "READY":
			if route.SelectedLayoutID == "" || len(route.MatchingPolicyIDs) == 0 || len(route.ExpectedStages) == 0 || len(route.ExpectedIssues) != 0 {
				return fmt.Errorf("route case %q has an incomplete READY expectation", route.ID)
			}
		case "UNRESOLVED":
			if len(route.ExpectedIssues) == 0 || len(route.ExpectedStages) != 0 {
				return fmt.Errorf("route case %q has an incomplete UNRESOLVED expectation", route.ID)
			}
		default:
			return fmt.Errorf("route case %q has unknown status %q", route.ID, route.ExpectedStatus)
		}
		if err := uniqueNonempty(route.MatchingPolicyIDs); err != nil {
			return fmt.Errorf("route case %q has invalid policy IDs: %w", route.ID, err)
		}
		if err := uniqueNonempty(route.ExpectedIssues); err != nil {
			return fmt.Errorf("route case %q has invalid issue codes: %w", route.ID, err)
		}
		for _, absence := range route.ConfirmedAbsences {
			start, startErr := time.Parse(time.DateOnly, absence.StartsOn)
			end, endErr := time.Parse(time.DateOnly, absence.EndsOn)
			if !people[absence.PersonID] || startErr != nil || endErr != nil || end.Before(start) {
				return fmt.Errorf("route case %q has an invalid absence", route.ID)
			}
		}
		for stageIndex, stage := range route.ExpectedStages {
			if len(stage.Tasks) == 0 {
				return fmt.Errorf("route case %q has an empty stage %d", route.ID, stageIndex)
			}
			for _, task := range stage.Tasks {
				if task.Reason == "" || (task.Mode != "any_one" && task.Mode != "all") || len(task.CandidateIDs) == 0 {
					return fmt.Errorf("route case %q has an invalid task", route.ID)
				}
				seenCandidates := make(map[string]bool)
				for _, candidateID := range task.CandidateIDs {
					if !people[candidateID] || seenCandidates[candidateID] {
						return fmt.Errorf("route case %q has an unknown or duplicate candidate %q", route.ID, candidateID)
					}
					seenCandidates[candidateID] = true
				}
			}
		}
	}
	return nil
}

func uniqueNonempty(values []string) error {
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		if value == "" || seen[value] {
			return fmt.Errorf("empty or duplicate value %q", value)
		}
		seen[value] = true
	}
	return nil
}
