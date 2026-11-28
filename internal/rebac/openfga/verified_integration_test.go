package openfga

import (
	"context"
	"errors"
	"os"
	"testing"
)

func TestVerifiedRelationsWithRealOpenFGA(t *testing.T) {
	baseURL := os.Getenv("OPENFGA_TEST_URL")
	if baseURL == "" {
		t.Skip("set OPENFGA_TEST_URL")
	}
	ctx := context.Background()
	p := candidatePinnedGraph(t, "a", "b", "c")
	projection, _ := BuildGraphProjection("verified-cache-test", p.Catalog())
	client := Client{BaseURL: baseURL}
	prepared, err := client.Prepare(ctx, projection)
	if err != nil {
		t.Fatal(err)
	}
	p.storeID = prepared.StoreID
	p.modelID = prepared.ModelID
	p.key.store = p.storeID
	p.key.model = p.modelID
	source := NewVerifiedRelations(client)
	for i := 0; i < 2; i++ {
		got, err := source.Candidates(ctx, p, "pg143", "owner")
		if err != nil || len(got) != 3 {
			t.Fatal(got, err)
		}
	}
	extra := Tuple{User: "user:" + encodedUID("outside-catalog"), Relation: "assignee", Object: "role_binding:" + RoleBindingID("pg143", "owner")}
	root := "/stores/" + p.storeID
	if err := client.post(ctx, root+"/write", map[string]any{"authorization_model_id": p.modelID, "writes": map[string]any{"tuple_keys": []Tuple{extra}}}, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := source.Candidates(ctx, p, "pg143", "owner"); !errors.Is(err, ErrProjectionMismatch) || got != nil {
		t.Fatal("warm cache hid mutation", got, err)
	}
	if err := client.post(ctx, root+"/write", map[string]any{"authorization_model_id": p.modelID, "deletes": map[string]any{"tuple_keys": []Tuple{extra}}}, nil); err != nil {
		t.Fatal(err)
	}
	got, err := source.Candidates(ctx, p, "pg143", "owner")
	if err != nil || len(got) != 3 {
		t.Fatal("recovery failed", got, err)
	}
}
