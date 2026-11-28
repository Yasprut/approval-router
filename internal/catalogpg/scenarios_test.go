package catalogpg

import (
	"context"
	"errors"
	"sync"
	"testing"
)

func scenarioFixture() ResearchScenario {
	return ResearchScenario{ID: "s1", Title: "Owner", Request: ResearchRequest{RequesterID: "anna", ResourceID: "redis", AccessTypeID: "read", DurationDays: "7"}, VirtualIDs: []string{}, Expectation: ResearchExpectation{State: "ready", Note: "Business owner must approve", CheckTasks: true, Tasks: []ResearchTaskExpectation{{TaskID: "owner-task", ResourceID: "redis", Mode: "any_one", Stage: 1, CandidateIDs: []string{"anna"}}}}}
}
func TestResearchScenariosValidateIndependentExpectations(t *testing.T) {
	valid := scenarioFixture()
	if err := ValidateResearchScenarios([]ResearchScenario{valid}); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*ResearchScenario){func(s *ResearchScenario) { s.Request.DurationDays = "1e2" }, func(s *ResearchScenario) { s.Request.DurationDays = "4294967296" }, func(s *ResearchScenario) { s.Expectation.Tasks[0].Stage = 0 }, func(s *ResearchScenario) { s.Expectation.Tasks[0].CandidateIDs = []string{"anna", "anna"} }, func(s *ResearchScenario) {
		s.Expectation.State = "unresolved"
		s.Expectation.ReasonCode = "missing_candidates"
	}, func(s *ResearchScenario) { s.VirtualIDs = []string{"anna", "anna"} }, func(s *ResearchScenario) { s.Title = "" }} {
		bad := scenarioFixture()
		mutate(&bad)
		if !errors.Is(ValidateResearchScenarios([]ResearchScenario{bad}), ErrInvalidScenarios) {
			t.Fatal(bad)
		}
	}
	if !errors.Is(ValidateResearchScenarios([]ResearchScenario{valid, valid}), ErrInvalidScenarios) {
		t.Fatal("duplicate ID allowed")
	}
}
func TestSharedResearchScenariosPersistAndCASWithPostgres(t *testing.T) {
	s := sourceTestStore(t)
	ctx := context.Background()
	initial, err := s.ResearchScenarios(ctx)
	if err != nil || initial.Revision != 0 || len(initial.Scenarios) != 0 {
		t.Fatal(initial, err)
	}
	first, err := s.UpdateResearchScenarios(ctx, 0, []ResearchScenario{scenarioFixture()})
	if err != nil || first.Revision != 1 {
		t.Fatal(first, err)
	}
	// Two operators editing the same revision: exactly one mutation is accepted.
	var wg sync.WaitGroup
	out := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.UpdateResearchScenarios(ctx, 1, []ResearchScenario{scenarioFixture()})
			out <- err
		}()
	}
	wg.Wait()
	close(out)
	successes, conflicts := 0, 0
	for err := range out {
		if err == nil {
			successes++
		} else if errors.Is(err, ErrScenariosChanged) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatal(successes, conflicts)
	}
	read, err := New(s.pool).ResearchScenarios(ctx)
	if err != nil || read.Revision != 2 || read.Scenarios[0].Expectation.Tasks[0].CandidateIDs[0] != "anna" {
		t.Fatal(read, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.UpdateResearchScenarios(cancelled, 2, nil); err == nil {
		t.Fatal("cancel allowed")
	}
	final, err := s.ResearchScenarios(ctx)
	if err != nil || final.Revision != 2 {
		t.Fatal(final, err)
	}
}
