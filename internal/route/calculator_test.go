package route

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	"approvalrouter/internal/availability"
	"approvalrouter/internal/catalog"
	"approvalrouter/internal/catalogpg"
	"approvalrouter/internal/pbac"
	"approvalrouter/internal/rebac/openfga"
)

type catalogRelations struct{ failure error }

func (r catalogRelations) Candidates(_ context.Context, pinned *openfga.PinnedGraph, resourceID, roleID string) ([]string, error) {
	if r.failure != nil {
		return nil, r.failure
	}
	var result []string
	for _, assignment := range pinned.Catalog().Assignments() {
		if assignment.ResourceID == resourceID && assignment.RoleID == roleID && assignment.SubjectKind == "person" {
			result = append(result, assignment.SubjectID)
		}
	}
	return result, nil
}
func (r catalogRelations) UsingResources(_ context.Context, pinned *openfga.PinnedGraph, id string) ([]string, error) {
	if r.failure != nil {
		return nil, r.failure
	}
	return pinned.Catalog().UsingResources(id)
}
func (r catalogRelations) Replacements(_ context.Context, pinned *openfga.PinnedGraph, personID, kind string) ([]string, error) {
	if r.failure != nil {
		return nil, r.failure
	}
	var result []string
	for _, link := range pinned.Catalog().Replacements() {
		if link.PersonID == personID && link.Kind == kind {
			result = append(result, link.ReplacementPersonID)
		}
	}
	return result, nil
}

