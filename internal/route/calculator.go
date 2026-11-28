// Package route assembles a complete approval route from one pinned catalog
// and one pinned availability revision. It never returns partial stages.
package route

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"approvalrouter/internal/availability"
	"approvalrouter/internal/catalog"
	"approvalrouter/internal/catalogpg"
	"approvalrouter/internal/pbac"
	"approvalrouter/internal/rebac/openfga"
)

var ErrInvalidRequest = errors.New("invalid route request")
var ErrUnknownRequester = errors.New("requester does not exist in catalog")

type Request struct {
	RequesterID  string  `json:"requester_id"`
	ResourceID   string  `json:"resource_id"`
	AccessTypeID string  `json:"access_type_id"`
	DurationDays *uint32 `json:"duration_days,omitempty"`
	Purpose      string  `json:"purpose,omitempty"`
}

type Context struct {
	ConfigurationVersionID string
	AvailabilityVersionID  string
	EvaluatedAt            time.Time
	AvailabilityDate       availability.Date
}

type Task struct {
	PolicyTaskID       string `json:"PolicyTaskID,omitempty"`
	ReplacementFor     string `json:"ReplacementFor,omitempty"`
	ID                 string
	Name               string
	ApprovalResourceID string
	Mode               string
	CandidateUserIDs   []string
	Evidence           []CandidateEvidence
	PolicyID           string
}

type EvidenceStep struct {
	Kind string // assignment, membership or replacement
	ID   string
}

// Every path contains typed stable catalog IDs: an assignment, optionally a
// group membership, then any replacement links. Multiple paths are retained.
type CandidateEvidence struct {
	UserID string
	Paths  [][]EvidenceStep
}

type Stage struct{ Tasks []Task }

type Reason struct {
	Code       string
	Message    string
	ResourceID string
	RoleID     string
	PolicyID   string
	PositionID string
	LayoutIDs  []string
}

type Result struct {
	Context          Context
	SelectedLayoutID string
	Ready            []Stage
	Reasons          []Reason
}

func (r Result) IsReady() bool { return len(r.Ready) > 0 && len(r.Reasons) == 0 }

type Relations = openfga.Relations

type Calculator struct {
	PBAC      *pbac.Evaluator
	Relations Relations
	Graphs    *openfga.GraphCache
	Limits    WorkLimits
	budget    *workBudget
	trace     *SearchTrace
	traceTask TraceEvent
}

// CalculatePinned is also used by draft preview and eventual publication
// checks. Callers provide the exact catalog version and availability snapshot.
func (c Calculator) CalculatePinned(ctx context.Context, version catalogpg.Version, absences availability.Snapshot, request Request, at time.Time, zone *time.Location) (Result, error) {
	result, err := c.calculatePinned(ctx, version, absences, request, at, zone, nil, nil)
	if err != nil {
		return Result{}, err
	}
	return c.checkResult(result)
}

// CalculateSnapshot uses the verified immutable catalog boundary. Raw Version
// callers retain the validating path in CalculatePinned.
func (c Calculator) CalculateSnapshot(ctx context.Context, snapshot catalogpg.Snapshot, absences availability.Snapshot, request Request, at time.Time, zone *time.Location) (Result, error) {
	result, err := c.calculatePinned(ctx, snapshot.Metadata(), absences, request, at, zone, nil, &snapshot)
	if err != nil {
		return Result{}, err
	}
	return c.checkResult(result)
}

// CalculatePinnedExplained exposes the decision from the same evaluation to the
// operator UI. Diagnostics are separate from Result and the working gRPC reply.
func (c Calculator) CalculatePinnedExplained(ctx context.Context, version catalogpg.Version, absences availability.Snapshot, request Request, at time.Time, zone *time.Location) (Result, pbac.Decision, error) {
	var decision pbac.Decision
	result, err := c.calculatePinned(ctx, version, absences, request, at, zone, &decision, nil)
	if err != nil {
		return Result{}, pbac.Decision{}, err
	}
	result, err = c.checkResult(result)
	if err != nil {
		return Result{}, pbac.Decision{}, err
	}
	return result, decision, nil
}

