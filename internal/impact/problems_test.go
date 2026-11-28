package impact

import (
	"approvalrouter/internal/catalog"
	"approvalrouter/internal/pbac"
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestApprovalProblemsCompareActualConfiguredRolesAndCatalogChanges(t *testing.T) {
	g := roleTestGraph()
	p := redisRolePolicy()
	p.ID = "redis"
	p.Tasks = []catalog.PolicyTask{{ID: "owner-task", Source: "target", RoleID: "owner", Mode: "any_one", Position: "unused"}}
	g.Policies = []catalog.Policy{p}
	e, err := pbac.NewEvaluator(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	before, _ := json.Marshal(g)
	g.Resources = append(g.Resources, catalog.Resource{ID: "redis-new", Name: "New", CategoryID: "database", ParentID: "root", Requestable: true, Attributes: map[string]json.RawMessage{"dbms": json.RawMessage(`"redis"`)}})
	current, _ := json.Marshal(g)
	out, err := CompareApprovalProblems(context.Background(), current, before, e)
	if err != nil {
		t.Fatal(err)
	}
	if !out.ComparisonComplete || len(out.Added) != 1 || out.Added[0].ResourceID != "redis-new" {
		t.Fatal(out)
	}
	for _, issue := range out.Current.Issues {
		if issue.RoleID != "owner" {
			t.Fatal("unused role leaked", issue)
		}
	}
	g.Memberships = append(g.Memberships, catalog.Membership{ID: "fill", GroupID: "empty", PersonID: "boris"})
	filled, _ := json.Marshal(g)
	out, err = CompareApprovalProblems(context.Background(), filled, current, e)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Resolved) != 2 {
		t.Fatal("empty group/assignment not resolved", out)
	}
}
func TestApprovalProblemsBoundSourcesAndDoNotClaimPartialResolution(t *testing.T) {
	g := roleTestGraph()
	for i := 0; i < 33; i++ {
		p := redisRolePolicy()
		p.ID = string(rune('A' + i))
		p.Tasks = []catalog.PolicyTask{{ID: p.ID + "task", Source: "target", RoleID: "owner", Mode: "any_one", Position: "unused"}}
		g.Policies = append(g.Policies, p)
	}
	data, _ := json.Marshal(g)
	e, _ := pbac.NewEvaluator(context.Background())
	out, err := CompareApprovalProblems(context.Background(), data, data, e)
	if err != nil || out.Current.Complete || out.ComparisonComplete || out.Current.Sources != 32 || len(out.Resolved) > 0 {
		t.Fatal(out, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := InspectApprovalProblems(ctx, data, e); err == nil {
		t.Fatal("cancel ignored")
	}
}

func TestApprovalProblemsBoundSerializedDetails(t *testing.T) {
	g := roleTestGraph()
	p := redisRolePolicy()
	p.ID = "p"
	p.Tasks = []catalog.PolicyTask{{ID: strings.Repeat("t", problemByteLimit), Source: "target", RoleID: "owner"}}
	g.Policies = []catalog.Policy{p}
	data, _ := json.Marshal(g)
	e, _ := pbac.NewEvaluator(context.Background())
	out, err := CompareApprovalProblems(context.Background(), data, data, e)
	if err != nil || out.Current.Complete || out.ComparisonComplete || len(out.Current.Issues) != 0 || len(out.Resolved) != 0 {
		t.Fatal(out, err)
	}
}
