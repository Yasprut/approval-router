package catalog

import (
	"fmt"
	"strings"
)

// Validate checks the catalog graph before it can be frozen or projected.
// It does not decide which policies apply or whether a route is ready.
func (graph Graph) Validate() error {
	if graph.FormatVersion != GraphFormatVersion {
		return fmt.Errorf("unsupported graph format version %d", graph.FormatVersion)
	}
	if (len(graph.Layouts) > 0 || len(graph.Policies) > 0) && !supportedPolicySemantics(graph.PolicySemanticsVersion) {
		return fmt.Errorf("unsupported policy semantics version %d", graph.PolicySemanticsVersion)
	}
	if graph.PolicySemanticsVersion != 0 && !supportedPolicySemantics(graph.PolicySemanticsVersion) {
		return fmt.Errorf("unsupported policy semantics version %d", graph.PolicySemanticsVersion)
	}
	if _, err := namedIndex("purpose value", graph.PurposeValues); err != nil {
		return err
	}
	people, err := namedIndex("person", graph.People)
	if err != nil {
		return err
	}
	groups, err := namedIndex("group", graph.Groups)
	if err != nil {
		return err
	}
	roles, err := namedIndex("role", graph.Roles)
	if err != nil {
		return err
	}
	categories := make(map[string]Category, len(graph.Categories))
	for _, category := range graph.Categories {
		if !validID(category.ID) || strings.TrimSpace(category.Name) == "" {
			return fmt.Errorf("category has empty or invalid ID/name")
		}
		if _, exists := categories[category.ID]; exists {
			return fmt.Errorf("duplicate category %q", category.ID)
		}
		if _, err := namedIndex("access type of category "+category.ID, category.AccessTypes); err != nil {
			return err
		}
		attributes := make(map[string]bool, len(category.Attributes))
		for _, attribute := range category.Attributes {
			if !validID(attribute.ID) || strings.TrimSpace(attribute.Name) == "" {
				return fmt.Errorf("category %q has invalid attribute ID/name", category.ID)
			}
			if attributes[attribute.ID] {
				return fmt.Errorf("category %q has duplicate attribute %q", category.ID, attribute.ID)
			}
			if attribute.Kind != "string" && attribute.Kind != "integer" && attribute.Kind != "boolean" {
				return fmt.Errorf("category %q attribute %q has unknown kind %q", category.ID, attribute.ID, attribute.Kind)
			}
			if len(attribute.Values) > 0 {
				if attribute.Kind != "string" {
					return fmt.Errorf("attribute %q dictionary requires string kind", attribute.ID)
				}
				if _, err := namedIndex("attribute value", attribute.Values); err != nil {
					return err
				}
			}
			if attribute.RestrictValues && (attribute.Kind != "string" || len(attribute.Values) == 0) {
				return fmt.Errorf("attribute %q restricted list requires string kind and nonempty values", attribute.ID)
			}
			attributes[attribute.ID] = true
		}
		categories[category.ID] = category
	}
	resources := make(map[string]Resource, len(graph.Resources))
	for _, resource := range graph.Resources {
		if !validID(resource.ID) || strings.TrimSpace(resource.Name) == "" {
			return fmt.Errorf("resource has empty or invalid ID/name")
		}
		if _, exists := resources[resource.ID]; exists {
			return fmt.Errorf("duplicate resource %q", resource.ID)
		}
		category, exists := categories[resource.CategoryID]
		if !exists {
			return fmt.Errorf("resource %q has unknown category %q", resource.ID, resource.CategoryID)
		}
		accessTypes := make(map[string]bool, len(category.AccessTypes))
		for _, accessType := range category.AccessTypes {
			accessTypes[accessType.ID] = true
		}
		disabled := make(map[string]bool, len(resource.DisabledAccessTypeIDs))
		for _, id := range resource.DisabledAccessTypeIDs {
			if !accessTypes[id] || disabled[id] {
				return fmt.Errorf("resource %q has unknown or duplicate disabled access type %q", resource.ID, id)
			}
			disabled[id] = true
		}
		attributes := make(map[string]string, len(category.Attributes))
		for _, attribute := range category.Attributes {
			attributes[attribute.ID] = attribute.Kind
		}
		for id, value := range resource.Attributes {
			kind, exists := attributes[id]
			if !exists {
				return fmt.Errorf("resource %q has unknown attribute %q", resource.ID, id)
			}
			if !validAttributeValue(kind, value) {
				if kind == "integer" {
					return fmt.Errorf("resource %q attribute %q must be an integer between -%d and %d", resource.ID, id, MaxSafeInteger, MaxSafeInteger)
				}
				return fmt.Errorf("resource %q attribute %q must have kind %q", resource.ID, id, kind)
			}
			for _, attribute := range category.Attributes {
				if attribute.ID == id && !attribute.acceptsOption(value) {
					return fmt.Errorf("resource %q attribute %q value is outside its restricted list", resource.ID, id)
				}
			}
		}
		resources[resource.ID] = resource
	}
	for _, resource := range graph.Resources {
		seen := map[string]bool{resource.ID: true}
		for parentID := resource.ParentID; parentID != ""; parentID = resources[parentID].ParentID {
			if seen[parentID] {
				return fmt.Errorf("structural resource cycle at %q", parentID)
			}
			if _, exists := resources[parentID]; !exists {
				return fmt.Errorf("resource %q has unknown parent %q", resource.ID, parentID)
			}
			seen[parentID] = true
		}
	}
	if err := validateMemberships(graph.Memberships, people, groups); err != nil {
		return err
	}
	if err := validateAssignments(graph.Assignments, resources, roles, people, groups); err != nil {
		return err
	}
	if err := validateUses(graph.Uses, resources); err != nil {
		return err
	}
	if err := validateReplacements(graph.Replacements, graph.ReplacementTemplates, people); err != nil {
		return err
	}
	return validatePolicies(graph, categories, resources, roles)
}

