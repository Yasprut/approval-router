package openfga

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"testing"

	"approvalrouter/internal/catalog"
	"approvalrouter/internal/catalogpg"
)

func projectionCatalog(t *testing.T, graph catalog.Graph) *catalog.Catalog {
	t.Helper()
	encoded, err := json.Marshal(graph)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := catalog.ParseGraph(encoded)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func TestCatalogProjectionAndCompleteCandidatesWithOpenFGA(t *testing.T) {
	baseURL := os.Getenv("OPENFGA_TEST_URL")
	if baseURL == "" {
		t.Skip("set OPENFGA_TEST_URL to run the OpenFGA integration test")
	}
	graph := catalog.Graph{FormatVersion: catalog.GraphFormatVersion,
		Categories: []catalog.Category{{ID: "database", Name: "База данных"}},
		Resources: []catalog.Resource{
			{ID: "pg143", Name: "PostgreSQL 143", CategoryID: "database"},
			{ID: "finance", Name: "Финансовая система", CategoryID: "database"},
			{ID: "warehouse", Name: "Складская система", CategoryID: "database"},
		},
		People: []catalog.Named{{ID: "anna", Name: "Анна"}, {ID: "boris", Name: "Борис"}, {ID: "maria", Name: "Мария"}, {ID: "x", Name: "Заместитель"}},
		Groups: []catalog.Named{{ID: "owners", Name: "Владельцы"}},
		Roles:  []catalog.Named{{ID: "owner", Name: "Владелец"}},
		Memberships: []catalog.Membership{
			{ID: "m1", GroupID: "owners", PersonID: "boris"},
			{ID: "m2", GroupID: "owners", PersonID: "maria"},
		},
		Assignments: []catalog.Assignment{
			{ID: "a1", ResourceID: "pg143", RoleID: "owner", SubjectKind: "person", SubjectID: "anna"},
			{ID: "a2", ResourceID: "pg143", RoleID: "owner", SubjectKind: "group", SubjectID: "owners"},
		},
		Uses: []catalog.Use{{ID: "u1", ConsumerID: "finance", ProviderID: "pg143", Order: 2},
			{ID: "u2", ConsumerID: "warehouse", ProviderID: "pg143", Order: 1}},
		Replacements: []catalog.Replacement{{ID: "r1", PersonID: "anna", ReplacementPersonID: "x", Kind: "delegate"}},
	}
	encoded, err := json.Marshal(graph)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := catalog.ParseGraph(encoded)
	if err != nil {
		t.Fatal(err)
	}
	projection, err := BuildGraphProjection("catalog-candidates-integration", parsed)
	if err != nil {
		t.Fatal(err)
	}
	client := Client{BaseURL: baseURL}
	prepared, err := client.Prepare(context.Background(), projection)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(encoded)
	pinned, err := NewPinnedGraph(catalogpg.Version{ID: "v1", SnapshotJSON: encoded,
		SnapshotSHA256: hex.EncodeToString(hash[:]), OpenFGAStoreID: prepared.StoreID, OpenFGAModelID: prepared.ModelID})
	if err != nil {
		t.Fatal(err)
	}
	candidates, err := client.Candidates(context.Background(), pinned, "pg143", "owner")
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 3 || candidates[0] != "anna" || candidates[1] != "boris" || candidates[2] != "maria" {
		t.Fatalf("incomplete candidate set: %v", candidates)
	}
	substitutes, err := client.Replacements(context.Background(), pinned, "anna", "delegate")
	if err != nil || len(substitutes) != 1 || substitutes[0] != "x" {
		t.Fatalf("replacement projection = %v, %v", substitutes, err)
	}
	// An unexpected write after preparation must fail the lookup instead of
	// quietly returning only the two group members.
	if err := client.post(context.Background(), "/stores/"+url.PathEscape(prepared.StoreID)+"/write", map[string]any{
		"authorization_model_id": prepared.ModelID,
		"deletes": map[string]any{"tuple_keys": []Tuple{{
			User: "user:" + encodedUID("anna"), Relation: "assignee",
			Object: "role_binding:" + RoleBindingID("pg143", "owner"),
		}}},
	}, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := client.Candidates(context.Background(), pinned, "pg143", "owner"); !errors.Is(err, ErrProjectionMismatch) || got != nil {
		t.Fatalf("removed candidate was hidden: candidates=%v err=%v", got, err)
	}
	consumers, err := client.UsingResources(context.Background(), pinned, "pg143")
	if err != nil || len(consumers) != 2 || consumers[0] != "warehouse" || consumers[1] != "finance" {
		t.Fatalf("using resources = %v, %v", consumers, err)
	}
}

func TestGraphProjectionKeepsDistinctBindingsAndAllRelationshipFacts(t *testing.T) {
	graph := catalog.Graph{FormatVersion: catalog.GraphFormatVersion,
		Categories: []catalog.Category{{ID: "custom", Name: "Созданная категория"}},
		Resources: []catalog.Resource{
			{ID: "a__b", Name: "Первый", CategoryID: "custom", ParentID: "a"},
			{ID: "a", Name: "Второй", CategoryID: "custom"},
		},
		People:      []catalog.Named{{ID: "u:#", Name: "Владелец"}},
		Groups:      []catalog.Named{{ID: "g", Name: "Группа"}},
		Roles:       []catalog.Named{{ID: "c", Name: "Роль C"}, {ID: "b__c", Name: "Роль BC"}},
		Memberships: []catalog.Membership{{ID: "m1", GroupID: "g", PersonID: "u:#"}},
		Assignments: []catalog.Assignment{
			{ID: "a1", ResourceID: "a__b", RoleID: "c", SubjectKind: "person", SubjectID: "u:#"},
			{ID: "a2", ResourceID: "a", RoleID: "b__c", SubjectKind: "group", SubjectID: "g"},
		},
		Uses: []catalog.Use{{ID: "use1", ConsumerID: "a__b", ProviderID: "a"}},
	}
	projection, err := BuildGraphProjection("version-1", projectionCatalog(t, graph))
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(projection.Model) {
		t.Fatal("OpenFGA model is invalid JSON")
	}
	if _, count, err := DigestTuples(projection.Tuples); err != nil || count != 5 {
		t.Fatalf("projection has %d tuples: %v", count, err)
	}
	got := make(map[Tuple]bool)
	for _, tuple := range projection.Tuples {
		got[tuple] = true
	}
	want := []Tuple{
		{Object: "resource:YV9fYg", Relation: "parent", User: "resource:YQ"},
		{Object: "group:Zw", Relation: "member", User: "user:dToj"},
		{Object: "role_binding:" + RoleBindingID("a__b", "c"), Relation: "assignee", User: "user:dToj"},
		{Object: "role_binding:" + RoleBindingID("a", "b__c"), Relation: "assignee", User: "group:Zw#member"},
		{Object: "resource:YV9fYg", Relation: "uses", User: "resource:YQ"},
	}
	for _, tuple := range want {
		if !got[tuple] {
			t.Fatalf("missing projected fact %+v", tuple)
		}
	}
	if RoleBindingID("a__b", "c") == RoleBindingID("a", "b__c") {
		t.Fatal("different resource-role pairs collided")
	}
}