func (c Calculator) calculatePinned(ctx context.Context, version catalogpg.Version, absences availability.Snapshot, request Request, at time.Time, zone *time.Location, explanation *pbac.Decision, snapshot *catalogpg.Snapshot) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if c.PBAC == nil || c.Relations == nil || zone == nil || request.RequesterID == "" || request.ResourceID == "" || request.AccessTypeID == "" || at.IsZero() {
		return Result{}, ErrInvalidRequest
	}
	var budgetErr error
	c.budget, budgetErr = newWorkBudget(c.Limits)
	if budgetErr != nil {
		return Result{}, budgetErr
	}
	on := availability.Date(at.In(zone).Format(time.DateOnly))
	result := Result{Context: Context{ConfigurationVersionID: version.ID,
		AvailabilityVersionID: fmt.Sprintf("%d", absences.Revision()), EvaluatedAt: at, AvailabilityDate: on}}
	var pinned *openfga.PinnedGraph
	var err error
	if snapshot != nil && c.Graphs != nil {
		pinned, err = c.Graphs.PinSnapshot(ctx, *snapshot)
	} else if snapshot != nil {
		pinned, err = openfga.NewPinnedGraph(snapshot.Version())
	} else if c.Graphs != nil {
		pinned, err = c.Graphs.Pin(ctx, version)
	} else {
		pinned, err = openfga.NewPinnedGraph(version)
	}
	if err != nil {
		return Result{}, err
	}
	graph := pinned.Catalog()
	if !graph.HasPerson(request.RequesterID) {
		return Result{}, ErrUnknownRequester
	}
	evaluate := c.PBAC.EvaluateGraphBrief
	if explanation != nil {
		evaluate = c.PBAC.EvaluateGraph
	}
	var pbacStarted time.Time
	if c.trace != nil {
		pbacStarted = time.Now()
	}
	decision, err := evaluate(ctx, version.ID, graph, pbac.Request{ResourceID: request.ResourceID, Access: request.AccessTypeID,
		DurationDays: request.DurationDays, Purpose: request.Purpose})
	if err != nil {
		return Result{}, err
	}
	if c.trace != nil {
		c.trace.PBACMicros = time.Since(pbacStarted).Microseconds()
	}
	result.SelectedLayoutID = decision.SelectedLayoutID
	if explanation != nil {
		*explanation = decision
	}
	switch decision.LayoutStatus {
	case "no_layout":
		result.Reasons = []Reason{{Code: "NO_MATCHING_LAYOUT", Message: "Нет подходящего ряда маршрута", ResourceID: request.ResourceID}}
		return result, nil
	case "ambiguous":
		result.Reasons = []Reason{{Code: "AMBIGUOUS_LAYOUT", Message: "Подходят несколько рядов без однозначной замены", LayoutIDs: decision.MatchedLayoutIDs}}
		return result, nil
	}
	if len(decision.MatchedPolicyIDs) == 0 || len(decision.Requirements) == 0 {
		result.Reasons = []Reason{{Code: "NO_MATCHING_POLICY", Message: "Нет обязательных задач согласования", ResourceID: request.ResourceID}}
		return result, nil
	}
	if len(decision.UnplacedTaskIDs) > 0 {
		for _, id := range decision.UnplacedTaskIDs {
			result.Reasons = append(result.Reasons, Reason{Code: "REQUIRED_POSITION_MISSING", Message: "В выбранном ряду нет позиции для задачи " + id})
		}
		return result, nil
	}
	if source, ok := c.Relations.(interface {
		PinRelations(context.Context, *openfga.PinnedGraph) (openfga.Relations, error)
	}); ok {
		c.Relations, err = source.PinRelations(ctx, pinned)
		if err != nil {
			return Result{}, err
		}
	}
	c.Relations = newMemoRelations(c.Relations, pinned)
	if c.trace != nil {
		c.Relations = tracedRelations{c.Relations, c.trace}
	}
	_, ok := graph.Layout(decision.SelectedLayoutID)
	if !ok {
		return Result{}, pbac.ErrInvalidDecision
	}

	requirements := map[string][]pbac.Requirement{}
	for _, requirement := range decision.Requirements {
		requirements[requirement.Position] = append(requirements[requirement.Position], requirement)
	}
	var stages []Stage
	for _, position := range graph.RoutePositions(decision.SelectedLayoutID) {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		items := requirements[position.ID]
		if len(items) == 0 {
			continue
		}
		resources := []string{request.ResourceID}
		if position.Kind == "reverse_uses_sequence" {
			resources, err = c.Relations.UsingResources(ctx, pinned, request.ResourceID)
			if errors.Is(err, catalog.ErrUsingResourceOrderUndefined) {
				result.Reasons = append(result.Reasons, Reason{Code: "USING_RESOURCE_ORDER_UNDEFINED", Message: "Не задан полный порядок использующих систем", ResourceID: request.ResourceID, PositionID: position.ID})
				continue
			}
			if err != nil {
				return Result{}, err
			}
			if len(resources) == 0 {
				result.Reasons = append(result.Reasons, Reason{Code: "APPROVER_NOT_ASSIGNED", Message: "Нет систем, использующих ресурс", ResourceID: request.ResourceID, PositionID: position.ID})
				continue
			}
		}
		for _, resourceID := range resources {
			stage := Stage{}
			for _, item := range items {
				if err := ctx.Err(); err != nil {
					return Result{}, err
				}
				tasks, reason, err := c.resolveTask(ctx, pinned, graph, absences, on, item, resourceID, graph.PolicyName(item.PolicyID))
				if err != nil {
					return Result{}, err
				}
				if reason != nil {
					result.Reasons = append(result.Reasons, *reason)
					continue
				}
				stage.Tasks = append(stage.Tasks, tasks...)
			}
			if len(stage.Tasks) > 0 {
				stages = append(stages, stage)
			}
		}
	}
	if len(result.Reasons) > 0 {
		return result, nil
	}
	if len(stages) == 0 {
		result.Reasons = []Reason{{Code: "NO_MATCHING_POLICY", Message: "Не найдено задач для маршрута"}}
		return result, nil
	}
	result.Ready = stages
	return result, nil
}

