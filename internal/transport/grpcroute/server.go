package grpcroute

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"

	routev1 "approvalrouter/api/route/v1"
	"approvalrouter/internal/catalog"
	"approvalrouter/internal/catalogpg"
	"approvalrouter/internal/operation"
	"approvalrouter/internal/pbac"
	"approvalrouter/internal/rebac/openfga"
	"approvalrouter/internal/route"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type Calculator interface {
	Calculate(context.Context, route.Request) (route.Result, error)
}

type Server struct {
	routev1.UnimplementedRouteServiceServer
	Calculator Calculator
}

func (s Server) CalculateRoute(ctx context.Context, input *routev1.AccessRequest) (*routev1.RouteCalculation, error) {
	if err := routev1.ValidateAccessRequest(input); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	if s.Calculator == nil {
		return nil, status.Error(codes.Internal, "route calculator is not configured")
	}
	request := route.Request{RequesterID: input.RequesterId, ResourceID: input.ResourceId, AccessTypeID: input.AccessTypeId}
	if input.Details != nil {
		request.DurationDays = input.Details.DurationDays
		if input.Details.Purpose != nil {
			request.Purpose = *input.Details.Purpose
		}
	}
	result, err := s.Calculator.Calculate(ctx, request)
	if err != nil {
		return nil, mapError(err)
	}
	output := &routev1.RouteCalculation{Context: &routev1.CalculationContext{
		ConfigurationVersionId: result.Context.ConfigurationVersionID,
		AvailabilityVersionId:  result.Context.AvailabilityVersionID,
		EvaluatedAt:            timestamppb.New(result.Context.EvaluatedAt),
		AvailabilityDate:       string(result.Context.AvailabilityDate),
	}}
	if result.IsReady() {
		ready := &routev1.ReadyRoute{}
		for _, stage := range result.Ready {
			item := &routev1.ApprovalStage{}
			for _, task := range stage.Tasks {
				mode := routev1.ApprovalMode_APPROVAL_MODE_UNSPECIFIED
				switch task.Mode {
				case "any_one":
					mode = routev1.ApprovalMode_APPROVAL_MODE_ANY_ONE
				case "all":
					mode = routev1.ApprovalMode_APPROVAL_MODE_ALL
				default:
					return nil, status.Error(codes.Internal, "calculator returned an unknown approval mode")
				}
				item.Tasks = append(item.Tasks, &routev1.ApprovalTask{TaskId: task.ID, Name: task.Name,
					ApprovalResourceId: task.ApprovalResourceID, ApprovalMode: mode, CandidateUserIds: task.CandidateUserIDs})
			}
			ready.Stages = append(ready.Stages, item)
		}
		output.Result = &routev1.RouteCalculation_Ready{Ready: ready}
	} else {
		unresolved := &routev1.UnresolvedRoute{}
		for _, reason := range result.Reasons {
			unresolved.Reasons = append(unresolved.Reasons, &routev1.UnresolvedReason{Code: reason.Code, Message: reason.Message,
				ResourceId: reason.ResourceID, RoleId: reason.RoleID, PolicyId: reason.PolicyID,
				PositionId: reason.PositionID, LayoutIds: reason.LayoutIDs})
		}
		output.Result = &routev1.RouteCalculation_Unresolved{Unresolved: unresolved}
	}
	if err := routev1.ValidateRouteCalculation(output); err != nil {
		return nil, status.Error(codes.Internal, fmt.Sprintf("calculator returned an invalid route: %v", err))
	}
	if proto.Size(output) > 2<<20 {
		return nil, mapError(route.ErrCalculationLimit)
	}
	return output, nil
}

func mapError(err error) error {
	var postgresError *pgconn.PgError
	var scanError pgx.ScanArgError
	var networkError net.Error
	var connectionError *pgconn.ConnectError
	switch {
	case errors.Is(err, route.ErrCalculationLimit):
		return status.Error(codes.ResourceExhausted, err.Error())
	case errors.Is(err, context.DeadlineExceeded):
		return status.Error(codes.DeadlineExceeded, err.Error())
	case errors.Is(err, context.Canceled):
		return status.Error(codes.Canceled, err.Error())
	case errors.Is(err, operation.ErrOverloaded):
		return status.Error(codes.ResourceExhausted, err.Error())
	case errors.Is(err, operation.ErrStopping):
		return status.Error(codes.Unavailable, err.Error())
	case errors.Is(err, route.ErrInvalidRequest), errors.Is(err, pbac.ErrInvalidPolicyRequest):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, route.ErrUnknownRequester), errors.Is(err, catalog.ErrUnknownResource):
		return status.Error(codes.NotFound, err.Error())
	case errors.Is(err, catalogpg.ErrNoActiveVersion), errors.Is(err, catalog.ErrResourceNotRequestable), errors.Is(err, catalog.ErrAccessTypeUnavailable):
		return status.Error(codes.FailedPrecondition, err.Error())
	case errors.Is(err, openfga.ErrInvalidPinnedGraph), errors.Is(err, openfga.ErrProjectionMismatch), errors.Is(err, pbac.ErrInvalidDecision), errors.Is(err, pbac.ErrInvalidConfiguration), errors.Is(err, catalogpg.ErrInvalidSnapshot), errors.Is(err, openfga.ErrInvalidResponse), errors.As(err, &scanError):
		return status.Error(codes.Internal, err.Error())
	case errors.As(err, &postgresError):
		// SQL syntax/schema/data failures do not recover by retrying the request.
		if len(postgresError.Code) >= 2 && (postgresError.Code[:2] == "08" || postgresError.Code[:2] == "53" || postgresError.Code[:2] == "57") {
			return status.Error(codes.Unavailable, err.Error())
		}
		return status.Error(codes.Internal, err.Error())
	case errors.Is(err, openfga.ErrUnavailable), errors.As(err, &networkError), errors.As(err, &connectionError), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return status.Error(codes.Unavailable, err.Error())
	default:
		return status.Error(codes.Internal, err.Error())
	}
}