func routeVersion(t *testing.T) catalogpg.Version {
	t.Helper()
	fixture, err := os.ReadFile("../pbac/testdata/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var graph catalog.Graph
	if err := json.Unmarshal(fixture, &graph); err != nil {
		t.Fatal(err)
	}
	graph.People = []catalog.Named{{ID: "requester", Name: "Requester"}, {ID: "a", Name: "A"}, {ID: "b", Name: "B"}, {ID: "x", Name: "X"}, {ID: "y", Name: "Y"}, {ID: "security", Name: "Security"}, {ID: "system-a", Name: "System A"}, {ID: "system-b", Name: "System B"}, {ID: "finance", Name: "Finance"}, {ID: "warehouse", Name: "Warehouse"}, {ID: "safety", Name: "Safety"}}
	graph.Resources = append(graph.Resources, catalog.Resource{ID: "sys-a", Name: "System A", CategoryID: "db_instance"}, catalog.Resource{ID: "sys-b", Name: "System B", CategoryID: "db_instance"})
	graph.Uses = []catalog.Use{{ID: "u1", ConsumerID: "sys-a", ProviderID: "pg143", Order: 1}, {ID: "u2", ConsumerID: "sys-b", ProviderID: "pg143", Order: 2}}
	add := func(id, resource, role, person string) {
		graph.Assignments = append(graph.Assignments, catalog.Assignment{ID: id, ResourceID: resource, RoleID: role, SubjectKind: "person", SubjectID: person})
	}
	add("a1", "pg143", "technical_owner", "a")
	add("a2", "pg143", "technical_owner", "b")
	add("a3", "pg143", "security", "security")
	add("a4", "sys-a", "system_owner", "system-a")
	add("a5", "sys-b", "system_owner", "system-b")
	add("a6", "payments", "data_owner", "finance")
	add("a7", "payments", "finance_control", "a")
	add("a8", "payments", "finance_control", "b")
	add("a9", "forklift", "equipment_owner", "warehouse")
	add("a10", "forklift", "work_safety", "safety")
	graph.Replacements = []catalog.Replacement{{ID: "r1", PersonID: "a", ReplacementPersonID: "x", Kind: "delegate"}, {ID: "r2", PersonID: "a", ReplacementPersonID: "y", Kind: "delegate"}}
	graph.ReplacementTemplates = []catalog.ReplacementTemplate{{ID: "deputies", Name: "Deputies", Kinds: []string{"delegate", "manager"}}}
	for i := range graph.Policies {
		for j := range graph.Policies[i].Tasks {
			graph.Policies[i].Tasks[j].ReplacementTemplateID = "deputies"
		}
	}
	if err := graph.Validate(); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(graph)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(data)
	return catalogpg.Version{ID: "v1", SnapshotJSON: data, SnapshotSHA256: hex.EncodeToString(hash[:]), OpenFGAStoreID: "store-1", OpenFGAModelID: "model-1"}
}

func testCalculator(t *testing.T) Calculator {
	t.Helper()
	e, err := pbac.NewEvaluator(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return Calculator{PBAC: e, Relations: catalogRelations{}}
}

func calculate(t *testing.T, c Calculator, version catalogpg.Version, snapshot availability.Snapshot, request Request) (Result, error) {
	t.Helper()
	return c.CalculatePinned(context.Background(), version, snapshot, request, time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC), time.UTC)
}

func TestExplainedCalculationPreservesResultAndPinnedDiagnostics(t *testing.T) {
	c, version, snapshot := testCalculator(t), routeVersion(t), availability.NewStore().Pin()
	at := time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)
	for _, check := range []struct {
		name, resource, access, purpose string
	}{
		{"ready", "pg143", "modify_data", ""},
		{"missing attribute", "pg143-plain", "modify_data", ""},
		{"explicit exception", "pg143", "modify_data", "audit"},
		{"ambiguous layout", "pg143", "modify_data", "conflict"},
		{"unplaced task", "pg143", "read_data", "unplaced"},
	} {
		t.Run(check.name, func(t *testing.T) {
			request := Request{RequesterID: "requester", ResourceID: check.resource, AccessTypeID: check.access, Purpose: check.purpose}
			ordinary, err := c.CalculatePinned(context.Background(), version, snapshot, request, at, time.UTC)
			if err != nil {
				t.Fatal(err)
			}
			explained, decision, err := c.CalculatePinnedExplained(context.Background(), version, snapshot, request, at, time.UTC)
			if err != nil || !reflect.DeepEqual(ordinary, explained) {
				t.Fatalf("diagnostics changed calculation: ordinary=%+v, explained=%+v, err=%v", ordinary, explained, err)
			}
			if decision.VersionID != version.ID || decision.SelectedLayoutID != explained.SelectedLayoutID || len(decision.PolicyChecks) == 0 || len(decision.LayoutChecks) == 0 {
				t.Fatalf("diagnostics are not bound to the pinned result: %+v", decision)
			}
			if len(explained.Reasons) > 0 && len(explained.Ready) > 0 {
				t.Fatal("unresolved response contains a partial route")
			}
			switch check.name {
			case "missing attribute":
				found := false
				for _, policy := range decision.PolicyChecks {
					for _, condition := range policy.FailedConditions {
						found = found || policy.PolicyID == "it_high" && condition.Kind == "resource_attr_eq" && condition.Reason == "attribute_missing"
					}
				}
				if !found {
					t.Fatal("missing attribute is not explained")
				}
			case "explicit exception":
				if !reflect.DeepEqual(decision.ExcludedTaskIDs, []string{"it-security"}) {
					t.Fatalf("exclusions: %v", decision.ExcludedTaskIDs)
				}
			case "ambiguous layout":
				if decision.LayoutStatus != "ambiguous" {
					t.Fatalf("layout status: %s", decision.LayoutStatus)
				}
			case "unplaced task":
				if !reflect.DeepEqual(decision.UnplacedTaskIDs, []string{"it-unplaced"}) {
					t.Fatalf("unplaced tasks: %v", decision.UnplacedTaskIDs)
				}
			}
		})
	}
}

func TestRoutesAcrossDomainsAndOrderedUses(t *testing.T) {
	version := routeVersion(t)
	c := testCalculator(t)
	store := availability.NewStore()
	duration := uint32(40)
	checks := []struct {
		name    string
		request Request
		stages  int
		modes   []string
	}{
		{"it", Request{RequesterID: "requester", ResourceID: "pg143", AccessTypeID: "modify_data"}, 4, []string{"any_one", "any_one", "any_one", "any_one"}},
		{"finance", Request{RequesterID: "requester", ResourceID: "payments", AccessTypeID: "export", Purpose: "audit", DurationDays: &duration}, 2, []string{"any_one", "all"}},
		{"warehouse", Request{RequesterID: "requester", ResourceID: "forklift", AccessTypeID: "operate"}, 2, []string{"any_one", "any_one"}},
	}
	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			result, err := calculate(t, c, version, store.Pin(), check.request)
			if err != nil || !result.IsReady() || len(result.Ready) != check.stages {
				t.Fatalf("result = %+v, %v", result, err)
			}
			var modes []string
			for _, stage := range result.Ready {
				for _, task := range stage.Tasks {
					modes = append(modes, task.Mode)
				}
			}
			if !reflect.DeepEqual(modes, check.modes) {
				t.Fatalf("modes = %v, want %v", modes, check.modes)
			}
		})
	}
	it, err := calculate(t, c, version, store.Pin(), checks[0].request)
	if err != nil {
		t.Fatal(err)
	}
	if it.Ready[1].Tasks[0].ApprovalResourceID != "sys-a" || it.Ready[2].Tasks[0].ApprovalResourceID != "sys-b" {
		t.Fatalf("wrong uses order: %+v", it.Ready)
	}
}

