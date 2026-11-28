package route

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"approvalrouter/internal/availability"
	"approvalrouter/internal/catalog"
	"approvalrouter/internal/catalogpg"
)

func commonRouteGraph(t *testing.T) catalog.Graph {
	t.Helper()
	raw, err := os.ReadFile("../../examples/common-requirements/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var g catalog.Graph
	if err = json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	return g
}
func commonVersion(t *testing.T, g catalog.Graph) catalogpg.Version {
	t.Helper()
	raw, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = catalog.ParseGraph(raw); err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256(raw)
	return catalogpg.Version{ID: "common-v4", SnapshotJSON: raw, SnapshotSHA256: hex.EncodeToString(h[:]), OpenFGAStoreID: "store", OpenFGAModelID: "model"}
}
func TestCommonRequirementsSurviveIndependentAndEmptyLocalLayouts(t *testing.T) {
	c := testCalculator(t)
	v := commonVersion(t, commonRouteGraph(t))
	days := uint32(31)
	for _, tc := range []struct {
		resource, purpose, reason string
		tasks                     []string
	}{
		{resource: "redis", tasks: []string{"db-owner-task", "db-security-task"}},
		{resource: "postgres", tasks: []string{"db-owner-task", "pg-check-task", "db-security-task"}},
		{resource: "redis", purpose: "approved-exception", tasks: []string{"db-owner-task"}},
		{resource: "unowned", reason: "APPROVER_NOT_ASSIGNED"},
		{resource: "other", reason: "NO_MATCHING_POLICY"},
	} {
		t.Run(tc.resource+tc.purpose, func(t *testing.T) {
			r, err := calculate(t, c, v, availability.NewStore().Pin(), Request{RequesterID: "requester", ResourceID: tc.resource, AccessTypeID: "read", DurationDays: &days, Purpose: tc.purpose})
			if err != nil {
				t.Fatal(err)
			}
			if tc.reason != "" {
				if len(r.Ready) > 0 || len(r.Reasons) == 0 || r.Reasons[0].Code != tc.reason {
					t.Fatalf("unsafe partial result: %+v", r)
				}
				return
			}
			got := []string{}
			for _, s := range r.Ready {
				if len(s.Tasks) != 1 {
					t.Fatal(s)
				}
				got = append(got, s.Tasks[0].PolicyTaskID)
			}
			if !reflect.DeepEqual(got, tc.tasks) {
				t.Fatalf("want %v got %+v", tc.tasks, r)
			}
		})
	}
}
func TestCommonStagesPreserveUsingSystemOrderAndRefuseMissingApprovers(t *testing.T) {
	g := commonRouteGraph(t)
	g.CommonStages = append([]catalog.CommonStage{{ID: "common-users", Name: "Using systems", Kind: "reverse_uses_sequence", Phase: "before_local"}}, g.CommonStages...)
	g.Resources = append(g.Resources, catalog.Resource{ID: "sys-a", Name: "A", CategoryID: "other"}, catalog.Resource{ID: "sys-b", Name: "B", CategoryID: "other"})
	g.Uses = []catalog.Use{{ID: "u1", ConsumerID: "sys-a", ProviderID: "redis", Order: 2}, {ID: "u2", ConsumerID: "sys-b", ProviderID: "redis", Order: 1}}
	g.Assignments = append(g.Assignments, catalog.Assignment{ID: "sys-a-owner", ResourceID: "sys-a", RoleID: "owner", SubjectKind: "person", SubjectID: "pg-owner"}, catalog.Assignment{ID: "sys-b-owner", ResourceID: "sys-b", RoleID: "owner", SubjectKind: "person", SubjectID: "redis-owner"})
	g.Policies = append(g.Policies, catalog.Policy{ID: "common-users", Name: "Users", Protected: true, Conditions: []catalog.Condition{{Kind: "resource_eq", Value: json.RawMessage(`"redis"`)}}, Tasks: []catalog.PolicyTask{{ID: "common-users-task", Position: "common-users", Source: "reverse_uses", RoleID: "owner", Mode: "all"}}})
	c := testCalculator(t)
	req := Request{RequesterID: "requester", ResourceID: "redis", AccessTypeID: "read"}
	r, err := calculate(t, c, commonVersion(t, g), availability.NewStore().Pin(), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Ready) != 3 || r.Ready[0].Tasks[0].ApprovalResourceID != "sys-b" || r.Ready[1].Tasks[0].ApprovalResourceID != "sys-a" {
		t.Fatalf("common order: %+v", r)
	}
	g.Uses[0].Order = 0
	r, err = calculate(t, c, commonVersion(t, g), availability.NewStore().Pin(), req)
	if err != nil || len(r.Ready) > 0 || r.Reasons[0].Code != "USING_RESOURCE_ORDER_UNDEFINED" {
		t.Fatalf("order silently repaired: %+v %v", r, err)
	}
}

func TestMixedParallelTasksRetainScopeOrderAndSeparateConsent(t *testing.T) {
	g := commonRouteGraph(t)
	g.PolicySemanticsVersion = catalog.MixedParallelPolicySemanticsVersion
	g.Policies = append(g.Policies, catalog.Policy{ID: "redis-check", Name: "Redis control", Conditions: []catalog.Condition{{Kind: "resource_eq", Value: json.RawMessage(`"redis"`)}}, Tasks: []catalog.PolicyTask{{ID: "redis-check-task", Position: "common-security", Source: "target", RoleID: "security", Mode: "all"}}})
	g.CommonStages = append(g.CommonStages, catalog.CommonStage{ID: "finish", Name: "Final", Kind: "parallel", Phase: "after_local"})
	g.Policies = append(g.Policies, catalog.Policy{ID: "finish", Name: "Final", Protected: true, Conditions: []catalog.Condition{{Kind: "category_eq", Value: json.RawMessage(`"db"`)}}, Tasks: []catalog.PolicyTask{{ID: "finish-task", Position: "finish", Source: "target", RoleID: "owner", Mode: "any_one"}}})
	c := testCalculator(t)
	days := uint32(31)
	r, err := calculate(t, c, commonVersion(t, g), availability.NewStore().Pin(), Request{RequesterID: "requester", ResourceID: "redis", AccessTypeID: "read", DurationDays: &days})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Ready) != 3 || len(r.Ready[1].Tasks) != 2 || r.Ready[2].Tasks[0].PolicyTaskID != "finish-task" {
		t.Fatalf("parallel/order: %+v", r)
	}
	ids := map[string]bool{}
	for _, task := range r.Ready[1].Tasks {
		ids[task.PolicyTaskID] = true
		if !reflect.DeepEqual(task.CandidateUserIDs, []string{"security"}) {
			t.Fatal(task)
		}
	}
	if !ids["db-security-task"] || !ids["redis-check-task"] {
		t.Fatal(ids)
	}
	// Same person has two independent obligations; the neighboring resource has none of the private task.
	r, err = calculate(t, c, commonVersion(t, g), availability.NewStore().Pin(), Request{RequesterID: "requester", ResourceID: "postgres", AccessTypeID: "read", DurationDays: &days})
	if err != nil || len(r.Ready) != 4 || len(r.Ready[2].Tasks) != 1 {
		t.Fatalf("neighbor: %+v %v", r, err)
	}
	g.Policies[len(g.Policies)-2].Tasks[0].RoleID = "dba"
	r, err = calculate(t, c, commonVersion(t, g), availability.NewStore().Pin(), Request{RequesterID: "requester", ResourceID: "redis", AccessTypeID: "read", DurationDays: &days})
	if err != nil || len(r.Ready) != 0 || len(r.Reasons) == 0 || r.Reasons[0].Code != "APPROVER_NOT_ASSIGNED" || r.Reasons[0].RoleID != "dba" || r.Reasons[0].ResourceID != "redis" {
		t.Fatalf("partial ready or imprecise reason: %+v %v", r, err)
	}
}
