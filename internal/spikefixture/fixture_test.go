package spikefixture

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestSharedFixtureIsCoherent(t *testing.T) {
	graphPath := filepath.Join("..", "..", "testdata", "spike", "graph.json")
	expectedPath := filepath.Join("..", "..", "testdata", "spike", "expected.json")
	graph, expected, err := Load(graphPath, expectedPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(graph.Resources) < 10 || len(expected.RoleCandidates) < 4 {
		t.Fatal("shared fixture lost a domain or role lookup case")
	}
	routesPath := filepath.Join("..", "..", "testdata", "spike", "routes.json")
	routes, err := LoadRoutes(routesPath, graph)
	if err != nil {
		t.Fatal(err)
	}
	if len(routes.Cases) != 10 {
		t.Fatalf("route examples = %d, want ten cases across three domains and two snapshots", len(routes.Cases))
	}
	policyPath := filepath.Join("..", "..", "experiments", "opa", "data.json")
	layouts, policies, err := LoadPolicyInventory(policyPath, graph)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateRoutePolicyReferences(routes, layouts, policies); err != nil {
		t.Fatal(err)
	}
	publicationPath := filepath.Join("..", "..", "testdata", "spike", "publication.json")
	if _, err := LoadPublication(publicationPath, graph, routes); err != nil {
		t.Fatal(err)
	}
}

func TestRouteFixtureRejectsReadyWithoutTasks(t *testing.T) {
	graphPath := filepath.Join("..", "..", "testdata", "spike", "graph.json")
	expectedPath := filepath.Join("..", "..", "testdata", "spike", "expected.json")
	graph, _, err := Load(graphPath, expectedPath)
	if err != nil {
		t.Fatal(err)
	}
	routesPath := filepath.Join("..", "..", "testdata", "spike", "routes.json")
	routes, err := LoadRoutes(routesPath, graph)
	if err != nil {
		t.Fatal(err)
	}
	routes.Cases[0].ExpectedStages = nil
	if err := ValidateRoutes(routes, graph); err == nil || !strings.Contains(err.Error(), "incomplete READY") {
		t.Fatalf("invalid READY expectation error = %v", err)
	}
}

func TestRouteFixtureRejectsPartialUnresolvedRoute(t *testing.T) {
	graphPath := filepath.Join("..", "..", "testdata", "spike", "graph.json")
	expectedPath := filepath.Join("..", "..", "testdata", "spike", "expected.json")
	graph, _, err := Load(graphPath, expectedPath)
	if err != nil {
		t.Fatal(err)
	}
	routesPath := filepath.Join("..", "..", "testdata", "spike", "routes.json")
	routes, err := LoadRoutes(routesPath, graph)
	if err != nil {
		t.Fatal(err)
	}
	var unresolved *RouteCase
	for i := range routes.Cases {
		if routes.Cases[i].ExpectedStatus == "UNRESOLVED" {
			unresolved = &routes.Cases[i]
			break
		}
	}
	if unresolved == nil {
		t.Fatal("fixture has no UNRESOLVED case")
	}
	unresolved.ExpectedStages = []StageExample{{Tasks: []TaskExample{{Reason: "partial", Mode: "any_one", CandidateIDs: []string{"anna"}}}}}
	if err := ValidateRoutes(routes, graph); err == nil || !strings.Contains(err.Error(), "incomplete UNRESOLVED") {
		t.Fatalf("partial UNRESOLVED expectation error = %v", err)
	}
}

func TestFixtureRejectsStructuralCycle(t *testing.T) {
	graphPath := filepath.Join("..", "..", "testdata", "spike", "graph.json")
	expectedPath := filepath.Join("..", "..", "testdata", "spike", "expected.json")
	graph, expected, err := Load(graphPath, expectedPath)
	if err != nil {
		t.Fatal(err)
	}
	for i := range graph.Resources {
		if graph.Resources[i].ID == "it" {
			graph.Resources[i].ParentID = "pg143"
			break
		}
	}
	if err := Validate(graph, expected); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("structural cycle validation error = %v", err)
	}
}