func TestAllReplacementAndAnyOneOriginal(t *testing.T) {
	version := routeVersion(t)
	c := testCalculator(t)
	store := availability.NewStore()
	start, _ := availability.ParseDate("2026-10-10")
	end, _ := availability.ParseDate("2026-10-20")
	if _, err := store.Confirm(availability.Period{ID: "leave-a", PersonID: "a", StartsOn: start, EndsOn: end}); err != nil {
		t.Fatal(err)
	}
	duration := uint32(40)
	finance, err := calculate(t, c, version, store.Pin(), Request{RequesterID: "requester", ResourceID: "payments", AccessTypeID: "export", Purpose: "audit", DurationDays: &duration})
	if err != nil || !finance.IsReady() {
		t.Fatalf("finance = %+v, %v", finance, err)
	}
	tasks := finance.Ready[1].Tasks
	if len(tasks) != 2 || tasks[0].Mode != "all" || !reflect.DeepEqual(tasks[0].CandidateUserIDs, []string{"b"}) || tasks[1].Mode != "any_one" || !reflect.DeepEqual(tasks[1].CandidateUserIDs, []string{"x", "y"}) {
		t.Fatalf("ALL replacement = %+v", tasks)
	}
	if !reflect.DeepEqual(tasks[1].Evidence[0].Paths, [][]EvidenceStep{{{Kind: "assignment", ID: "a7"}, {Kind: "replacement", ID: "r1"}}}) ||
		!reflect.DeepEqual(tasks[1].Evidence[1].Paths, [][]EvidenceStep{{{Kind: "assignment", ID: "a7"}, {Kind: "replacement", ID: "r2"}}}) {
		t.Fatalf("replacement evidence = %+v", tasks[1].Evidence)
	}
	it, err := calculate(t, c, version, store.Pin(), Request{RequesterID: "requester", ResourceID: "pg143", AccessTypeID: "modify_data"})
	if err != nil || !it.IsReady() || !reflect.DeepEqual(it.Ready[0].Tasks[0].CandidateUserIDs, []string{"b"}) {
		t.Fatalf("ANY_ONE kept substitutes despite available B: %+v, %v", it, err)
	}
}

func TestDuplicateCandidateKeepsBothAssignmentPaths(t *testing.T) {
	version := routeVersion(t)
	var graph catalog.Graph
	if err := json.Unmarshal(version.SnapshotJSON, &graph); err != nil {
		t.Fatal(err)
	}
	graph.Groups = []catalog.Named{{ID: "owners", Name: "Owners"}}
	graph.Memberships = []catalog.Membership{{ID: "m1", GroupID: "owners", PersonID: "b"}}
	graph.Assignments = append(graph.Assignments, catalog.Assignment{ID: "a11", ResourceID: "pg143", RoleID: "technical_owner", SubjectKind: "group", SubjectID: "owners"})
	data, err := json.Marshal(graph)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(data)
	version.SnapshotJSON, version.SnapshotSHA256 = data, hex.EncodeToString(hash[:])
	// The mock emulates OpenFGA's deduplicated candidate result. The route
	// explanation still records the direct and group paths.
	c := testCalculator(t)
	c.Relations = deduplicatedRelations{catalogRelations{}}
	result, err := calculate(t, c, version, availability.NewStore().Pin(), Request{RequesterID: "requester", ResourceID: "pg143", AccessTypeID: "modify_data"})
	if err != nil || !result.IsReady() {
		t.Fatalf("result = %+v, %v", result, err)
	}
	for _, evidence := range result.Ready[0].Tasks[0].Evidence {
		if evidence.UserID == "b" && !reflect.DeepEqual(evidence.Paths, [][]EvidenceStep{{{Kind: "assignment", ID: "a2"}}, {{Kind: "assignment", ID: "a11"}, {Kind: "membership", ID: "m1"}}}) {
			t.Fatalf("paths = %+v", evidence.Paths)
		}
	}
}

type deduplicatedRelations struct{ catalogRelations }

