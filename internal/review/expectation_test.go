package review

import (
	"approvalrouter/internal/route"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"testing"
)

func TestExactAndPartialObligations(t *testing.T) {
	// ALL with Anna absent: Boris AND one of X/Y. These expectations are authored
	// from the confirmed business rule, never recorded from a calculator result.
	e := RouteExpectation{FormatVersion: 1, Mode: "exact", LayoutID: "it", Stages: [][]TaskExpectation{{{PolicyTaskID: "owners", ResourceID: "r", Mode: "all", Candidates: []string{"boris"}}, {PolicyTaskID: "owners", ResourceID: "r", Mode: "any_one", ReplacementFor: "anna", Candidates: []string{"x", "y"}}}}}
	r := route.Result{SelectedLayoutID: "it", Ready: []route.Stage{{Tasks: []route.Task{{PolicyTaskID: "owners", ApprovalResourceID: "r", Mode: "all", CandidateUserIDs: []string{"boris"}}, {PolicyTaskID: "owners", ApprovalResourceID: "r", Mode: "any_one", ReplacementFor: "anna", CandidateUserIDs: []string{"y", "x"}}}}}}
	if e.validate() != nil || !e.matches(r) {
		t.Fatal("valid separate replacement obligation rejected")
	}
	for _, mutation := range []string{"extra", "missing", "mode", "candidate", "order"} {
		t.Run(mutation, func(t *testing.T) {
			b, _ := json.Marshal(r)
			var v route.Result
			_ = json.Unmarshal(b, &v)
			switch mutation {
			case "extra":
				v.Ready[0].Tasks = append(v.Ready[0].Tasks, route.Task{PolicyTaskID: "extra"})
			case "missing":
				v.Ready[0].Tasks = v.Ready[0].Tasks[:1]
			case "mode":
				v.Ready[0].Tasks[1].Mode = "all"
			case "candidate":
				v.Ready[0].Tasks[1].CandidateUserIDs = []string{"z"}
			case "order":
				v.Ready = []route.Stage{{Tasks: v.Ready[0].Tasks[:1]}, {Tasks: v.Ready[0].Tasks[1:]}}
			}
			if !v.IsReady() || e.matches(v) {
				t.Fatal("ready but wrong route passed")
			}
		})
	}
	e.Mode = "partial"
	e.Stages = e.Stages[:1]
	e.Stages[0] = e.Stages[0][:1]
	r.Ready[0].Tasks = append(r.Ready[0].Tasks, route.Task{})
	if !e.matches(r) {
		t.Fatal("partial must allow unasserted properties")
	}
}
func TestLegacySuiteHashAndStrictNewFormat(t *testing.T) {
	raw := `{"checks":[{"id":"a","request":{"requester_id":"r","resource_id":"x","access_type_id":"read"},"expect":"ready"}]}`
	suite, err := ParseSuite([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	hash, _ := suite.Hash()
	if hash != fmt.Sprintf("%x", sha256.Sum256([]byte(raw))) {
		t.Fatal("legacy digest changed")
	}
	for _, expect := range []string{`{"format_version":9,"mode":"exact"}`, `{"format_version":1,"mode":"exact","layout_id":"it"}`, `{"format_version":1,"mode":"partial","unknown":1}`, `{"format_version":1,"mode":"partial","mode":"exact"}`, `{"format_version":1,"mode":"partial","stages":[[{"policy_task_id":"t","resource_id":"r","candidates":["a","a"]}]]}`, `{"format_version":1,"mode":"partial","stages":[[{"policy_task_id":"t","resource_id":"r"}]],"forbidden_task_ids":["t"]}`} {
		input := raw[:len(raw)-3] + `,"route":` + expect + `}]}`
		if _, err := ParseSuite([]byte(input)); err == nil {
			t.Fatalf("accepted %s", input)
		}
	}
}
