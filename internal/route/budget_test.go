package route

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"approvalrouter/internal/availability"
	"approvalrouter/internal/catalog"
	"approvalrouter/internal/rebac/openfga"
)

func TestBudgetsAbortWholeRoute(t *testing.T) {
	for _, kind := range []string{"tasks", "candidates", "evidence", "response"} {
		t.Run(kind, func(t *testing.T) {
			c := testCalculator(t)
			c.Limits = DefaultWorkLimits()
			switch kind {
			case "tasks":
				c.Limits.Tasks = 1
			case "candidates":
				c.Limits.Candidates = 1
			case "evidence":
				c.Limits.EvidenceSteps = 1
			case "response":
				c.Limits.ResponseBytes = 1
			}
			result, err := calculate(t, c, routeVersion(t), availability.NewStore().Pin(), Request{RequesterID: "requester", ResourceID: "pg143", AccessTypeID: "modify_data"})
			if !errors.Is(err, ErrCalculationLimit) || len(result.Ready) > 0 || len(result.Reasons) > 0 {
				t.Fatalf("%+v %v", result, err)
			}
		})
	}
}
func TestReplacementDepthAndVisitLimits(t *testing.T) {
	for _, kind := range []string{"depth", "visits"} {
		t.Run(kind, func(t *testing.T) {
			v := routeVersion(t)
			var g catalog.Graph
			json.Unmarshal(v.SnapshotJSON, &g)
			g.Replacements = nil
			s := availability.NewStore()
			for i := 0; i < 12; i++ {
				id := fmt.Sprintf("link%d", i)
				g.People = append(g.People, catalog.Named{ID: id, Name: id})
				previous := "a"
				if i > 0 {
					previous = fmt.Sprintf("link%d", i-1)
				}
				g.Replacements = append(g.Replacements, catalog.Replacement{ID: id, PersonID: previous, ReplacementPersonID: id, Kind: "delegate"})
				if i < 11 {
					s.Confirm(availability.Period{ID: id, PersonID: id, StartsOn: "2026-10-01", EndsOn: "2026-10-31"})
				}
			}
			s.Confirm(availability.Period{ID: "a", PersonID: "a", StartsOn: "2026-10-01", EndsOn: "2026-10-31"})
			s.Confirm(availability.Period{ID: "b", PersonID: "b", StartsOn: "2026-10-01", EndsOn: "2026-10-31"})
			data, _ := json.Marshal(g)
			hash := sha256.Sum256(data)
			v.SnapshotJSON = data
			v.SnapshotSHA256 = hex.EncodeToString(hash[:])
			c := testCalculator(t)
			c.Limits = DefaultWorkLimits()
			if kind == "depth" {
				c.Limits.ReplacementDepth = 4
			} else {
				c.Limits.ReplacementVisits = 4
			}
			result, err := calculate(t, c, v, s.Pin(), Request{RequesterID: "requester", ResourceID: "pg143", AccessTypeID: "modify_data"})
			if !errors.Is(err, ErrCalculationLimit) || len(result.Ready) > 0 {
				t.Fatal(result, err)
			}
		})
	}
}
func TestGraphCacheKeepsRequestAvailabilityAndDateFresh(t *testing.T) {
	c := testCalculator(t)
	c.Graphs = openfga.NewGraphCache()
	v := routeVersion(t)
	store := availability.NewStore()
	duration := uint32(40)
	request := Request{RequesterID: "requester", ResourceID: "payments", AccessTypeID: "export", Purpose: "audit", DurationDays: &duration}
	at := time.Date(2026, 10, 14, 23, 59, 59, 0, time.UTC)
	ready, err := c.CalculatePinned(context.Background(), v, store.Pin(), request, at, time.UTC)
	if err != nil || !ready.IsReady() {
		t.Fatal(ready, err)
	}
	store.Confirm(availability.Period{ID: "a", PersonID: "a", StartsOn: "2026-10-15", EndsOn: "2026-10-20"})
	before := store.Pin()
	after, err := c.CalculatePinned(context.Background(), v, before, request, at.Add(time.Second), time.UTC)
	if err != nil || !after.IsReady() || after.Context.AvailabilityVersionID != "1" || reflect.DeepEqual(ready.Ready, after.Ready) {
		t.Fatal(after, err)
	}
	store.CancelRemaining("a", "2026-10-15")
	returned, err := c.CalculatePinned(context.Background(), v, store.Pin(), request, at.Add(time.Second), time.UTC)
	if err != nil || !returned.IsReady() || !reflect.DeepEqual(returned.Ready, ready.Ready) {
		t.Fatal(returned, err)
	}
	pinnedOld, err := c.CalculatePinned(context.Background(), v, before, request, at.Add(time.Second), time.UTC)
	if err != nil || !reflect.DeepEqual(pinnedOld.Ready, after.Ready) {
		t.Fatal("old availability mutated", err)
	}
	request.Purpose = ""
	fresh, err := c.CalculatePinned(context.Background(), v, store.Pin(), request, at, time.UTC)
	if err != nil || reflect.DeepEqual(fresh.Ready, ready.Ready) {
		t.Fatal("request cached", fresh, err)
	}
}

func TestConvergingReplacementBranchesHaveGlobalBudget(t *testing.T) {
	v := routeVersion(t)
	var g catalog.Graph
	json.Unmarshal(v.SnapshotJSON, &g)
	g.Replacements = nil
	store := availability.NewStore()
	absent := func(id string) {
		store.Confirm(availability.Period{ID: "leave-" + id, PersonID: id, StartsOn: "2026-10-01", EndsOn: "2026-10-31"})
	}
	absent("a")
	absent("b")
	previous := []string{"a"}
	for depth := 0; depth < 8; depth++ {
		next := []string{fmt.Sprintf("branch%d-a", depth), fmt.Sprintf("branch%d-b", depth)}
		for _, id := range next {
			g.People = append(g.People, catalog.Named{ID: id, Name: id})
			if depth < 7 {
				absent(id)
			}
		}
		for _, from := range previous {
			for _, to := range next {
				g.Replacements = append(g.Replacements, catalog.Replacement{ID: from + "-" + to, PersonID: from, ReplacementPersonID: to, Kind: "delegate"})
			}
		}
		previous = next
	}
	data, _ := json.Marshal(g)
	hash := sha256.Sum256(data)
	v.SnapshotJSON = data
	v.SnapshotSHA256 = hex.EncodeToString(hash[:])
	c := testCalculator(t)
	c.Limits = DefaultWorkLimits()
	c.Limits.EvidenceSteps = 50
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	result, err := c.CalculatePinned(ctx, v, store.Pin(), Request{RequesterID: "requester", ResourceID: "pg143", AccessTypeID: "modify_data"}, time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC), time.UTC)
	if !errors.Is(err, ErrCalculationLimit) || result.IsReady() {
		t.Fatal(result, err)
	}
}