func validReplacementKind(kind string) bool {
	return kind == "delegate" || kind == "manager" || kind == "peer"
}

func validateReplacements(replacements []Replacement, templates []ReplacementTemplate, people map[string]bool) error {
	ids := map[string]bool{}
	links := map[[3]string]bool{}
	for _, item := range replacements {
		if !validID(item.ID) || ids[item.ID] || !people[item.PersonID] || !people[item.ReplacementPersonID] ||
			item.PersonID == item.ReplacementPersonID || !validReplacementKind(item.Kind) {
			return fmt.Errorf("invalid or duplicate replacement %q", item.ID)
		}
		link := [3]string{item.PersonID, item.ReplacementPersonID, item.Kind}
		if links[link] {
			return fmt.Errorf("duplicate replacement link %q", item.ID)
		}
		ids[item.ID], links[link] = true, true
	}
	templateIDs := map[string]bool{}
	for _, template := range templates {
		if !validID(template.ID) || strings.TrimSpace(template.Name) == "" || templateIDs[template.ID] || len(template.Kinds) == 0 {
			return fmt.Errorf("invalid replacement template %q", template.ID)
		}
		seen := map[string]bool{}
		for _, kind := range template.Kinds {
			if !validReplacementKind(kind) || seen[kind] {
				return fmt.Errorf("template %q has invalid or repeated replacement kind %q", template.ID, kind)
			}
			seen[kind] = true
		}
		templateIDs[template.ID] = true
	}
	return nil
}

func validateMemberships(items []Membership, people, groups map[string]bool) error {
	ids := make(map[string]bool, len(items))
	pairs := make(map[[2]string]bool, len(items))
	for _, item := range items {
		if !validID(item.ID) || ids[item.ID] {
			return fmt.Errorf("empty or duplicate membership ID %q", item.ID)
		}
		if !groups[item.GroupID] || !people[item.PersonID] {
			return fmt.Errorf("membership %q refers to unknown group/person", item.ID)
		}
		pair := [2]string{item.GroupID, item.PersonID}
		if pairs[pair] {
			return fmt.Errorf("duplicate membership of person %q in group %q", item.PersonID, item.GroupID)
		}
		ids[item.ID], pairs[pair] = true, true
	}
	return nil
}

func validateAssignments(items []Assignment, resources map[string]Resource, roles, people, groups map[string]bool) error {
	ids := make(map[string]bool, len(items))
	pairs := make(map[[4]string]bool, len(items))
	for _, item := range items {
		if !validID(item.ID) || ids[item.ID] {
			return fmt.Errorf("empty or duplicate assignment ID %q", item.ID)
		}
		if _, exists := resources[item.ResourceID]; !exists {
			return fmt.Errorf("assignment %q refers to unknown resource %q", item.ID, item.ResourceID)
		}
		if !roles[item.RoleID] {
			return fmt.Errorf("assignment %q refers to unknown role %q", item.ID, item.RoleID)
		}
		switch item.SubjectKind {
		case "person":
			if !people[item.SubjectID] {
				return fmt.Errorf("assignment %q refers to unknown person %q", item.ID, item.SubjectID)
			}
		case "group":
			if !groups[item.SubjectID] {
				return fmt.Errorf("assignment %q refers to unknown group %q", item.ID, item.SubjectID)
			}
		default:
			return fmt.Errorf("assignment %q has unknown subject kind %q", item.ID, item.SubjectKind)
		}
		pair := [4]string{item.ResourceID, item.RoleID, item.SubjectKind, item.SubjectID}
		if pairs[pair] {
			return fmt.Errorf("duplicate assignment of %s %q to role %q on resource %q",
				item.SubjectKind, item.SubjectID, item.RoleID, item.ResourceID)
		}
		ids[item.ID], pairs[pair] = true, true
	}
	return nil
}

func validateUses(items []Use, resources map[string]Resource) error {
	ids := make(map[string]bool, len(items))
	pairs := make(map[[2]string]bool, len(items))
	for _, item := range items {
		if !validID(item.ID) || ids[item.ID] {
			return fmt.Errorf("empty or duplicate use ID %q", item.ID)
		}
		if _, exists := resources[item.ConsumerID]; !exists {
			return fmt.Errorf("use %q refers to unknown consumer %q", item.ID, item.ConsumerID)
		}
		if _, exists := resources[item.ProviderID]; !exists {
			return fmt.Errorf("use %q refers to unknown provider %q", item.ID, item.ProviderID)
		}
		if item.ConsumerID == item.ProviderID || item.Order < 0 {
			return fmt.Errorf("use %q has self-reference or negative order", item.ID)
		}
		pair := [2]string{item.ConsumerID, item.ProviderID}
		if pairs[pair] {
			return fmt.Errorf("duplicate use from %q to %q", item.ConsumerID, item.ProviderID)
		}
		ids[item.ID], pairs[pair] = true, true
	}
	return nil
}
