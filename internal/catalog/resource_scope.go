package catalog

import "fmt"

// ResourceScope is one structural boundary, intersected with policy conditions.
// Selected IDs remain fixed; subtree membership follows the pinned snapshot.
// A scope never follows uses links or changes the source of approvers.
type ResourceScope struct {
	RootID              string   `json:"root_id"`
	Mode                string   `json:"mode"` // subtree or selected
	IncludeRoot         bool     `json:"include_root"`
	SelectedResourceIDs []string `json:"selected_resource_ids,omitempty"`
	ExcludedResourceIDs []string `json:"excluded_resource_ids,omitempty"`
	ExcludedSubtreeIDs  []string `json:"excluded_subtree_ids,omitempty"`
}

func supportedPolicySemantics(version int) bool {
	return version >= PolicySemanticsVersion && version <= AssignedLayoutPolicySemanticsVersion
}

// Only validated acyclic parent relationships are used here. Prepared catalogs
// reuse this ancestry; no relationship engine query is added to a request.
func (catalog *Catalog) buildResourceAncestors() {
	catalog.resourceAncestors = make(map[string][]string, len(catalog.resources))
	for id, resource := range catalog.resources {
		for parent := resource.ParentID; parent != ""; parent = catalog.resources[parent].ParentID {
			catalog.resourceAncestors[id] = append(catalog.resourceAncestors[id], parent)
		}
	}
}

func validateResourceScope(semantics int, scope *ResourceScope, resources map[string]Resource) error {
	if scope == nil {
		return nil
	}
	if semantics < ScopedPolicySemanticsVersion {
		return fmt.Errorf("resource scope requires policy semantics version 3")
	}
	if _, exists := resources[scope.RootID]; !exists {
		return fmt.Errorf("resource scope has unknown root %q", scope.RootID)
	}
	if scope.Mode != "subtree" && scope.Mode != "selected" {
		return fmt.Errorf("resource scope has invalid mode %q", scope.Mode)
	}
	if scope.Mode == "subtree" && len(scope.SelectedResourceIDs) != 0 {
		return fmt.Errorf("subtree scope cannot have selected resource IDs")
	}
	if scope.Mode == "selected" && len(scope.ExcludedResourceIDs)+len(scope.ExcludedSubtreeIDs) != 0 {
		return fmt.Errorf("selected scope cannot have subtree exclusions")
	}
	for _, ids := range [][]string{scope.SelectedResourceIDs, scope.ExcludedResourceIDs, scope.ExcludedSubtreeIDs} {
		seen := map[string]bool{}
		for _, id := range ids {
			resource, exists := resources[id]
			if !exists || seen[id] || id == scope.RootID {
				return fmt.Errorf("resource scope has unknown, duplicate or root entry %q", id)
			}
			seen[id] = true
			inRoot := false
			for parent := resource.ParentID; parent != ""; parent = resources[parent].ParentID {
				if parent == scope.RootID {
					inRoot = true
					break
				}
			}
			if !inRoot {
				return fmt.Errorf("resource %q is outside scope root %q", id, scope.RootID)
			}
		}
	}
	return nil
}

func (catalog *Catalog) ValidateResearchScope(scope *ResourceScope) error {
	return validateResourceScope(catalog.graph.PolicySemanticsVersion, scope, catalog.resources)
}
