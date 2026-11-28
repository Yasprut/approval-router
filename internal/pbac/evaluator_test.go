package pbac

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"approvalrouter/internal/catalog"
	"approvalrouter/internal/catalogpg"
)

func fixtureVersion(t *testing.T) catalogpg.Version {
	t.Helper()
	data, err := os.ReadFile("testdata/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.ParseGraph(data); err != nil {
		t.Fatalf("typed PBAC fixture: %v", err)
	}
	hash := sha256.Sum256(data)
	return catalogpg.Version{ID: "pbac-v1", SnapshotJSON: data, SnapshotSHA256: hex.EncodeToString(hash[:])}
}

func TestVersionedPBACScenariosWithOPA(t *testing.T) {
	version := fixtureVersion(t)
	short, long := uint32(15), uint32(45)
	tests := []struct {
		name, resource, access, purpose, layout, status string
		days                                            *uint32
		policies, tasks, excluded                       []string
	}{
		{"it", "pg143", "modify_data", "normal", "it_modify", "selected", nil, []string{"it_high", "it_owner"}, []string{"it-owner", "it-security", "it-users"}, nil},
		{"missing attribute", "pg143-plain", "modify_data", "normal", "it_modify", "selected", nil, []string{"it_owner"}, []string{"it-owner"}, nil},
		{"finance long", "payments", "export", "audit", "finance_export", "selected", &long, []string{"finance_control", "finance_owner"}, []string{"finance-control", "finance-owner"}, nil},
		{"finance short", "payments", "export", "audit", "finance_export", "selected", &short, []string{"finance_owner"}, []string{"finance-owner"}, nil},
		{"warehouse", "forklift", "operate", "normal", "warehouse_operate", "selected", nil, []string{"warehouse_owner", "warehouse_safety"}, []string{"warehouse-owner", "warehouse-safety"}, nil},
		{"explicit exception", "pg143", "modify_data", "audit", "it_modify", "selected", nil, []string{"it_audit_exception", "it_high", "it_owner"}, []string{"it-owner", "it-users"}, []string{"it-security"}},
		{"ambiguous layout", "pg143", "modify_data", "conflict", "", "ambiguous", nil, []string{"it_high", "it_owner"}, []string{"it-owner", "it-security", "it-users"}, nil},
		{"no policy", "pg143", "read_data", "normal", "it_read", "selected", nil, nil, nil, nil},
		{"unplaced task", "pg143", "read_data", "unplaced", "it_read", "selected", nil, []string{"it_unplaced"}, []string{"it-unplaced"}, nil},
	}
	evaluator, err := NewEvaluator(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			decision, err := evaluator.Evaluate(context.Background(), version, Request{
				ResourceID: test.resource, Access: test.access, Purpose: test.purpose, DurationDays: test.days,
			})
			if err != nil {
				t.Fatal(err)
			}
			graph, err := catalog.ParseGraph(version.SnapshotJSON)
			if err != nil {
				t.Fatal(err)
			}
			brief, err := evaluator.EvaluateGraphBrief(context.Background(), version.ID, graph, Request{
				ResourceID: test.resource, Access: test.access, Purpose: test.purpose, DurationDays: test.days,
			})
			if err != nil {
				t.Fatal(err)
			}
			core := decision
			core.LayoutChecks, core.PolicyChecks = nil, nil
			if !reflect.DeepEqual(core, brief) {
				t.Fatalf("brief/full decisions differ: %+v %+v", core, brief)
			}
			var tasks []string
			for _, task := range decision.Requirements {
				tasks = append(tasks, task.ID)
			}
			sort.Strings(tasks)
			if decision.VersionID != version.ID || decision.LayoutStatus != test.status || decision.SelectedLayoutID != test.layout ||
				!sameStrings(decision.MatchedPolicyIDs, test.policies) || !sameStrings(tasks, test.tasks) ||
				!sameStrings(decision.ExcludedTaskIDs, test.excluded) {
				t.Fatalf("decision = %+v; tasks=%v", decision, tasks)
			}
			if test.name == "missing attribute" {
				found := false
				for _, check := range decision.PolicyChecks {
					if check.PolicyID == "it_high" && len(check.FailedConditions) == 1 &&
						check.FailedConditions[0].Index == 2 && check.FailedConditions[0].Reason == "attribute_missing" {
						found = true
					}
				}
				if !found {
					t.Fatalf("missing attribute was not explained: %+v", decision.PolicyChecks)
				}
			}
			if test.name == "unplaced task" && !reflect.DeepEqual(decision.UnplacedTaskIDs, []string{"it-unplaced"}) {
				t.Fatalf("unplaced task was hidden: %+v", decision)
			}
		})
	}
}

func TestPolicyVersionIsPinnedPerEvaluation(t *testing.T) {
	first := fixtureVersion(t)
	var graph catalog.Graph
	if err := json.Unmarshal(first.SnapshotJSON, &graph); err != nil {
		t.Fatal(err)
	}
	for i := range graph.Policies {
		if graph.Policies[i].ID == "it_high" {
			graph.Policies[i].Conditions[2].Value = json.RawMessage(`"low"`)
		}
	}
	secondJSON, err := json.Marshal(graph)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.ParseGraph(secondJSON); err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(secondJSON)
	second := catalogpg.Version{ID: "pbac-v2", SnapshotJSON: secondJSON, SnapshotSHA256: hex.EncodeToString(hash[:])}
	evaluator, err := NewEvaluator(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	request := Request{ResourceID: "pg143", Access: "modify_data", Purpose: "normal"}
	for _, test := range []struct {
		version catalogpg.Version
		count   int
	}{{first, 3}, {second, 1}, {first, 3}} {
		decision, err := evaluator.Evaluate(context.Background(), test.version, request)
		if err != nil || len(decision.Requirements) != test.count || decision.VersionID != test.version.ID {
			t.Fatalf("version %s: decision=%+v err=%v", test.version.ID, decision, err)
		}
	}
}

func sameStrings(a, b []string) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	return reflect.DeepEqual(a, b)
}

