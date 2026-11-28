package routev1

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// ValidationError identifies a malformed API field. A server maps request
// errors to INVALID_ARGUMENT; an invalid calculation is an internal error.
// Catalog existence, policy evaluation and candidate completeness are separate
// domain checks: a structurally valid message alone does not prove readiness.
type ValidationError struct {
	Field   string
	Problem string
}

func (e *ValidationError) Error() string { return e.Field + ": " + e.Problem }

func invalid(field, problem string) error {
	return &ValidationError{Field: field, Problem: problem}
}

func requiredID(field, value string) error {
	if value == "" || !utf8.ValidString(value) || strings.TrimSpace(value) != value {
		return invalid(field, "must be a nonempty UTF-8 ID without surrounding whitespace")
	}
	return nil
}

func requiredText(field, value string) error {
	if strings.TrimSpace(value) == "" || !utf8.ValidString(value) {
		return invalid(field, "must contain nonempty UTF-8 text")
	}
	return nil
}

// ValidateAccessRequest checks transport-level invariants without changing the
// request. Missing details and missing individual values are allowed; a missing
// duration never means unlimited access. IDs are opaque and case-sensitive.
func ValidateAccessRequest(request *AccessRequest) error {
	if request == nil {
		return invalid("request", "is required")
	}
	for _, field := range []struct{ name, value string }{
		{"requester_id", request.RequesterId},
		{"resource_id", request.ResourceId},
		{"access_type_id", request.AccessTypeId},
	} {
		if err := requiredID(field.name, field.value); err != nil {
			return err
		}
	}
	if details := request.Details; details != nil {
		if details.DurationDays != nil && *details.DurationDays == 0 {
			return invalid("details.duration_days", "must be greater than zero when supplied")
		}
		if details.Purpose != nil {
			return requiredID("details.purpose", *details.Purpose)
		}
	}
	return nil
}

// ValidateRouteCalculation checks the response before it is returned or executed.
// It deliberately accepts new reason codes: an unfamiliar reason is still an
// unresolved result. Unknown approval modes cannot safely be executed.
func ValidateRouteCalculation(calculation *RouteCalculation) error {
	if calculation == nil {
		return invalid("calculation", "is required")
	}
	if err := validateContext(calculation.Context); err != nil {
		return err
	}
	switch result := calculation.Result.(type) {
	case *RouteCalculation_Ready:
		if result == nil || result.Ready == nil {
			return invalid("ready", "is required")
		}
		return validateReady(result.Ready)
	case *RouteCalculation_Unresolved:
		if result == nil || result.Unresolved == nil {
			return invalid("unresolved", "is required")
		}
		return validateUnresolved(result.Unresolved)
	default:
		return invalid("result", "exactly one known result must be set")
	}
}

func validateContext(context *CalculationContext) error {
	if context == nil {
		return invalid("context", "is required")
	}
	if err := requiredID("context.configuration_version_id", context.ConfigurationVersionId); err != nil {
		return err
	}
	if err := requiredID("context.availability_version_id", context.AvailabilityVersionId); err != nil {
		return err
	}
	if err := context.EvaluatedAt.CheckValid(); err != nil {
		return invalid("context.evaluated_at", "must be a valid timestamp: "+err.Error())
	}
	date, err := time.Parse(time.DateOnly, context.AvailabilityDate)
	if err != nil || date.Year() < 1 || date.Format(time.DateOnly) != context.AvailabilityDate {
		return invalid("context.availability_date", "must be a valid YYYY-MM-DD date, year 0001..9999")
	}
	return nil
}

func validateReady(route *ReadyRoute) error {
	if len(route.Stages) == 0 {
		return invalid("ready.stages", "must not be empty")
	}
	taskIDs := make(map[string]bool)
	for stageIndex, stage := range route.Stages {
		stagePath := fmt.Sprintf("ready.stages[%d]", stageIndex)
		if stage == nil || len(stage.Tasks) == 0 {
			return invalid(stagePath+".tasks", "must not be empty")
		}
		for taskIndex, task := range stage.Tasks {
			path := fmt.Sprintf("%s.tasks[%d]", stagePath, taskIndex)
			if err := validateTask(path, task); err != nil {
				return err
			}
			if taskIDs[task.TaskId] {
				return invalid(path+".task_id", "must be unique across this route")
			}
			taskIDs[task.TaskId] = true
		}
	}
	return nil
}

func validateTask(path string, task *ApprovalTask) error {
	if task == nil {
		return invalid(path, "is required")
	}
	if err := requiredID(path+".task_id", task.TaskId); err != nil {
		return err
	}
	if err := requiredText(path+".name", task.Name); err != nil {
		return err
	}
	if err := requiredID(path+".approval_resource_id", task.ApprovalResourceId); err != nil {
		return err
	}
	if task.ApprovalMode != ApprovalMode_APPROVAL_MODE_ANY_ONE && task.ApprovalMode != ApprovalMode_APPROVAL_MODE_ALL {
		return invalid(path+".approval_mode", "must be ANY_ONE or ALL")
	}
	if len(task.CandidateUserIds) == 0 {
		return invalid(path+".candidate_user_ids", "must not be empty")
	}
	return uniqueIDs(path+".candidate_user_ids", task.CandidateUserIds)
}

var reasonCodePattern = regexp.MustCompile(`^[A-Z][A-Z0-9]*(?:_[A-Z0-9]+)*$`)

func validateUnresolved(route *UnresolvedRoute) error {
	if len(route.Reasons) == 0 {
		return invalid("unresolved.reasons", "must not be empty")
	}
	for index, reason := range route.Reasons {
		path := fmt.Sprintf("unresolved.reasons[%d]", index)
		if reason == nil {
			return invalid(path, "is required")
		}
		if !reasonCodePattern.MatchString(reason.Code) {
			return invalid(path+".code", "must be a nonempty UPPER_SNAKE_CASE code")
		}
		if err := requiredText(path+".message", reason.Message); err != nil {
			return err
		}
		for _, field := range []struct{ name, value string }{
			{"resource_id", reason.ResourceId}, {"role_id", reason.RoleId},
			{"policy_id", reason.PolicyId}, {"position_id", reason.PositionId},
		} {
			if field.value != "" {
				if err := requiredID(path+"."+field.name, field.value); err != nil {
					return err
				}
			}
		}
		if err := uniqueIDs(path+".layout_ids", reason.LayoutIds); err != nil {
			return err
		}
	}
	return nil
}

func uniqueIDs(path string, ids []string) error {
	seen := make(map[string]bool, len(ids))
	for index, id := range ids {
		field := fmt.Sprintf("%s[%d]", path, index)
		if err := requiredID(field, id); err != nil {
			return err
		}
		if seen[id] {
			return invalid(field, "duplicate ID")
		}
		seen[id] = true
	}
	return nil
}
