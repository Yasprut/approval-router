package catalog

import "fmt"

// AssignedLayout is a direct lookup. Category defaults are authoring suggestions;
// resource attributes and request fields never select another layout in version 6.
func (graph Graph) AssignedLayout(resourceID, accessID string) string {
	for _, resource := range graph.Resources {
		if resource.ID == resourceID {
			if layout, exists := resource.AccessLayoutIDs[accessID]; exists {
				return layout
			}
			return resource.LayoutID
		}
	}
	return ""
}

func validateLayoutBindings(graph Graph, layouts map[string]Layout, categories map[string]Category) error {
	assigned := graph.PolicySemanticsVersion >= AssignedLayoutPolicySemanticsVersion
	check := func(id string) error {
		if id == "" {
			return nil
		}
		if !assigned {
			return fmt.Errorf("layout assignments require policy semantics version 6")
		}
		if _, exists := layouts[id]; !exists {
			return fmt.Errorf("unknown assigned layout %q", id)
		}
		return nil
	}
	for _, category := range graph.Categories {
		if err := check(category.DefaultLayoutID); err != nil {
			return fmt.Errorf("category %q: %w", category.ID, err)
		}
	}
	for _, resource := range graph.Resources {
		if err := check(resource.LayoutID); err != nil {
			return fmt.Errorf("resource %q: %w", resource.ID, err)
		}
		for access, layout := range resource.AccessLayoutIDs {
			known := false
			for _, candidate := range categories[resource.CategoryID].AccessTypes {
				known = known || candidate.ID == access
			}
			if !known || layout == "" {
				return fmt.Errorf("resource %q has invalid access layout assignment %q", resource.ID, access)
			}
			if err := check(layout); err != nil {
				return fmt.Errorf("resource %q: %w", resource.ID, err)
			}
		}
	}
	return nil
}
