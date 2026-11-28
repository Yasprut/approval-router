// Package pbac evaluates fixed Rego against one pinned catalog version.
package pbac

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"approvalrouter/internal/cache"
	"approvalrouter/internal/catalog"
	"approvalrouter/internal/catalogpg"
	"github.com/open-policy-agent/opa/v1/ast"
	"github.com/open-policy-agent/opa/v1/rego"
)

var ErrInvalidPolicyRequest = errors.New("invalid PBAC request")
var ErrInvalidDecision = errors.New("invalid OPA PBAC decision")
var ErrInvalidConfiguration = errors.New("invalid PBAC catalog configuration")

//go:embed rego/policy.rego
var module embed.FS

type Request struct {
	ResourceID   string  `json:"resource_id"`
	Access       string  `json:"access"`
	DurationDays *uint32 `json:"duration_days"`
	Purpose      string  `json:"purpose"`
}

type FailedCondition struct {
	Index  int    `json:"index"`
	Kind   string `json:"kind"`
	Reason string `json:"reason"`
}

type LayoutCheck struct {
	LayoutID         string            `json:"layout_id"`
	FailedConditions []FailedCondition `json:"failed_conditions"`
}

type PolicyCheck struct {
	PolicyID         string            `json:"policy_id"`
	FailedConditions []FailedCondition `json:"failed_conditions"`
	ScopeReason      string            `json:"scope_reason,omitempty"`
}

type Requirement struct {
	ID                    string `json:"id"`
	PolicyID              string `json:"policy_id"`
	Position              string `json:"position"`
	Source                string `json:"source"`
	RoleID                string `json:"role_id"`
	Mode                  string `json:"mode"`
	ReplacementTemplateID string `json:"replacement_template_id"`
}

type Decision struct {
	VersionID        string        `json:"-"`
	LayoutStatus     string        `json:"layout_status"`
	MatchedLayoutIDs []string      `json:"matched_layout_ids"`
	SelectedLayoutID string        `json:"selected_layout_id"`
	MatchedPolicyIDs []string      `json:"matched_policy_ids"`
	ExcludedTaskIDs  []string      `json:"excluded_task_ids"`
	Requirements     []Requirement `json:"requirements"`
	UnplacedTaskIDs  []string      `json:"unplaced_task_ids"`
	LayoutChecks     []LayoutCheck `json:"layout_checks"`
	PolicyChecks     []PolicyCheck `json:"policy_checks"`
}

type Evaluator struct {
	query     rego.PreparedEvalQuery
	brief     rego.PreparedEvalQuery
	potential rego.PreparedEvalQuery
	research  rego.PreparedEvalQuery
	views     *cache.Cache[viewKey, preparedView]
}

// NewEvaluator compiles the technical rule vocabulary once. Business rules
// remain data in each catalog snapshot, not generated or mutable Rego modules.
func NewEvaluator(ctx context.Context) (*Evaluator, error) {
	source, err := module.ReadFile("rego/policy.rego")
	if err != nil {
		return nil, err
	}
	query, err := rego.New(rego.Query("data.approval.router.decision"),
		rego.Module("policy.rego", string(source))).PrepareForEval(ctx)
	if err != nil {
		return nil, fmt.Errorf("compile PBAC module: %w", err)
	}
	brief, err := rego.New(rego.Query("data.approval.router.core_decision"),
		rego.Module("policy.rego", string(source))).PrepareForEval(ctx)
	if err != nil {
		return nil, fmt.Errorf("compile brief PBAC query: %w", err)
	}
	potential, err := rego.New(rego.Query("data.approval.router.potential_policy_ids"), rego.Module("policy.rego", string(source))).PrepareForEval(ctx)
	if err != nil {
		return nil, err
	}
	research, err := rego.New(rego.Query("data.approval.router.matched_policy_ids"), rego.Module("policy.rego", string(source))).PrepareForEval(ctx)
	if err != nil {
		return nil, err
	}
	return &Evaluator{query: query, brief: brief, potential: potential, research: research, views: cache.New[viewKey, preparedView](256, 32<<20)}, nil
}

// Evaluate does not build a route or find approvers. It evaluates policy
// conditions and task requirements for one immutable catalog version.
func (evaluator *Evaluator) Evaluate(ctx context.Context, version catalogpg.Version, request Request) (Decision, error) {
	if evaluator == nil {
		return Decision{}, ErrInvalidPolicyRequest
	}
	if version.ID == "" || request.ResourceID == "" || request.Access == "" ||
		(request.DurationDays != nil && *request.DurationDays <= 0) {
		return Decision{}, ErrInvalidPolicyRequest
	}
	hash := sha256.Sum256(version.SnapshotJSON)
	if hex.EncodeToString(hash[:]) != version.SnapshotSHA256 {
		return Decision{}, fmt.Errorf("catalog snapshot %q hash mismatch: %w", version.ID, ErrInvalidConfiguration)
	}
	graph, err := catalog.ParseGraph(version.SnapshotJSON)
	if err != nil {
		return Decision{}, fmt.Errorf("%w: catalog snapshot %q: %v", ErrInvalidConfiguration, version.ID, err)
	}
	return evaluator.EvaluateGraph(ctx, version.ID, graph, request)
}