func (r deduplicatedRelations) Candidates(ctx context.Context, p *openfga.PinnedGraph, resourceID, roleID string) ([]string, error) {
	items, err := r.catalogRelations.Candidates(ctx, p, resourceID, roleID)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var result []string
	for _, id := range items {
		if !seen[id] {
			seen[id] = true
			result = append(result, id)
		}
	}
	return result, nil
}

type pinnedVersionSource struct {
	version catalogpg.Version
	calls   int
}

func (s *pinnedVersionSource) Pin(context.Context) (catalogpg.Version, error) {
	s.calls++
	return s.version, nil
}

type pinnedAvailabilitySource struct {
	snapshot availability.Snapshot
	calls    int
}

func (s *pinnedAvailabilitySource) Pin(context.Context) (availability.Snapshot, error) {
	s.calls++
	return s.snapshot, nil
}

func TestServicePinsSourcesOnceAndUsesBusinessDate(t *testing.T) {
	versions := &pinnedVersionSource{version: routeVersion(t)}
	absences := &pinnedAvailabilitySource{snapshot: availability.NewStore().Pin()}
	service := Service{Catalog: versions, Availability: absences, Calculator: testCalculator(t),
		BusinessZone: time.FixedZone("Moscow", 3*60*60), Now: func() time.Time { return time.Date(2026, 10, 14, 22, 30, 0, 0, time.UTC) }}
	result, err := service.Calculate(context.Background(), Request{RequesterID: "requester", ResourceID: "forklift", AccessTypeID: "operate"})
	if err != nil || !result.IsReady() || result.Context.AvailabilityDate != "2026-10-15" || versions.calls != 1 || absences.calls != 1 {
		t.Fatalf("service result = %+v, %v; pins %d/%d", result, err, versions.calls, absences.calls)
	}
}

func TestUnresolvedNeverReturnsPartialStagesAndDependencyErrorsStayErrors(t *testing.T) {
	version := routeVersion(t)
	c := testCalculator(t)
	store := availability.NewStore()
	graph := catalog.Graph{}
	if err := json.Unmarshal(version.SnapshotJSON, &graph); err != nil {
		t.Fatal(err)
	}
	graph.Uses[1].Order = 0
	data, err := json.Marshal(graph)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(data)
	version.SnapshotJSON, version.SnapshotSHA256 = data, hex.EncodeToString(hash[:])
	request := Request{RequesterID: "requester", ResourceID: "pg143", AccessTypeID: "modify_data"}
	result, err := calculate(t, c, version, store.Pin(), request)
	if err != nil || result.IsReady() || len(result.Ready) != 0 || len(result.Reasons) != 1 || result.Reasons[0].Code != "USING_RESOURCE_ORDER_UNDEFINED" {
		t.Fatalf("undefined order = %+v, %v", result, err)
	}
	c.Relations = catalogRelations{failure: errors.New("OpenFGA unavailable")}
	result, err = calculate(t, c, version, store.Pin(), request)
	if err == nil || len(result.Ready) != 0 || len(result.Reasons) != 0 {
		t.Fatalf("dependency failure = %+v, %v", result, err)
	}
}

