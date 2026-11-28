package main

import (
	routev1 "approvalrouter/api/route/v1"
	"google.golang.org/protobuf/proto"
	"testing"
	"time"
)

func TestDueSlotSkipsMissedArrivals(t *testing.T) {
	index, skipped := dueSlot(2, 57*time.Millisecond, 10*time.Millisecond)
	if index != 5 || skipped != 3 {
		t.Fatalf("slot=%d drops=%d", index, skipped)
	}
	index, skipped = dueSlot(5, 59*time.Millisecond, 10*time.Millisecond)
	if index != 5 || skipped != 0 {
		t.Fatalf("same slot resent: %d/%d", index, skipped)
	}
}
func TestQuantilesKeepRejectionsSeparate(t *testing.T) {
	d := quantiles([]float64{8, 1, 3, 2})
	if d.Count != 4 || d.P50 != 2 || d.P95 != 8 || d.P99 != 8 {
		t.Fatal(d)
	}
}
func TestOraclePreservesCandidatesAndDoesNotMutateReply(t *testing.T) {
	r := &routev1.RouteCalculation{Context: &routev1.CalculationContext{ConfigurationVersionId: "a"}, Result: &routev1.RouteCalculation_Ready{Ready: &routev1.ReadyRoute{Stages: []*routev1.ApprovalStage{{Tasks: []*routev1.ApprovalTask{{CandidateUserIds: []string{"a", "b"}}}}}}}}
	copy := proto.Clone(r).(*routev1.RouteCalculation)
	copy.Context.ConfigurationVersionId = "b"
	if bodyHash(r) != bodyHash(copy) || r.Context.ConfigurationVersionId != "a" {
		t.Fatal("context was not excluded immutably")
	}
	copy.GetReady().Stages[0].Tasks[0].CandidateUserIds = []string{"a"}
	if bodyHash(r) == bodyHash(copy) {
		t.Fatal("lost candidate escaped oracle")
	}
}

func TestPublicationOracleDistinguishesChangedTaskAndCandidates(t *testing.T) {
	old := &routev1.RouteCalculation{Result: &routev1.RouteCalculation_Ready{Ready: &routev1.ReadyRoute{Stages: []*routev1.ApprovalStage{{Tasks: []*routev1.ApprovalTask{{Name: "Owners", CandidateUserIds: []string{"a", "b"}}}}}}}}
	published := proto.Clone(old).(*routev1.RouteCalculation)
	published.GetReady().Stages[0].Tasks[0].Name = publicationLabelPrefix + "Owners"
	if bodyHash(old) == bodyHash(published) || renamedHash(old) != bodyHash(published) {
		t.Fatal("oracle failed to distinguish published result")
	}
	published.GetReady().Stages[0].Tasks[0].CandidateUserIds = []string{"a"}
	if renamedHash(old) == bodyHash(published) {
		t.Fatal("publication oracle ignored changed candidates")
	}
	if old.GetReady().Stages[0].Tasks[0].Name != "Owners" {
		t.Fatal("reference mutated")
	}
}
