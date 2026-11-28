package routev1

import (
	"errors"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func validRequest() *AccessRequest {
	return &AccessRequest{RequesterId: "anna", ResourceId: "pg143", AccessTypeId: "modify_data"}
}

func validCalculation() *RouteCalculation {
	return &RouteCalculation{
		Context: &CalculationContext{
			ConfigurationVersionId: "catalog-v1", AvailabilityVersionId: "availability-v2",
			EvaluatedAt: timestamppb.New(time.Date(2026, 10, 4, 21, 30, 0, 0, time.UTC)),
			// Business dates need not be the UTC date (e.g. Europe/Moscow).
			AvailabilityDate: "2026-10-05",
		},
		Result: &RouteCalculation_Ready{Ready: &ReadyRoute{Stages: []*ApprovalStage{
			{Tasks: []*ApprovalTask{{
				TaskId: "owner", Name: "Владелец БД", ApprovalResourceId: "pg143",
				ApprovalMode: ApprovalMode_APPROVAL_MODE_ANY_ONE, CandidateUserIds: []string{"anna", "boris"},
			}}},
		}}},
	}
}

func assertField(t *testing.T, err error, field string) {
	t.Helper()
	var invalid *ValidationError
	if !errors.As(err, &invalid) || invalid.Field != field {
		t.Fatalf("want invalid field %s, got %v", field, err)
	}
}

func TestRequestPresenceSurvivesProtobuf(t *testing.T) {
	for _, test := range []struct {
		name    string
		days    *uint32
		invalid bool
	}{
		{"absent_is_not_zero", nil, false},
		{"explicit_zero_is_invalid", proto.Uint32(0), true},
		{"finite_term", proto.Uint32(45), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := validRequest()
			request.Details = &RequestDetails{DurationDays: test.days, Purpose: proto.String("audit")}
			encoded, err := proto.Marshal(request)
			if err != nil {
				t.Fatal(err)
			}
			var decoded AccessRequest
			if err := proto.Unmarshal(encoded, &decoded); err != nil {
				t.Fatal(err)
			}
			if (decoded.Details.DurationDays == nil) != (test.days == nil) {
				t.Fatal("lost field presence during serialization")
			}
			err = ValidateAccessRequest(&decoded)
			if test.invalid {
				assertField(t, err, "details.duration_days")
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRequestValidation(t *testing.T) {
	for _, test := range []struct {
		name, field string
		change      func(*AccessRequest)
	}{
		{"missing_recipient", "requester_id", func(r *AccessRequest) { r.RequesterId = "" }},
		{"missing_target", "resource_id", func(r *AccessRequest) { r.ResourceId = "" }},
		{"missing_access", "access_type_id", func(r *AccessRequest) { r.AccessTypeId = "" }},
		{"whitespace_id", "requester_id", func(r *AccessRequest) { r.RequesterId = " anna " }},
		{"empty_purpose", "details.purpose", func(r *AccessRequest) { r.Details = &RequestDetails{Purpose: proto.String("")} }},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := validRequest()
			test.change(r)
			assertField(t, ValidateAccessRequest(r), test.field)
		})
	}
	assertField(t, ValidateAccessRequest(nil), "request")
	if err := ValidateAccessRequest(validRequest()); err != nil {
		t.Fatal(err)
	}
}

func TestCalculationRejectsUnexecutablePlans(t *testing.T) {
	for _, test := range []struct {
		name, field string
		change      func(*RouteCalculation)
	}{
		{"no_context", "context", func(r *RouteCalculation) { r.Context = nil }},
		{"no_configuration", "context.configuration_version_id", func(r *RouteCalculation) { r.Context.ConfigurationVersionId = "" }},
		{"no_availability", "context.availability_version_id", func(r *RouteCalculation) { r.Context.AvailabilityVersionId = "" }},
		{"no_instant", "context.evaluated_at", func(r *RouteCalculation) { r.Context.EvaluatedAt = nil }},
		{"invalid_instant", "context.evaluated_at", func(r *RouteCalculation) { r.Context.EvaluatedAt.Nanos = 1_000_000_000 }},
		{"invalid_date", "context.availability_date", func(r *RouteCalculation) { r.Context.AvailabilityDate = "2026-02-30" }},
		{"no_result", "result", func(r *RouteCalculation) { r.Result = nil }},
		{"nil_ready_wrapper", "ready", func(r *RouteCalculation) { r.Result = (*RouteCalculation_Ready)(nil) }},
		{"nil_ready", "ready", func(r *RouteCalculation) { r.Result = &RouteCalculation_Ready{} }},
		{"empty_route", "ready.stages", func(r *RouteCalculation) { r.GetReady().Stages = nil }},
		{"empty_stage", "ready.stages[0].tasks", func(r *RouteCalculation) { r.GetReady().Stages[0].Tasks = nil }},
		{"nil_task", "ready.stages[0].tasks[0]", func(r *RouteCalculation) { r.GetReady().Stages[0].Tasks[0] = nil }},
		{"no_task_id", "ready.stages[0].tasks[0].task_id", func(r *RouteCalculation) { r.GetReady().Stages[0].Tasks[0].TaskId = "" }},
		{"no_title", "ready.stages[0].tasks[0].name", func(r *RouteCalculation) { r.GetReady().Stages[0].Tasks[0].Name = " " }},
		{"no_approval_resource", "ready.stages[0].tasks[0].approval_resource_id", func(r *RouteCalculation) { r.GetReady().Stages[0].Tasks[0].ApprovalResourceId = "" }},
		{"zero_mode", "ready.stages[0].tasks[0].approval_mode", func(r *RouteCalculation) { r.GetReady().Stages[0].Tasks[0].ApprovalMode = 0 }},
		{"unknown_mode", "ready.stages[0].tasks[0].approval_mode", func(r *RouteCalculation) { r.GetReady().Stages[0].Tasks[0].ApprovalMode = 99 }},
		{"no_candidates", "ready.stages[0].tasks[0].candidate_user_ids", func(r *RouteCalculation) { r.GetReady().Stages[0].Tasks[0].CandidateUserIds = nil }},
		{"empty_candidate", "ready.stages[0].tasks[0].candidate_user_ids[0]", func(r *RouteCalculation) { r.GetReady().Stages[0].Tasks[0].CandidateUserIds = []string{""} }},
		{"duplicate_candidate", "ready.stages[0].tasks[0].candidate_user_ids[1]", func(r *RouteCalculation) { r.GetReady().Stages[0].Tasks[0].CandidateUserIds = []string{"anna", "anna"} }},
		{"duplicate_task_across_stages", "ready.stages[1].tasks[0].task_id", func(r *RouteCalculation) {
			r.GetReady().Stages = append(r.GetReady().Stages, proto.Clone(r.GetReady().Stages[0]).(*ApprovalStage))
		}},
		{"no_reasons", "unresolved.reasons", func(r *RouteCalculation) { r.Result = &RouteCalculation_Unresolved{Unresolved: &UnresolvedRoute{}} }},
		{"nil_unresolved", "unresolved", func(r *RouteCalculation) { r.Result = &RouteCalculation_Unresolved{} }},
		{"nil_unresolved_wrapper", "unresolved", func(r *RouteCalculation) { r.Result = (*RouteCalculation_Unresolved)(nil) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := validCalculation()
			test.change(r)
			assertField(t, ValidateRouteCalculation(r), test.field)
		})
	}
	assertField(t, ValidateRouteCalculation(nil), "calculation")
}

func TestDistinctTasksKeepTheSamePersonAndResourceContext(t *testing.T) {
	r := validCalculation()
	// Anna is also the request recipient: self-approval is permitted. A separate
	// task for another resource remains separate even with the same candidate.
	r.GetReady().Stages[0].Tasks = append(r.GetReady().Stages[0].Tasks, &ApprovalTask{
		TaskId: "system-owner", Name: "Владелец использующей системы", ApprovalResourceId: "finance-system",
		ApprovalMode: ApprovalMode_APPROVAL_MODE_ALL, CandidateUserIds: []string{validRequest().RequesterId},
	})
	encoded, err := proto.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var decoded RouteCalculation
	if err := proto.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if err := ValidateRouteCalculation(&decoded); err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(r, &decoded) {
		t.Fatal("route changed after wire round trip")
	}
}

func TestAllOwnerReplacementCanBeExpressedAsParallelTasks(t *testing.T) {
	r := validCalculation()
	r.GetReady().Stages[0].Tasks = []*ApprovalTask{
		{TaskId: "owner-b", Name: "Владелец B", ApprovalResourceId: "pg143",
			ApprovalMode: ApprovalMode_APPROVAL_MODE_ALL, CandidateUserIds: []string{"B"}},
		{TaskId: "owner-a-substitutes", Name: "Замена владельца A", ApprovalResourceId: "pg143",
			ApprovalMode: ApprovalMode_APPROVAL_MODE_ANY_ONE, CandidateUserIds: []string{"X", "Y"}},
	}
	encoded, err := proto.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var decoded RouteCalculation
	if err := proto.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if err := ValidateRouteCalculation(&decoded); err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(r, &decoded) {
		t.Fatal("compound approval lost its tasks after wire round trip")
	}
}

func TestUnknownModeSurvivesWireButCannotBeExecuted(t *testing.T) {
	r := validCalculation()
	r.GetReady().Stages[0].Tasks[0].ApprovalMode = 99
	encoded, err := proto.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var decoded RouteCalculation
	if err := proto.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	assertField(t, ValidateRouteCalculation(&decoded), "ready.stages[0].tasks[0].approval_mode")
}

func TestUnresolvedContextAndForwardCompatibleReasons(t *testing.T) {
	r := validCalculation()
	r.Result = &RouteCalculation_Unresolved{Unresolved: &UnresolvedRoute{Reasons: []*UnresolvedReason{{
		Code: "FUTURE_REASON", Message: "Новая причина не означает успех", LayoutIds: []string{"base", "private"},
	}}}}
	if err := ValidateRouteCalculation(r); err != nil {
		t.Fatal(err)
	}
	if r.GetReady() != nil {
		t.Fatal("unresolved contains a route")
	}
	reason := r.GetUnresolved().Reasons[0]
	reason.LayoutIds = []string{"base", "base"}
	assertField(t, ValidateRouteCalculation(r), "unresolved.reasons[0].layout_ids[1]")
	reason.LayoutIds = nil
	reason.Message = ""
	assertField(t, ValidateRouteCalculation(r), "unresolved.reasons[0].message")
	reason.Message = "Ошибка"
	reason.Code = ""
	assertField(t, ValidateRouteCalculation(r), "unresolved.reasons[0].code")
}