type viewKey struct {
	fingerprint string
	resource    string
	access      string
}
type preparedView struct {
	view  catalog.PolicyView
	input ast.Value
}

// EvaluateGraph reuses only immutable policy facts. Request fields, decisions
// and diagnostics are evaluated afresh; no route or availability is cached.
func (evaluator *Evaluator) EvaluateGraph(ctx context.Context, versionID string, graph *catalog.Catalog, request Request) (Decision, error) {
	return evaluator.evaluateGraph(ctx, versionID, graph, request, true)
}

// EvaluateGraphBrief uses the same decision rules without operator diagnostics.
func (evaluator *Evaluator) EvaluateGraphBrief(ctx context.Context, versionID string, graph *catalog.Catalog, request Request) (Decision, error) {
	return evaluator.evaluateGraph(ctx, versionID, graph, request, false)
}

func (evaluator *Evaluator) prepareView(ctx context.Context, graph *catalog.Catalog, resourceID, accessID string) (preparedView, error) {
	return evaluator.views.Get(ctx, viewKey{graph.Fingerprint(), resourceID, accessID}, func(ctx context.Context) (preparedView, int64, error) {
		var view catalog.PolicyView
		var err error
		if accessID == "" {
			view, err = graph.PolicyView(resourceID)
		} else {
			view, err = graph.CandidatePolicyView(resourceID, accessID)
		}
		if err != nil {
			return preparedView{}, 0, err
		}
		body, err := json.Marshal(view)
		if err != nil {
			return preparedView{}, 0, err
		}
		var value any
		decoder := json.NewDecoder(bytes.NewReader(body))
		decoder.UseNumber()
		if err := decoder.Decode(&value); err != nil {
			return preparedView{}, 0, err
		}
		input, err := ast.InterfaceToValue(value)
		return preparedView{view, input}, int64(len(body)) * 16, err
	})
}

// WarmGraph primes the bounded input cache, without evaluating dummy requests.
// At most 128 resource/access pairs leave entry capacity for the active version
// and the full UI views. The weight bound can still evict entries earlier.
func (evaluator *Evaluator) WarmGraph(ctx context.Context, graph *catalog.Catalog) error {
	warmed := 0
	for _, resourceID := range graph.RequestableResourceIDs() {
		accessIDs, err := graph.RequestableAccessTypes(resourceID)
		if err != nil {
			return err
		}
		for _, accessID := range accessIDs {
			if err := ctx.Err(); err != nil {
				return err
			}
			if warmed == 128 {
				return nil
			}
			if _, err := evaluator.prepareView(ctx, graph, resourceID, accessID); err != nil {
				return err
			}
			warmed++
		}
	}
	return nil
}

func (evaluator *Evaluator) evaluateGraph(ctx context.Context, versionID string, graph *catalog.Catalog, request Request, explained bool) (Decision, error) {
	if evaluator == nil || graph == nil || versionID == "" || request.ResourceID == "" || request.Access == "" || (request.DurationDays != nil && *request.DurationDays == 0) {
		return Decision{}, ErrInvalidPolicyRequest
	}
	if err := graph.CheckRequestedAccess(request.ResourceID, request.Access); err != nil {
		return Decision{}, err
	}
	accessID := request.Access
	if explained {
		accessID = ""
	} // UI retains diagnostics for every policy.
	prepared, err := evaluator.prepareView(ctx, graph, request.ResourceID, accessID)
	if err != nil {
		return Decision{}, err
	}
	requestJSON, err := json.Marshal(request)
	if err != nil {
		return Decision{}, err
	}
	var requestValue any
	decoder := json.NewDecoder(bytes.NewReader(requestJSON))
	decoder.UseNumber()
	if err := decoder.Decode(&requestValue); err != nil {
		return Decision{}, err
	}
	requestInput, err := ast.InterfaceToValue(requestValue)
	if err != nil {
		return Decision{}, err
	}
	input := ast.NewObject([2]*ast.Term{ast.StringTerm("view"), ast.NewTerm(prepared.input)}, [2]*ast.Term{ast.StringTerm("request"), ast.NewTerm(requestInput)})
	query := evaluator.brief
	if explained {
		query = evaluator.query
	}
	results, err := query.Eval(ctx, rego.EvalParsedInput(input))
	if err != nil {
		return Decision{}, fmt.Errorf("evaluate PBAC module: %w", err)
	}
	if len(results) != 1 || len(results[0].Expressions) != 1 {
		return Decision{}, ErrInvalidDecision
	}
	encoded, err := json.Marshal(results[0].Expressions[0].Value)
	if err != nil {
		return Decision{}, err
	}
	var decision Decision
	if err := json.Unmarshal(encoded, &decision); err != nil {
		return Decision{}, fmt.Errorf("decode PBAC decision: %w", ErrInvalidDecision)
	}
	if err := validateDecision(decision, prepared.view); err != nil {
		return Decision{}, err
	}
	decision.VersionID = versionID
	return decision, nil
}

