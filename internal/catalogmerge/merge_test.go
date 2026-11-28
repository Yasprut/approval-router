package catalogmerge

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

const baseGraph = `{"format_version":1,"categories":[{"id":"db","name":"База","access_types":[{"id":"read","name":"Чтение"}],"attributes":[]}],"resources":[{"id":"r","name":"Redis","category_id":"db","requestable":true}],"people":[{"id":"anna","name":"Анна"}],"groups":[],"roles":[],"memberships":[],"assignments":[],"uses":[]}`

func TestIndependentEntitiesAndFieldsSurviveMerge(t *testing.T) {
	current := strings.Replace(baseGraph, `"name":"Анна"`, `"name":"Анна A"`, 1)
	proposed := strings.Replace(baseGraph, `"name":"Redis"`, `"name":"Redis B"`, 1)
	r, err := Merge([]byte(baseGraph), []byte(current), []byte(proposed), nil)
	if err != nil || len(r.Conflicts) != 0 {
		t.Fatalf("merge: %+v %v", r, err)
	}
	if !strings.Contains(string(r.Graph), "Анна A") || !strings.Contains(string(r.Graph), "Redis B") {
		t.Fatal(string(r.Graph))
	}
	current = strings.Replace(baseGraph, `"name":"Redis"`, `"name":"Redis A"`, 1)
	proposed = strings.Replace(baseGraph, `"requestable":true`, `"requestable":false`, 1)
	r, err = Merge([]byte(baseGraph), []byte(current), []byte(proposed), nil)
	if err != nil || len(r.Conflicts) != 0 || !strings.Contains(string(r.Graph), `"requestable":false`) {
		t.Fatalf("fields: %+v %v", r, err)
	}
	changes, err := Diff([]byte(current), r.Graph)
	if err != nil || len(changes) != 1 || changes[0].Path != "/resources/r/requestable" {
		t.Fatalf("changes: %+v %v", changes, err)
	}
}

func TestMixedPlacementSurvivesRebaseAndExport(t *testing.T) {
	base, err := os.ReadFile("../../examples/common-requirements/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var proposed, current map[string]any
	json.Unmarshal(base, &proposed)
	json.Unmarshal(base, &current)
	proposed["policy_semantics_version"] = 5
	policies := proposed["policies"].([]any)
	policies[2].(map[string]any)["tasks"].([]any)[0].(map[string]any)["position"] = "common-security"
	current["resources"].([]any)[1].(map[string]any)["name"] = "Redis renamed by accepted PR"
	p, _ := json.Marshal(proposed)
	c, _ := json.Marshal(current)
	r, err := Merge(base, c, p, nil)
	if err != nil || len(r.Conflicts) != 0 {
		t.Fatalf("mixed rebase: %+v %v", r, err)
	}
	var exported map[string]any
	json.Unmarshal(r.Graph, &exported)
	if exported["policy_semantics_version"].(float64) != 5 || exported["policies"].([]any)[2].(map[string]any)["tasks"].([]any)[0].(map[string]any)["position"] != "common-security" || exported["resources"].([]any)[1].(map[string]any)["name"] != "Redis renamed by accepted PR" {
		t.Fatal(string(r.Graph))
	}
	// Nested tasks stay atomic: conflicting position edits are resolved explicitly.
	current["policies"].([]any)[2].(map[string]any)["tasks"].([]any)[0].(map[string]any)["mode"] = "all"
	c, _ = json.Marshal(current)
	r, err = Merge(base, c, p, nil)
	if err != nil || len(r.Conflicts) != 1 || r.Conflicts[0].Path != "/policies/pg-check/tasks" {
		t.Fatalf("task conflict: %+v %v", r, err)
	}
}
func TestConflictRequiresExplicitChoiceAndRejectsUnknownResolution(t *testing.T) {
	c := strings.Replace(baseGraph, `"name":"Redis"`, `"name":"Current"`, 1)
	p := strings.Replace(baseGraph, `"name":"Redis"`, `"name":"Proposed"`, 1)
	r, err := Merge([]byte(baseGraph), []byte(c), []byte(p), nil)
	if err != nil || len(r.Conflicts) != 1 || len(r.Graph) != 0 || r.Conflicts[0].Path != "/resources/r/name" {
		t.Fatalf("conflict %+v %v", r, err)
	}
	for _, choice := range []string{"current", "proposed"} {
		r, err = Merge([]byte(baseGraph), []byte(c), []byte(p), map[string]string{"/resources/r/name": choice})
		if err != nil || len(r.Conflicts) != 0 {
			t.Fatalf("choice %s: %+v %v", choice, r, err)
		}
	}
	if _, err = Merge([]byte(baseGraph), []byte(c), []byte(p), map[string]string{"/resources/r/unknown": "current"}); err == nil {
		t.Fatal("unknown choice accepted")
	}
}
func TestDeleteVersusEditAndMergedReferences(t *testing.T) {
	var b map[string]any
	json.Unmarshal([]byte(baseGraph), &b)
	b["resources"] = []any{}
	deleted, _ := json.Marshal(b)
	edited := strings.Replace(baseGraph, `"name":"Redis"`, `"name":"Changed"`, 1)
	r, err := Merge([]byte(baseGraph), []byte(edited), deleted, nil)
	if err != nil || len(r.Conflicts) != 1 || r.Conflicts[0].ProposedExists {
		t.Fatalf("delete/edit: %+v %v", r, err)
	}
	// Each proposal is valid alone. Their combination would remove the category
	// needed by the other's newly added resource, so it must fail validation.
	json.Unmarshal([]byte(baseGraph), &b)
	b["resources"] = []any{}
	b["categories"] = []any{}
	removeAll, _ := json.Marshal(b)
	json.Unmarshal([]byte(baseGraph), &b)
	b["resources"] = append(b["resources"].([]any), map[string]any{"id": "new", "name": "New", "category_id": "db", "requestable": true})
	added, _ := json.Marshal(b)
	if _, err = Merge([]byte(baseGraph), removeAll, added, nil); err == nil {
		t.Fatal("dangling category accepted")
	}
}
func TestNestedOrderedArraysDoNotInterleave(t *testing.T) {
	b := strings.Replace(baseGraph, `"attributes":[]`, `"attributes":[{"id":"a","name":"A","kind":"string"}]`, 1)
	c := strings.Replace(b, `"name":"A","kind"`, `"name":"Current","kind"`, 1)
	p := strings.Replace(b, `"name":"A","kind"`, `"name":"Proposed","kind"`, 1)
	r, err := Merge([]byte(b), []byte(c), []byte(p), nil)
	if err != nil || len(r.Conflicts) != 1 || r.Conflicts[0].Path != "/categories/db/attributes" {
		t.Fatalf("array: %+v %v", r, err)
	}
}
