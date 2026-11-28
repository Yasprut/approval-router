package review

import (
	"fmt"
	"reflect"
	"sort"

	"approvalrouter/internal/route"
)

// Exact specifies every stage, task and candidate set. Partial assertions only
// promise the listed properties, and are labelled as such in saved previews.
type RouteExpectation struct {
	FormatVersion    int                 `json:"format_version"`
	Mode             string              `json:"mode"` // exact or partial
	LayoutID         string              `json:"layout_id,omitempty"`
	Stages           [][]TaskExpectation `json:"stages,omitempty"`
	ForbiddenTaskIDs []string            `json:"forbidden_task_ids,omitempty"`
}
type TaskExpectation struct {
	PolicyTaskID   string   `json:"policy_task_id"`
	ResourceID     string   `json:"resource_id"`
	Mode           string   `json:"mode,omitempty"`
	ReplacementFor string   `json:"replacement_for,omitempty"`
	Candidates     []string `json:"candidates,omitempty"`
}

func distinct(values []string) bool {
	seen := map[string]bool{}
	for _, v := range values {
		if v == "" || seen[v] {
			return false
		}
		seen[v] = true
	}
	return true
}
func (e RouteExpectation) validate() error {
	if e.FormatVersion != 1 || (e.Mode != "exact" && e.Mode != "partial") || (e.Mode == "exact" && (e.LayoutID == "" || len(e.Stages) == 0)) || !distinct(e.ForbiddenTaskIDs) {
		return ErrInvalidSuite
	}
	seen := map[string]bool{}
	for _, stage := range e.Stages {
		if len(stage) == 0 {
			return ErrInvalidSuite
		}
		for _, t := range stage {
			k := fmt.Sprintf("%q/%q/%q", t.PolicyTaskID, t.ResourceID, t.ReplacementFor)
			if t.PolicyTaskID == "" || t.ResourceID == "" || seen[k] || (t.Mode != "" && t.Mode != "all" && t.Mode != "any_one") || !distinct(t.Candidates) || (t.ReplacementFor != "" && t.Mode != "any_one") || (e.Mode == "exact" && (t.Mode == "" || len(t.Candidates) == 0)) {
				return ErrInvalidSuite
			}
			seen[k] = true
			for _, id := range e.ForbiddenTaskIDs {
				if id == t.PolicyTaskID {
					return ErrInvalidSuite
				}
			}
		}
	}
	if e.Mode == "partial" && e.LayoutID == "" && len(e.Stages) == 0 && len(e.ForbiddenTaskIDs) == 0 {
		return ErrInvalidSuite
	}
	return nil
}
func sorted(values []string) []string { v := append([]string{}, values...); sort.Strings(v); return v }
func (e RouteExpectation) matches(r route.Result) bool {
	if !r.IsReady() || (e.LayoutID != "" && e.LayoutID != r.SelectedLayoutID) {
		return false
	}
	for _, stage := range r.Ready {
		for _, task := range stage.Tasks {
			for _, id := range e.ForbiddenTaskIDs {
				if task.PolicyTaskID == id {
					return false
				}
			}
		}
	}
	if e.Mode == "exact" && len(e.Stages) != len(r.Ready) {
		return false
	}
	for i, expected := range e.Stages {
		if i >= len(r.Ready) {
			return false
		}
		actual := r.Ready[i].Tasks
		if e.Mode == "exact" && len(expected) != len(actual) {
			return false
		}
		used := map[int]bool{}
		for _, want := range expected {
			found := false
			for j, t := range actual {
				if used[j] || t.PolicyTaskID != want.PolicyTaskID || t.ApprovalResourceID != want.ResourceID || t.ReplacementFor != want.ReplacementFor || (want.Mode != "" && want.Mode != t.Mode) {
					continue
				}
				if e.Mode == "exact" {
					if !reflect.DeepEqual(sorted(want.Candidates), sorted(t.CandidateUserIDs)) {
						continue
					}
				} else {
					ok := true
					for _, id := range want.Candidates {
						has := false
						for _, candidate := range t.CandidateUserIDs {
							has = has || candidate == id
						}
						ok = ok && has
					}
					if !ok {
						continue
					}
				}
				found = true
				used[j] = true
				break
			}
			if !found {
				return false
			}
		}
	}
	return true
}