func TestReplacementPriorityFallsBackAndCycleStops(t *testing.T) {
	version := routeVersion(t)
	var graph catalog.Graph
	if err := json.Unmarshal(version.SnapshotJSON, &graph); err != nil {
		t.Fatal(err)
	}
	graph.Replacements = append(graph.Replacements,
		catalog.Replacement{ID: "r3", PersonID: "a", ReplacementPersonID: "security", Kind: "manager"},
		catalog.Replacement{ID: "r4", PersonID: "x", ReplacementPersonID: "a", Kind: "delegate"})
	data, err := json.Marshal(graph)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(data)
	version.SnapshotJSON, version.SnapshotSHA256 = data, hex.EncodeToString(hash[:])
	store := availability.NewStore()
	start, _ := availability.ParseDate("2026-10-10")
	end, _ := availability.ParseDate("2026-10-20")
	for _, id := range []string{"a", "x", "y"} {
		if _, err := store.Confirm(availability.Period{ID: "leave-" + id, PersonID: id, StartsOn: start, EndsOn: end}); err != nil {
			t.Fatal(err)
		}
	}
	duration := uint32(40)
	request := Request{RequesterID: "requester", ResourceID: "payments", AccessTypeID: "export", Purpose: "audit", DurationDays: &duration}
	result, err := calculate(t, testCalculator(t), version, store.Pin(), request)
	if err != nil || !result.IsReady() {
		t.Fatalf("fallback result = %+v, %v", result, err)
	}
	sub := result.Ready[1].Tasks[1]
	if !reflect.DeepEqual(sub.CandidateUserIDs, []string{"security"}) || !reflect.DeepEqual(sub.Evidence[0].Paths, [][]EvidenceStep{{{Kind: "assignment", ID: "a7"}, {Kind: "replacement", ID: "r3"}}}) {
		t.Fatalf("manager fallback = %+v", sub)
	}
	// Remove the manager fallback: the delegate cycle must terminate with an
	// unresolved route and no already-built data-owner stage.
	graph.Replacements = append(graph.Replacements[:2], graph.Replacements[3])
	data, err = json.Marshal(graph)
	if err != nil {
		t.Fatal(err)
	}
	hash = sha256.Sum256(data)
	version.SnapshotJSON, version.SnapshotSHA256 = data, hex.EncodeToString(hash[:])
	result, _, trace, err := testCalculator(t).CalculatePinnedTraced(context.Background(), version, store.Pin(), request, time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC), time.UTC)
	sawCycle, sawEmpty := false, false
	for _, event := range trace.Events {
		sawCycle = sawCycle || event.Kind == "cycle"
		sawEmpty = sawEmpty || event.Kind == "empty_branch"
	}
	if !sawCycle || !sawEmpty {
		t.Fatal("failed branches not recorded", trace)
	}
	if err != nil || result.IsReady() || len(result.Ready) != 0 || len(result.Reasons) == 0 || result.Reasons[0].Code != "NO_AVAILABLE_APPROVER" {
		t.Fatalf("cycle without fallback = %+v, %v", result, err)
	}
}

func TestTracedPassPreservesRouteAndDoesNotSearchSkippedANY(t *testing.T) {
	c, version := testCalculator(t), routeVersion(t)
	store := availability.NewStore()
	if _, err := store.Confirm(availability.Period{ID: "leave", PersonID: "a", StartsOn: "2026-10-10", EndsOn: "2026-10-20"}); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)
	for _, resource := range []string{"pg143", "payments"} {
		req := Request{RequesterID: "requester", ResourceID: resource, AccessTypeID: "modify_data"}
		if resource == "payments" {
			days := uint32(40)
			req.AccessTypeID = "export"
			req.Purpose = "audit"
			req.DurationDays = &days
		}
		brief, err := calculate(t, c, version, store.Pin(), req)
		if err != nil {
			t.Fatal(err)
		}
		result, _, trace, err := c.CalculatePinnedTraced(context.Background(), version, store.Pin(), req, at, time.UTC)
		if err != nil || !reflect.DeepEqual(brief, result) {
			t.Fatal("trace changed route", result, err)
		}
		kinds := map[string]bool{}
		for _, event := range trace.Events {
			kinds[event.Kind] = true
		}
		if resource == "pg143" && (!kinds["any_replacements_skipped"] || kinds["replacement_step"]) {
			t.Fatal("ANY performed substitute search", trace)
		}
		if resource == "payments" && (!kinds["all_replacement_obligation"] || !kinds["replacement_available"]) {
			t.Fatal("ALL obligation not explained", trace)
		}
	}
}

func TestTraceLimitDoesNotTruncateCandidates(t *testing.T) {
	version := routeVersion(t)
	var g catalog.Graph
	if err := json.Unmarshal(version.SnapshotJSON, &g); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < MaxTraceEvents+20; i++ {
		id := fmt.Sprintf("many-%d", i)
		g.People = append(g.People, catalog.Named{ID: id, Name: id})
		g.Assignments = append(g.Assignments, catalog.Assignment{ID: "bind-" + id, ResourceID: "pg143", RoleID: "technical_owner", SubjectKind: "person", SubjectID: id})
	}
	data, _ := json.Marshal(g)
	digest := sha256.Sum256(data)
	version.SnapshotJSON = data
	version.SnapshotSHA256 = hex.EncodeToString(digest[:])
	result, _, trace, err := testCalculator(t).CalculatePinnedTraced(context.Background(), version, availability.NewStore().Pin(), Request{RequesterID: "requester", ResourceID: "pg143", AccessTypeID: "modify_data"}, time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC), time.UTC)
	if err != nil || !result.IsReady() || len(result.Ready[0].Tasks[0].CandidateUserIDs) != MaxTraceEvents+22 || !trace.Truncated || len(trace.Events) != MaxTraceEvents {
		t.Fatal("trace budget altered full obligation", result, trace, err)
	}
}
