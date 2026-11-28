package impact

import (
	"approvalrouter/internal/catalog"
	"approvalrouter/internal/pbac"
	"context"
	"encoding/json"
	"fmt"
)

const problemSourceLimit = 32
const problemRowLimit = 1024
const problemByteLimit = 512 << 10

type ApprovalProblem struct {
	PolicyID   string `json:"policy_id"`
	TaskID     string `json:"task_id"`
	RoleID     string `json:"role_id"`
	Source     string `json:"source"`
	TargetID   string `json:"target_id"`
	ResourceID string `json:"resource_id"`
	GroupID    string `json:"group_id,omitempty"`
	Code       string `json:"code"`
}
type ApprovalProblems struct {
	Complete     bool              `json:"complete"`
	Sources      int               `json:"sources"`
	TotalSources int               `json:"total_sources"`
	Issues       []ApprovalProblem `json:"issues"`
}
type ApprovalProblemComparison struct {
	Current            ApprovalProblems  `json:"current"`
	Before             *ApprovalProblems `json:"before,omitempty"`
	ComparisonComplete bool              `json:"comparison_complete"`
	Added              []ApprovalProblem `json:"added"`
	Resolved           []ApprovalProblem `json:"resolved"`
}

func problemKey(p ApprovalProblem) string { data, _ := json.Marshal(p); return string(data) }

// Issues concern only tasks actually configured by a policy, not every role in
// the dictionary. Existing potential-area semantics and advisory limits apply.
func InspectApprovalProblems(ctx context.Context, data []byte, evaluator *pbac.Evaluator) (ApprovalProblems, error) {
	out := ApprovalProblems{Complete: true, Issues: []ApprovalProblem{}}
	_, graph, err := catalog.ParseResearchGraph(data)
	if err != nil {
		return out, err
	}
	for _, policy := range graph.Policies {
		sources := map[string]bool{}
		for _, task := range policy.Tasks {
			sources[task.Source] = true
		}
		out.TotalSources += len(sources)
	}
	detailBytes := 0
	add := func(p ApprovalProblem) {
		encoded, _ := json.Marshal(p)
		if len(out.Issues) >= problemRowLimit || detailBytes+len(encoded) > problemByteLimit {
			out.Complete = false
			return
		}
		detailBytes += len(encoded)
		out.Issues = append(out.Issues, p)
	}
	for _, policy := range graph.Policies {
		visited := map[string]bool{}
		for _, task := range policy.Tasks {
			if visited[task.Source] {
				continue
			}
			visited[task.Source] = true
			if out.Sources >= problemSourceLimit {
				out.Complete = false
				return out, nil
			}
			out.Sources++
			report, err := InspectRoles(ctx, data, policy, task.Source, evaluator)
			if ctx.Err() != nil {
				return out, ctx.Err()
			}
			if err != nil {
				out.Complete = false
				add(ApprovalProblem{PolicyID: policy.ID, Source: task.Source, Code: "not_checked"})
				continue
			}
			out.Complete = out.Complete && report.Complete && report.DetailsComplete
			for _, configured := range policy.Tasks {
				if configured.Source != task.Source {
					continue
				}
				base := ApprovalProblem{PolicyID: policy.ID, TaskID: configured.ID, RoleID: configured.RoleID, Source: task.Source}
				if report.TargetCount == 0 {
					p := base
					p.Code = "no_area"
					add(p)
					continue
				}
				for _, id := range report.NoUsingTargets {
					p := base
					p.TargetID = id
					p.ResourceID = id
					p.Code = "no_using_systems"
					add(p)
				}
				for _, id := range report.UnorderedTargets {
					p := base
					p.TargetID = id
					p.ResourceID = id
					p.Code = "using_order"
					add(p)
				}
				found := false
				for _, coverage := range report.Roles {
					if coverage.ID != configured.RoleID {
						continue
					}
					found = true
					for _, binding := range coverage.Details {
						p := base
						p.TargetID = binding.TargetID
						p.ResourceID = binding.ResourceID
						if binding.Code != "assigned" {
							p.Code = "missing_role"
							add(p)
						}
						for _, group := range binding.EmptyGroupIDs {
							q := p
							q.Code = "empty_group"
							q.GroupID = group
							add(q)
						}
						out.Complete = out.Complete && binding.DetailsComplete
					}
				}
				if !found {
					out.Complete = false
					p := base
					p.Code = "not_checked"
					add(p)
				}
			}
		}
	}
	return out, nil
}
func CompareApprovalProblems(ctx context.Context, current, before []byte, evaluator *pbac.Evaluator) (ApprovalProblemComparison, error) {
	out := ApprovalProblemComparison{Added: []ApprovalProblem{}, Resolved: []ApprovalProblem{}}
	var err error
	out.Current, err = InspectApprovalProblems(ctx, current, evaluator)
	if err != nil {
		return out, err
	}
	if len(before) == 0 {
		return out, nil
	}
	previous, err := InspectApprovalProblems(ctx, before, evaluator)
	if err != nil {
		return out, fmt.Errorf("saved graph: %w", err)
	}
	out.Before = &previous
	out.ComparisonComplete = out.Current.Complete && previous.Complete
	// A partial comparison cannot prove that a problem is new or has gone away.
	if !out.ComparisonComplete {
		return out, nil
	}
	old := map[string]bool{}
	now := map[string]bool{}
	for _, p := range previous.Issues {
		old[problemKey(p)] = true
	}
	for _, p := range out.Current.Issues {
		now[problemKey(p)] = true
		if !old[problemKey(p)] {
			out.Added = append(out.Added, p)
		}
	}
	for _, p := range previous.Issues {
		if !now[problemKey(p)] {
			out.Resolved = append(out.Resolved, p)
		}
	}
	return out, nil
}
