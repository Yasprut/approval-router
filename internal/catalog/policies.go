package catalog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
)

// This first technical vocabulary covers the existing policy experiments.
// Business rules are data; operators do not write Rego or add condition kinds.
type Condition struct {
	Kind      string          `json:"kind"`
	Attribute string          `json:"attribute,omitempty"`
	Value     json.RawMessage `json:"value"`
}

type Position struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`           // parallel or reverse_uses_sequence
	Name string `json:"name,omitempty"` // display metadata; never route ordering
}

// CommonStage order is explicit within before_local and after_local phases.
// Local layouts never copy or override these positions.
type CommonStage struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Phase string `json:"phase"` // before_local or after_local
}

type Layout struct {
	OwnerAreaID       string      `json:"owner_area_id,omitempty"`
	ID                string      `json:"id"`
	Name              string      `json:"name"`
	Conditions        []Condition `json:"conditions"`
	Positions         []Position  `json:"positions"`
	ReplacesLayoutIDs []string    `json:"replaces_layout_ids,omitempty"`
}

type PolicyTask struct {
	ID                    string `json:"id"`
	Position              string `json:"position"`
	Source                string `json:"source"` // target or reverse_uses
	RoleID                string `json:"role_id"`
	Mode                  string `json:"mode"` // any_one or all
	ReplacementTemplateID string `json:"replacement_template_id,omitempty"`
}

type Policy struct {
	OwnerAreaID     string         `json:"owner_area_id,omitempty"`
	Protected       bool           `json:"protected,omitempty"`
	ExceptionReason string         `json:"exception_reason,omitempty"`
	ID              string         `json:"id"`
	Name            string         `json:"name"`
	Conditions      []Condition    `json:"conditions"`
	Tasks           []PolicyTask   `json:"tasks,omitempty"`
	ExcludeTaskIDs  []string       `json:"exclude_task_ids,omitempty"`
	ResourceScope   *ResourceScope `json:"resource_scope,omitempty"`
}

type PolicyResource struct {
	LayoutID        string                     `json:"layout_id,omitempty"`
	AccessLayoutIDs map[string]string          `json:"access_layout_ids,omitempty"`
	ID              string                     `json:"id"`
	CategoryID      string                     `json:"category_id"`
	Attributes      map[string]json.RawMessage `json:"attributes"`
	AncestorIDs     []string                   `json:"ancestor_ids,omitempty"`
}

type PolicyView struct {
	PolicySemanticsVersion int            `json:"policy_semantics_version"`
	CommonStages           []CommonStage  `json:"common_stages"`
	Resource               PolicyResource `json:"resource"`
	Layouts                []Layout       `json:"layouts"`
	Policies               []Policy       `json:"policies"`
}

// policyViewBase copies the target facts and full layouts, without people
// or relationships. Callers cannot mutate the validated catalog.
func (catalog *Catalog) policyViewBase(resourceID string) (PolicyView, error) {
	resource, ok := catalog.resources[resourceID]
	if !ok {
		return PolicyView{}, fmt.Errorf("resource %q: %w", resourceID, ErrUnknownResource)
	}
	view := PolicyView{PolicySemanticsVersion: catalog.graph.PolicySemanticsVersion, CommonStages: append([]CommonStage(nil), catalog.graph.CommonStages...), Resource: PolicyResource{ID: resource.ID, CategoryID: resource.CategoryID, LayoutID: resource.LayoutID}}
	if resource.AccessLayoutIDs != nil {
		view.Resource.AccessLayoutIDs = map[string]string{}
		for access, layout := range resource.AccessLayoutIDs {
			view.Resource.AccessLayoutIDs[access] = layout
		}
	}
	view.Resource.AncestorIDs = append([]string(nil), catalog.resourceAncestors[resourceID]...)
	if resource.Attributes != nil {
		view.Resource.Attributes = map[string]json.RawMessage{}
		for k, v := range resource.Attributes {
			view.Resource.Attributes[k] = append(json.RawMessage(nil), v...)
		}
	}
	for _, v := range catalog.graph.Layouts {
		view.Layouts = append(view.Layouts, cloneLayout(v))
	}
	return view, nil
}

func clonePolicy(v Policy) Policy {
	v.Conditions = cloneConditions(v.Conditions)
	v.Tasks = append([]PolicyTask(nil), v.Tasks...)
	v.ExcludeTaskIDs = append([]string(nil), v.ExcludeTaskIDs...)
	if v.ResourceScope != nil {
		scope := *v.ResourceScope
		scope.SelectedResourceIDs = append([]string(nil), scope.SelectedResourceIDs...)
		scope.ExcludedResourceIDs = append([]string(nil), scope.ExcludedResourceIDs...)
		scope.ExcludedSubtreeIDs = append([]string(nil), scope.ExcludedSubtreeIDs...)
		v.ResourceScope = &scope
	}
	return v
}

// PolicyView remains complete for UI diagnostics and verification oracles.
func (catalog *Catalog) PolicyView(resourceID string) (PolicyView, error) {
	view, err := catalog.policyViewBase(resourceID)
	if err != nil {
		return PolicyView{}, err
	}
	for _, policy := range catalog.graph.Policies {
		view.Policies = append(view.Policies, clonePolicy(policy))
	}
	return view, nil
}

// Each validated policy is in exactly one scope/access bucket. Equality
// conditions are necessary for matching, not a second business rule evaluator.
// Attribute, duration and purpose conditions remain exclusively in Rego.
type policyScope struct{ resource, category, access string }

func (catalog *Catalog) buildPolicyIndex() {
	catalog.policyIndex = make(map[policyScope][]int)
	for index, policy := range catalog.graph.Policies {
		var scope policyScope
		for _, condition := range policy.Conditions {
			var value string
			switch condition.Kind {
			case "resource_eq", "category_eq", "access_eq":
				// ParseGraph has already validated string values and scopes.
				_ = json.Unmarshal(condition.Value, &value)
			default:
				continue
			}
			switch condition.Kind {
			case "resource_eq":
				scope.resource = value
			case "category_eq":
				scope.category = value
			case "access_eq":
				scope.access = value
			}
		}
		if scope.resource != "" {
			scope.category = ""
		}
		catalog.policyIndex[scope] = append(catalog.policyIndex[scope], index)
	}
}

// CandidatePolicyView includes all unscoped policies and all matching scopes.
// It does not prefer a specific policy over a general one. Exclusion-only
// policies are indexed identically to task-producing policies; layouts remain
// complete, preserving explicit replacements and ambiguity diagnostics.
func (catalog *Catalog) CandidatePolicyView(resourceID, accessID string) (PolicyView, error) {
	view, err := catalog.policyViewBase(resourceID)
	if err != nil {
		return PolicyView{}, err
	}
	scopes := []policyScope{{}, {resource: resourceID}, {category: view.Resource.CategoryID}}
	var indices []int
	for _, scope := range scopes {
		indices = append(indices, catalog.policyIndex[scope]...)
		scope.access = accessID
		if accessID != "" {
			indices = append(indices, catalog.policyIndex[scope]...)
		}
	}
	slices.Sort(indices) // Keep catalog order; this is not route-stage ordering.
	for _, index := range indices {
		view.Policies = append(view.Policies, clonePolicy(catalog.graph.Policies[index]))
	}
	return view, nil
}

// RequestableAccessTypes is used only to warm known resource/access pairs.
func (catalog *Catalog) RequestableAccessTypes(resourceID string) ([]string, error) {
	target, ok := catalog.resources[resourceID]
	if !ok {
		return nil, ErrUnknownResource
	}
	if !target.Requestable {
		return nil, ErrResourceNotRequestable
	}
	var ids []string
	for _, access := range catalog.categories[target.CategoryID].AccessTypes {
		if catalog.CheckRequestedAccess(resourceID, access.ID) == nil {
			ids = append(ids, access.ID)
		}
	}
	return ids, nil
}

func cloneConditions(values []Condition) []Condition {
	result := append([]Condition(nil), values...)
	for i := range result {
		result[i].Value = append(json.RawMessage(nil), result[i].Value...)
	}
	return result
}
func cloneLayout(v Layout) Layout {
	v.Conditions = cloneConditions(v.Conditions)
	v.Positions = append([]Position(nil), v.Positions...)
	v.ReplacesLayoutIDs = append([]string(nil), v.ReplacesLayoutIDs...)
	return v
}

func validatePolicies(graph Graph, categories map[string]Category, resources map[string]Resource, roles map[string]bool) error {
	templates := map[string]bool{}
	for _, template := range graph.ReplacementTemplates {
		templates[template.ID] = true
	}
	accessTypes := map[string]bool{}
	attributeKinds := map[string]map[string]bool{}
	for _, category := range categories {
		for _, access := range category.AccessTypes {
			accessTypes[access.ID] = true
		}
		for _, attribute := range category.Attributes {
			if attributeKinds[attribute.ID] == nil {
				attributeKinds[attribute.ID] = map[string]bool{}
			}
			attributeKinds[attribute.ID][attribute.Kind] = true
		}
	}
	layouts := map[string]Layout{}
	positions := map[string]string{}
	common := map[string]bool{}
	for _, stage := range graph.CommonStages {
		if graph.PolicySemanticsVersion < CommonPolicySemanticsVersion {
			return fmt.Errorf("common stages require policy semantics version 4")
		}
		if !validID(stage.ID) || strings.TrimSpace(stage.Name) == "" || common[stage.ID] ||
			(stage.Kind != "parallel" && stage.Kind != "reverse_uses_sequence") ||
			(stage.Phase != "before_local" && stage.Phase != "after_local") {
			return fmt.Errorf("invalid common stage %q", stage.ID)
		}
		common[stage.ID], positions[stage.ID] = true, stage.Kind
	}
	for _, layout := range graph.Layouts {
		if graph.PolicySemanticsVersion >= AssignedLayoutPolicySemanticsVersion && (len(layout.Conditions) != 0 || len(layout.ReplacesLayoutIDs) != 0) {
			return fmt.Errorf("assigned layout %q cannot have selection conditions or replacements", layout.ID)
		}
		if !validID(layout.ID) || strings.TrimSpace(layout.Name) == "" || (len(layout.Positions) == 0 && (graph.PolicySemanticsVersion < CommonPolicySemanticsVersion || len(graph.CommonStages) == 0)) {
			return fmt.Errorf("layout has invalid ID, name or no positions")
		}
		if _, exists := layouts[layout.ID]; exists {
			return fmt.Errorf("duplicate layout %q", layout.ID)
		}
		if err := validateConditions(graph.PolicySemanticsVersion, layout.Conditions, categories, resources, accessTypes, attributeKinds); err != nil {
			return fmt.Errorf("layout %q: %w", layout.ID, err)
		}
		seen := map[string]bool{}
		for _, position := range layout.Positions {
			if !validID(position.ID) || seen[position.ID] || common[position.ID] || (position.Kind != "parallel" && position.Kind != "reverse_uses_sequence") {
				return fmt.Errorf("layout %q has invalid or duplicate position %q", layout.ID, position.ID)
			}
			if prior := positions[position.ID]; prior != "" && prior != position.Kind {
				return fmt.Errorf("position %q has conflicting kinds across layouts", position.ID)
			}
			seen[position.ID] = true
			positions[position.ID] = position.Kind
		}
		layouts[layout.ID] = layout
	}
	for _, layout := range graph.Layouts {
		seen := map[string]bool{}
		for _, replaced := range layout.ReplacesLayoutIDs {
			if _, exists := layouts[replaced]; !exists || replaced == layout.ID || seen[replaced] {
				return fmt.Errorf("layout %q has invalid replacement %q", layout.ID, replaced)
			}
			seen[replaced] = true
		}
		if err := checkLayoutReplacementCycles(layout.ID, layouts, map[string]bool{}); err != nil {
			return err
		}
	}
	if err := validateLayoutBindings(graph, layouts, categories); err != nil {
		return err
	}
	policies := map[string]bool{}
	tasks := map[string]string{}
	for _, policy := range graph.Policies {
		if !validID(policy.ID) || strings.TrimSpace(policy.Name) == "" || policies[policy.ID] || len(policy.Tasks)+len(policy.ExcludeTaskIDs) == 0 {
			return fmt.Errorf("policy has invalid or duplicate ID/name or no actions: %q", policy.ID)
		}
		if (policy.Protected || policy.ExceptionReason != "") && graph.PolicySemanticsVersion < CommonPolicySemanticsVersion {
			return fmt.Errorf("protected requirements require policy semantics version 4")
		}
		if policy.Protected && (len(policy.Tasks) == 0 || len(policy.ExcludeTaskIDs) > 0 || policy.ExceptionReason != "") {
			return fmt.Errorf("protected policy %q must contain only common tasks", policy.ID)
		}
		if policy.ExceptionReason != "" && (strings.TrimSpace(policy.ExceptionReason) == "" || len(policy.ExceptionReason) > 8000 || len(policy.ExcludeTaskIDs) == 0) {
			return fmt.Errorf("policy %q has invalid exception reason", policy.ID)
		}
		policies[policy.ID] = true
		if err := validateResourceScope(graph.PolicySemanticsVersion, policy.ResourceScope, resources); err != nil {
			return fmt.Errorf("policy %q: %w", policy.ID, err)
		}
		if err := validateConditions(graph.PolicySemanticsVersion, policy.Conditions, categories, resources, accessTypes, attributeKinds); err != nil {
			return fmt.Errorf("policy %q: %w", policy.ID, err)
		}
		for _, task := range policy.Tasks {
			if !validID(task.ID) || tasks[task.ID] != "" || !roles[task.RoleID] ||
				(task.ReplacementTemplateID != "" && !templates[task.ReplacementTemplateID]) ||
				(task.Mode != "any_one" && task.Mode != "all") ||
				(task.Source != "target" && task.Source != "reverse_uses") {
				return fmt.Errorf("policy %q has invalid task %q", policy.ID, task.ID)
			}
			// Version 5 explicitly permits ordinary target tasks beside protected
			// tasks in a common parallel position. Their scope stays on the policy.
			mixed := graph.PolicySemanticsVersion >= MixedParallelPolicySemanticsVersion &&
				!policy.Protected && common[task.Position] && task.Source == "target" && positions[task.Position] == "parallel"
			if policy.Protected != common[task.Position] && !mixed {
				return fmt.Errorf("policy %q task %q must use %s stage", policy.ID, task.ID, map[bool]string{true: "common", false: "local"}[policy.Protected])
			}
			kind := positions[task.Position]
			if (task.Source == "target" && kind != "parallel") || (task.Source == "reverse_uses" && kind != "reverse_uses_sequence") {
				return fmt.Errorf("policy %q task %q has unknown or incompatible position %q", policy.ID, task.ID, task.Position)
			}
			tasks[task.ID] = policy.ID
		}
	}
	protectedTasks := map[string]bool{}
	for _, policy := range graph.Policies {
		if policy.Protected {
			for _, task := range policy.Tasks {
				protectedTasks[task.ID] = true
			}
		}
	}
	for _, policy := range graph.Policies {
		seen := map[string]bool{}
		for _, taskID := range policy.ExcludeTaskIDs {
			if tasks[taskID] == "" || tasks[taskID] == policy.ID || seen[taskID] {
				return fmt.Errorf("policy %q has invalid excluded task %q", policy.ID, taskID)
			}
			if protectedTasks[taskID] {
				resourceScoped := policy.ResourceScope != nil
				for _, condition := range policy.Conditions {
					resourceScoped = resourceScoped || condition.Kind == "resource_eq" || condition.Kind == "category_eq"
				}
				if strings.TrimSpace(policy.ExceptionReason) == "" || !resourceScoped {
					return fmt.Errorf("protected task %q requires an explicit exception reason and resource scope", taskID)
				}
			}
			seen[taskID] = true
		}
	}
	return nil
}

func checkLayoutReplacementCycles(id string, layouts map[string]Layout, visiting map[string]bool) error {
	if visiting[id] {
		return fmt.Errorf("layout replacement cycle at %q", id)
	}
	visiting[id] = true
	for _, replaced := range layouts[id].ReplacesLayoutIDs {
		if err := checkLayoutReplacementCycles(replaced, layouts, visiting); err != nil {
			return err
		}
	}
	delete(visiting, id)
	return nil
}

func validateConditions(semantics int, conditions []Condition, categories map[string]Category, resources map[string]Resource, accessTypes map[string]bool, attributeKinds map[string]map[string]bool) error {
	var categoryScope, resourceScope string
	for _, condition := range conditions {
		var value string
		if condition.Kind != "category_eq" && condition.Kind != "resource_eq" {
			continue
		}
		if json.Unmarshal(condition.Value, &value) != nil || value == "" {
			continue // The main validation below reports the malformed value.
		}
		if condition.Kind == "category_eq" {
			if categoryScope != "" && categoryScope != value {
				return fmt.Errorf("contradictory category conditions")
			}
			categoryScope = value
		} else {
			if resourceScope != "" && resourceScope != value {
				return fmt.Errorf("contradictory resource conditions")
			}
			resourceScope = value
		}
	}
	if resource, exists := resources[resourceScope]; exists {
		if categoryScope != "" && categoryScope != resource.CategoryID {
			return fmt.Errorf("resource %q is not in category %q", resourceScope, categoryScope)
		}
		categoryScope = resource.CategoryID
	}
	for _, condition := range conditions {
		if err := validateAttributeOptions(condition, categoryScope, categories); err != nil {
			return err
		}
		if extendedCondition(condition.Kind) {
			if semantics < ExtendedPolicySemanticsVersion {
				return fmt.Errorf("condition %q requires policy semantics version 2", condition.Kind)
			}
			if err := validateExtendedCondition(condition, categoryScope, categories, accessTypes, attributeKinds); err != nil {
				return err
			}
			continue
		}
		var text string
		switch condition.Kind {
		case "category_eq", "resource_eq", "access_eq", "purpose_eq":
			if condition.Attribute != "" || json.Unmarshal(condition.Value, &text) != nil || strings.TrimSpace(text) == "" {
				return fmt.Errorf("condition %q requires a nonempty string value", condition.Kind)
			}
			switch condition.Kind {
			case "category_eq":
				if _, ok := categories[text]; !ok {
					return fmt.Errorf("condition refers to unknown category %q", text)
				}
			case "resource_eq":
				if _, ok := resources[text]; !ok {
					return fmt.Errorf("condition refers to unknown resource %q", text)
				}
			case "access_eq":
				if !accessTypes[text] {
					return fmt.Errorf("condition refers to unknown access type %q", text)
				}
				if categoryScope != "" {
					found := false
					for _, access := range categories[categoryScope].AccessTypes {
						found = found || access.ID == text
					}
					if !found {
						return fmt.Errorf("access type %q is unavailable in category %q", text, categoryScope)
					}
				}
			}
		case "duration_gt":
			var number int64
			if condition.Attribute != "" || bytes.Equal(bytes.TrimSpace(condition.Value), []byte("null")) || json.Unmarshal(condition.Value, &number) != nil || number < 0 || number > math.MaxUint32 {
				return fmt.Errorf("condition duration_gt requires an integer within the request duration range")
			}
		case "resource_attr_eq":
			kinds := attributeKinds[condition.Attribute]
			if categoryScope != "" {
				kinds = nil
				for _, attribute := range categories[categoryScope].Attributes {
					if attribute.ID == condition.Attribute {
						kinds = map[string]bool{attribute.Kind: true}
					}
				}
			}
			if !validID(condition.Attribute) || len(kinds) == 0 {
				return fmt.Errorf("condition refers to unknown attribute %q", condition.Attribute)
			}
			valid := false
			for kind := range kinds {
				valid = valid || validAttributeValue(kind, condition.Value)
			}
			if !valid {
				return fmt.Errorf("condition has wrong value type for attribute %q; integer range is -%d to %d", condition.Attribute, MaxSafeInteger, MaxSafeInteger)
			}
		default:
			return fmt.Errorf("unknown condition kind %q", condition.Kind)
		}
	}
	return nil
}
