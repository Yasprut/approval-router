package pbac

import (
	"context"
	"os"
	"reflect"
	"testing"

	"approvalrouter/internal/catalog"
)

func TestCommonPolicyCandidateAndFullViewsAgree(t *testing.T) {
	raw, err := os.ReadFile("../../examples/common-requirements/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	g, err := catalog.ParseGraph(raw)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	e, err := NewEvaluator(ctx)
	if err != nil {
		t.Fatal(err)
	}
	days := uint32(31)
	for _, resource := range []string{"redis", "postgres"} {
		req := Request{ResourceID: resource, Access: "read", DurationDays: &days}
		full, err := e.EvaluateGraph(ctx, "common-version", g, req)
		if err != nil {
			t.Fatal(err)
		}
		brief, err := e.EvaluateGraphBrief(ctx, "common-version", g, req)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(full.Requirements, brief.Requirements) || len(full.UnplacedTaskIDs) > 0 || len(full.Requirements) < 2 {
			t.Fatalf("common requirements lost: %+v %+v", full, brief)
		}
	}
}