func (c Calculator) resolveTask(ctx context.Context, pinned *openfga.PinnedGraph, graph *catalog.Catalog, absences availability.Snapshot, on availability.Date, item pbac.Requirement, resourceID, name string) ([]Task, *Reason, error) {
	if c.trace != nil {
		c.traceTask = TraceEvent{PolicyTaskID: item.ID, PolicyID: item.PolicyID, ResourceID: resourceID}
	}
	candidates, err := c.Relations.Candidates(ctx, pinned, resourceID, item.RoleID)
	if err != nil {
		return nil, nil, err
	}
	reason := &Reason{Code: "APPROVER_NOT_ASSIGNED", Message: "Для обязательной роли не назначены люди", ResourceID: resourceID, RoleID: item.RoleID, PolicyID: item.PolicyID, PositionID: item.Position}
	if len(candidates) == 0 {
		c.record("no_candidates", "", "", "")
		return nil, reason, nil
	}
	if len(candidates) > c.budget.limits.Candidates {
		return nil, nil, ErrCalculationLimit
	}
	candidates = uniqueSorted(candidates)
	var available, absent []string
	for _, personID := range candidates {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if len(assignmentPaths(graph, resourceID, item.RoleID, personID)) == 0 {
			return nil, nil, openfga.ErrProjectionMismatch
		}
		missing, err := absences.IsAbsent(personID, on)
		if err != nil {
			return nil, nil, err
		}
		if missing {
			c.record("original_absent", personID, "", "")
			absent = append(absent, personID)
		} else {
			c.record("original_available", personID, "", "")
			available = append(available, personID)
		}
	}
	makeTask := func(id, mode string, paths map[string][][]EvidenceStep) (Task, error) {
		ids := make([]string, 0, len(paths))
		for id := range paths {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		task := Task{ID: id, Name: name, ApprovalResourceID: resourceID, Mode: mode, CandidateUserIDs: ids, PolicyID: item.PolicyID, PolicyTaskID: item.ID}
		for _, id := range ids {
			task.Evidence = append(task.Evidence, CandidateEvidence{UserID: id, Paths: paths[id]})
		}
		if err := c.budget.task(task); err != nil {
			return Task{}, err
		}
		return task, nil
	}
	if item.Mode == "any_one" {
		paths := map[string][][]EvidenceStep{}
		for _, personID := range available {
			paths[personID] = assignmentPaths(graph, resourceID, item.RoleID, personID)
		}
		// An available original candidate already satisfies the task. The
		// confirmed MVP rule does not add substitutes alongside that candidate.
		if len(available) > 0 {
			c.record("any_replacements_skipped", "", "", "")
		}
		if len(available) == 0 {
			for _, personID := range absent {
				subs, err := c.findSubstitutes(ctx, pinned, graph, absences, on, item.ReplacementTemplateID, personID, map[string]bool{})
				if err != nil {
					return nil, nil, err
				}
				if err := c.addPrefixedPaths(paths, assignmentPaths(graph, resourceID, item.RoleID, personID), subs); err != nil {
					return nil, nil, err
				}
			}
		}
		if len(paths) == 0 {
			return nil, unavailableReason(item, resourceID), nil
		}
		task, err := makeTask(taskID(item.ID, resourceID, "any_one"), "any_one", paths)
		if err != nil {
			return nil, nil, err
		}
		return []Task{task}, nil, nil
	}
	if item.Mode != "all" {
		return nil, nil, pbac.ErrInvalidDecision
	}
	var tasks []Task
	if len(available) > 0 {
		paths := map[string][][]EvidenceStep{}
		for _, personID := range available {
			paths[personID] = assignmentPaths(graph, resourceID, item.RoleID, personID)
		}
		task, err := makeTask(taskID(item.ID, resourceID, "all_original"), "all", paths)
		if err != nil {
			return nil, nil, err
		}
		tasks = append(tasks, task)
	}
	for _, personID := range absent {
		c.record("all_replacement_obligation", personID, "", "")
		subs, err := c.findSubstitutes(ctx, pinned, graph, absences, on, item.ReplacementTemplateID, personID, map[string]bool{})
		if err != nil {
			return nil, nil, err
		}
		if len(subs) == 0 {
			return nil, unavailableReason(item, resourceID), nil
		}
		paths := map[string][][]EvidenceStep{}
		if err := c.addPrefixedPaths(paths, assignmentPaths(graph, resourceID, item.RoleID, personID), subs); err != nil {
			return nil, nil, err
		}
		task, err := makeTask(taskID(item.ID, resourceID, "replacement", personID), "any_one", paths)
		if err != nil {
			return nil, nil, err
		}
		task.ReplacementFor = personID
		tasks = append(tasks, task)
	}
	return tasks, nil, nil
}

func unavailableReason(item pbac.Requirement, resourceID string) *Reason {
	return &Reason{Code: "NO_AVAILABLE_APPROVER", Message: "Нет доступного согласующего или разрешённой замены",
		ResourceID: resourceID, RoleID: item.RoleID, PolicyID: item.PolicyID, PositionID: item.Position}
}

// Each branch has its own visited set. A cycle cannot block other branches;
// the first template kind that yields available people wins at each node.
func (c Calculator) findSubstitutes(ctx context.Context, pinned *openfga.PinnedGraph, graph *catalog.Catalog, absences availability.Snapshot, on availability.Date, templateID, personID string, visited map[string]bool) (map[string][][]EvidenceStep, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if templateID == "" {
		c.record("no_template", personID, "", "")
		return nil, nil
	}
	if visited[personID] {
		c.record("cycle", personID, "", "")
		return nil, nil
	}
	if err := c.budget.visit(len(visited) + 1); err != nil {
		return nil, err
	}
	template, ok := graph.ReplacementTemplate(templateID)
	if !ok {
		return nil, pbac.ErrInvalidDecision
	}
	visited[personID] = true
	for _, kind := range template.Kinds {
		c.record("replacement_step", personID, "", kind)
		neighbors, err := c.Relations.Replacements(ctx, pinned, personID, kind)
		if err != nil {
			return nil, err
		}
		if len(neighbors) == 0 {
			c.record("empty_branch", personID, "", kind)
		}
		found := map[string][][]EvidenceStep{}
		for _, neighbor := range neighbors {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if visited[neighbor] {
				c.record("cycle", personID, neighbor, kind)
				continue
			}
			linkID := replacementLinkID(graph, personID, neighbor, kind)
			if linkID == "" {
				return nil, openfga.ErrProjectionMismatch
			}
			absent, err := absences.IsAbsent(neighbor, on)
			if err != nil {
				return nil, err
			}
			if !absent {
				c.record("replacement_available", personID, neighbor, kind)
				if err := c.budget.evidence(1); err != nil {
					return nil, err
				}
				found[neighbor] = append(found[neighbor], []EvidenceStep{{Kind: "replacement", ID: linkID}})
				continue
			}
			c.record("replacement_absent", personID, neighbor, kind)
			branch := make(map[string]bool, len(visited))
			for id := range visited {
				branch[id] = true
			}
			transitive, err := c.findSubstitutes(ctx, pinned, graph, absences, on, templateID, neighbor, branch)
			if err != nil {
				return nil, err
			}
			if err := c.addPrefixedPaths(found, [][]EvidenceStep{{{Kind: "replacement", ID: linkID}}}, transitive); err != nil {
				return nil, err
			}
		}
		if len(found) > 0 {
			c.record("replacement_step_succeeded", personID, "", kind)
			return found, nil
		}
	}
	c.record("no_substitute", personID, "", "")
	return nil, nil
}

func replacementLinkID(graph *catalog.Catalog, personID, neighbor, kind string) string {
	for _, link := range graph.ReplacementsFor(personID, kind) {
		if link.PersonID == personID && link.ReplacementPersonID == neighbor && link.Kind == kind {
			return link.ID
		}
	}
	return ""
}

func assignmentPaths(graph *catalog.Catalog, resourceID, roleID, personID string) [][]EvidenceStep {
	var paths [][]EvidenceStep
	for _, assignment := range graph.AssignmentsFor(resourceID, roleID) {
		if assignment.ResourceID != resourceID || assignment.RoleID != roleID {
			continue
		}
		if assignment.SubjectKind == "person" && assignment.SubjectID == personID {
			paths = append(paths, []EvidenceStep{{Kind: "assignment", ID: assignment.ID}})
		}
		if assignment.SubjectKind == "group" {
			for _, membership := range graph.MembershipsFor(assignment.SubjectID, personID) {
				if membership.GroupID == assignment.SubjectID && membership.PersonID == personID {
					paths = append(paths, []EvidenceStep{{Kind: "assignment", ID: assignment.ID}, {Kind: "membership", ID: membership.ID}})
				}
			}
		}
	}
	return paths
}

func (c Calculator) addPrefixedPaths(target map[string][][]EvidenceStep, prefixes [][]EvidenceStep, suffixes map[string][][]EvidenceStep) error {
	for id, paths := range suffixes {
		for _, prefix := range prefixes {
			for _, path := range paths {
				if err := c.budget.evidence(len(prefix) + len(path)); err != nil {
					return err
				}
				joined := append(append([]EvidenceStep{}, prefix...), path...)
				target[id] = append(target[id], joined)
			}
		}
	}
	return nil
}

func uniqueSorted(items []string) []string {
	ordered := append([]string(nil), items...)
	sort.Strings(ordered)
	result := ordered[:0]
	for _, item := range ordered {
		if len(result) == 0 || result[len(result)-1] != item {
			result = append(result, item)
		}
	}
	return result
}

// Length-prefixing avoids collisions when opaque UIDs contain separators.
func taskID(parts ...string) string {
	result := ""
	for _, part := range parts {
		result += fmt.Sprintf("%d:%s", len(part), part)
	}
	return result
}