func validateDecision(decision Decision, view catalog.PolicyView) error {
	if decision.LayoutStatus != "selected" && decision.LayoutStatus != "no_layout" && decision.LayoutStatus != "ambiguous" {
		return ErrInvalidDecision
	}
	if (decision.LayoutStatus == "selected") != (decision.SelectedLayoutID != "") {
		return ErrInvalidDecision
	}
	knownLayouts := make(map[string]bool, len(view.Layouts))
	for _, layout := range view.Layouts {
		knownLayouts[layout.ID] = true
	}
	if decision.SelectedLayoutID != "" && !knownLayouts[decision.SelectedLayoutID] {
		return ErrInvalidDecision
	}
	knownPolicies := make(map[string]bool, len(view.Policies))
	knownTasks := make(map[string]bool)
	for _, policy := range view.Policies {
		knownPolicies[policy.ID] = true
		for _, task := range policy.Tasks {
			knownTasks[task.ID] = true
		}
	}
	for _, id := range decision.MatchedLayoutIDs {
		if !knownLayouts[id] {
			return ErrInvalidDecision
		}
	}
	for _, id := range decision.MatchedPolicyIDs {
		if !knownPolicies[id] {
			return ErrInvalidDecision
		}
	}
	for _, task := range decision.Requirements {
		if !knownPolicies[task.PolicyID] || !knownTasks[task.ID] {
			return ErrInvalidDecision
		}
	}
	for _, id := range decision.ExcludedTaskIDs {
		if !knownTasks[id] {
			return ErrInvalidDecision
		}
	}
	return nil
}

// PotentialPolicyIDs does not resolve approvers or decide publication. It uses
// the fixed Rego static predicates while exposing request dependencies to UI.
func (evaluator *Evaluator) PotentialPolicyIDs(ctx context.Context, graph *catalog.Catalog, resource, access string) ([]string, error) {
	view, err := graph.PolicyView(resource)
	if err != nil {
		return nil, err
	}
	return evaluator.potentialView(ctx, view, Request{ResourceID: resource, Access: access})
}

// ResearchPolicies evaluates validated conditions with the same Rego predicates
// while ignoring unfinished actions. It cannot build or approve a route.
func (evaluator *Evaluator) ResearchPolicies(ctx context.Context, graph *catalog.Catalog, items []catalog.Policy, request Request, potential bool) ([]string, error) {
	view, err := graph.PolicyView(request.ResourceID)
	if err != nil {
		return nil, err
	}
	view.Policies = items
	view.Layouts = nil
	if potential {
		return evaluator.potentialView(ctx, view, request)
	}
	return evaluator.researchView(ctx, view, request, evaluator.research)
}

func (evaluator *Evaluator) potentialView(ctx context.Context, view catalog.PolicyView, request Request) ([]string, error) {
	return evaluator.researchView(ctx, view, request, evaluator.potential)
}

func (evaluator *Evaluator) researchView(ctx context.Context, view catalog.PolicyView, request Request, query rego.PreparedEvalQuery) ([]string, error) {
	body, err := json.Marshal(map[string]any{"view": view, "request": request})
	if err != nil {
		return nil, err
	}
	var input any
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	if err = d.Decode(&input); err != nil {
		return nil, err
	}
	value, err := ast.InterfaceToValue(input)
	if err != nil {
		return nil, err
	}
	results, err := query.Eval(ctx, rego.EvalParsedInput(value))
	if err != nil {
		return nil, err
	}
	if len(results) != 1 || len(results[0].Expressions) != 1 {
		return nil, ErrInvalidDecision
	}
	b, err := json.Marshal(results[0].Expressions[0].Value)
	if err != nil {
		return nil, err
	}
	var ids []string
	err = json.Unmarshal(b, &ids)
	return ids, err
}