func TestPBACRejectsWrongSnapshotAndRequest(t *testing.T) {
	version := fixtureVersion(t)
	version.SnapshotSHA256 = strings.Repeat("0", 64)
	evaluator, err := NewEvaluator(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := evaluator.Evaluate(context.Background(), version, Request{ResourceID: "pg143", Access: "modify_data"}); !errors.Is(err, ErrInvalidConfiguration) {
		t.Fatalf("changed snapshot accepted: %v", err)
	}
	version = fixtureVersion(t)
	zero := uint32(0)
	if _, err := evaluator.Evaluate(context.Background(), version, Request{ResourceID: "pg143", Access: "modify_data", DurationDays: &zero}); !errors.Is(err, ErrInvalidPolicyRequest) {
		t.Fatalf("invalid duration accepted: %v", err)
	}
}

func TestPBACPreservesSafeIntegerBoundary(t *testing.T) {
	e, err := NewEvaluator(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"9007199254740991", "-9007199254740991", "9007199254740992", "-9007199254740992"} {
		t.Run(value, func(t *testing.T) {
			v := fixtureVersion(t)
			var g catalog.Graph
			if err := json.Unmarshal(v.SnapshotJSON, &g); err != nil {
				t.Fatal(err)
			}
			g.Categories[0].Attributes[0].Kind = "integer"
			g.Resources[0].Attributes["criticality"] = json.RawMessage(value)
			g.Policies[1].Conditions[2].Value = json.RawMessage(value)
			data, err := json.Marshal(g)
			if err != nil {
				t.Fatal(err)
			}
			hash := sha256.Sum256(data)
			v.SnapshotJSON = data
			v.SnapshotSHA256 = hex.EncodeToString(hash[:])
			d, err := e.Evaluate(context.Background(), v, Request{ResourceID: "pg143", Access: "modify_data"})
			if strings.HasSuffix(value, "992") {
				if !errors.Is(err, ErrInvalidConfiguration) {
					t.Fatalf("unsafe value accepted: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !sameStrings(d.MatchedPolicyIDs, []string{"it_high", "it_owner"}) {
				t.Fatalf("boundary did not match exactly: %v", d.MatchedPolicyIDs)
			}
			// A different valid integer must not match the boundary.
			g.Policies[1].Conditions[2].Value = json.RawMessage("0")
			data, _ = json.Marshal(g)
			hash = sha256.Sum256(data)
			v.SnapshotJSON = data
			v.SnapshotSHA256 = hex.EncodeToString(hash[:])
			d, err = e.Evaluate(context.Background(), v, Request{ResourceID: "pg143", Access: "modify_data"})
			if err != nil || !sameStrings(d.MatchedPolicyIDs, []string{"it_owner"}) {
				t.Fatalf("different integer matched: %v %v", d, err)
			}
		})
	}
}

func TestPBACAcceptsFullProtoDurationRange(t *testing.T) {
	evaluator, err := NewEvaluator(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	maximum := ^uint32(0)
	decision, err := evaluator.Evaluate(context.Background(), fixtureVersion(t), Request{
		ResourceID: "payments", Access: "export", Purpose: "audit", DurationDays: &maximum,
	})
	if err != nil || len(decision.Requirements) != 2 {
		t.Fatalf("maximum uint32 duration decision = %+v, %v", decision, err)
	}
}

// Exhaustively compare the indexed path with the complete diagnostic query on
// each valid resource/access pair, including absent/dynamic request fields.
func TestIndexedPoliciesMatchCompleteEvaluationAcrossCatalogs(t *testing.T) {
	evaluator, err := NewEvaluator(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	short, long, maximum := uint32(1), uint32(365), ^uint32(0)
	for _, file := range []string{"testdata/catalog.json", "../../examples/enterprise/catalog.json"} {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		graph, err := catalog.ParseGraph(data)
		if err != nil {
			t.Fatal(err)
		}
		count, reduced := 0, 0
		for _, resourceID := range graph.RequestableResourceIDs() {
			accessIDs, err := graph.RequestableAccessTypes(resourceID)
			if err != nil {
				t.Fatal(err)
			}
			full, _ := graph.PolicyView(resourceID)
			for _, accessID := range accessIDs {
				candidates, err := graph.CandidatePolicyView(resourceID, accessID)
				if err != nil {
					t.Fatal(err)
				}
				if len(candidates.Policies) < len(full.Policies) {
					reduced++
				}
				for _, variant := range []Request{{}, {Purpose: "audit", DurationDays: &short}, {Purpose: "emergency", DurationDays: &long}, {Purpose: "conflict", DurationDays: &maximum}} {
					variant.ResourceID, variant.Access = resourceID, accessID
					complete, err := evaluator.EvaluateGraph(context.Background(), "v", graph, variant)
					if err != nil {
						t.Fatal(err)
					}
					indexed, err := evaluator.EvaluateGraphBrief(context.Background(), "v", graph, variant)
					if err != nil {
						t.Fatal(err)
					}
					complete.LayoutChecks, complete.PolicyChecks = nil, nil
					if !reflect.DeepEqual(complete, indexed) {
						t.Fatalf("%s %s %s: %v != %v", file, resourceID, accessID, complete, indexed)
					}
					count++
				}
			}
		}
		if reduced == 0 {
			t.Fatal("policy candidates were not narrowed")
		}
		t.Logf("%s: %d equivalent decisions; %d narrowed resource/access pairs", file, count, reduced)
	}
}
