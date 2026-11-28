// Package spikefixture loads the shared, synthetic data used to compare ReBAC
// engines. These structs describe an experiment, not the production catalog.
package spikefixture

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
)

type Named struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Resource struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	CategoryID  string            `json:"category_id"`
	ParentID    string            `json:"parent_id"`
	Requestable bool              `json:"requestable"`
	Attributes  map[string]string `json:"attributes"`
}

type Membership struct {
	ID       string `json:"id"`
	GroupID  string `json:"group_id"`
	PersonID string `json:"person_id"`
}

type Assignment struct {
	ID          string `json:"id"`
	ResourceID  string `json:"resource_id"`
	RoleID      string `json:"role_id"`
	SubjectKind string `json:"subject_kind"`
	SubjectID   string `json:"subject_id"`
}

type Use struct {
	ID         string `json:"id"`
	ConsumerID string `json:"consumer_id"`
	ProviderID string `json:"provider_id"`
	Order      int    `json:"order"`
}

type Replacement struct {
	ID                  string `json:"id"`
	PersonID            string `json:"person_id"`
	ReplacementPersonID string `json:"replacement_person_id"`
	Kind                string `json:"kind"`
}

type Graph struct {
	Categories   []Named       `json:"categories"`
	Resources    []Resource    `json:"resources"`
	People       []Named       `json:"people"`
	Groups       []Named       `json:"groups"`
	Roles        []Named       `json:"roles"`
	Memberships  []Membership  `json:"memberships"`
	Assignments  []Assignment  `json:"assignments"`
	Uses         []Use         `json:"uses"`
	Replacements []Replacement `json:"replacements"`
}

type ExpectedPerson struct {
	PersonID string     `json:"person_id"`
	Paths    [][]string `json:"paths"`
}

type RoleCandidateCheck struct {
	ResourceID string           `json:"resource_id"`
	RoleID     string           `json:"role_id"`
	People     []ExpectedPerson `json:"people"`
}

type ReverseUseCheck struct {
	ProviderID                string   `json:"provider_id"`
	ConsumerIDsInCatalogOrder []string `json:"consumer_ids_in_catalog_order"`
}

type ReplacementCheck struct {
	PersonID             string   `json:"person_id"`
	Kind                 string   `json:"kind"`
	ReplacementPersonIDs []string `json:"replacement_person_ids"`
}

type Expectations struct {
	RoleCandidates []RoleCandidateCheck `json:"role_candidates"`
	ReverseUses    []ReverseUseCheck    `json:"reverse_uses"`
	Replacements   []ReplacementCheck   `json:"replacements"`
}

func Load(graphPath, expectedPath string) (Graph, Expectations, error) {
	var graph Graph
	if err := decodeFile(graphPath, &graph); err != nil {
		return Graph{}, Expectations{}, err
	}
	var expected Expectations
	if err := decodeFile(expectedPath, &expected); err != nil {
		return Graph{}, Expectations{}, err
	}
	if err := Validate(graph, expected); err != nil {
		return Graph{}, Expectations{}, err
	}
	return graph, expected, nil
}

func decodeFile(path string, target any) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("decode %s: %w", path, err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return fmt.Errorf("decode %s: trailing JSON data", path)
	}
	return nil
}

// Validate checks that the shared input is referentially coherent. It does
// not calculate candidates or routes; those are the subjects of the spike.
func Validate(graph Graph, expected Expectations) error {
	categories, err := namedIDs("category", graph.Categories)
	if err != nil {
		return err
	}
	people, err := namedIDs("person", graph.People)
	if err != nil {
		return err
	}
	groups, err := namedIDs("group", graph.Groups)
	if err != nil {
		return err
	}
	roles, err := namedIDs("role", graph.Roles)
	if err != nil {
		return err
	}
	resources := make(map[string]Resource, len(graph.Resources))
	for _, resource := range graph.Resources {
		if resource.ID == "" || resource.Name == "" || resource.CategoryID == "" {
			return fmt.Errorf("resource has missing identity or category: %+v", resource)
		}
		if _, exists := resources[resource.ID]; exists {
			return fmt.Errorf("duplicate resource %q", resource.ID)
		}
		if _, exists := categories[resource.CategoryID]; !exists {
			return fmt.Errorf("resource %q has unknown category %q", resource.ID, resource.CategoryID)
		}
		resources[resource.ID] = resource
	}
	for _, resource := range graph.Resources {
		seen := make(map[string]bool)
		for parent := resource.ParentID; parent != ""; parent = resources[parent].ParentID {
			if seen[parent] || parent == resource.ID {
				return fmt.Errorf("structural cycle at resource %q", resource.ID)
			}
			seen[parent] = true
			if _, exists := resources[parent]; !exists {
				return fmt.Errorf("resource %q has unknown parent %q", resource.ID, parent)
			}
		}
	}
	memberships := make(map[string]Membership, len(graph.Memberships))
	for _, membership := range graph.Memberships {
		if membership.ID == "" || memberships[membership.ID].ID != "" {
			return fmt.Errorf("empty or duplicate membership ID %q", membership.ID)
		}
		if _, exists := groups[membership.GroupID]; !exists {
			return fmt.Errorf("membership %q has unknown group %q", membership.ID, membership.GroupID)
		}
		if _, exists := people[membership.PersonID]; !exists {
			return fmt.Errorf("membership %q has unknown person %q", membership.ID, membership.PersonID)
		}
		memberships[membership.ID] = membership
	}
	assignments := make(map[string]Assignment, len(graph.Assignments))
	for _, assignment := range graph.Assignments {
		if assignment.ID == "" || assignments[assignment.ID].ID != "" {
			return fmt.Errorf("empty or duplicate assignment ID %q", assignment.ID)
		}
		if _, exists := resources[assignment.ResourceID]; !exists {
			return fmt.Errorf("assignment %q has unknown resource %q", assignment.ID, assignment.ResourceID)
		}
		if _, exists := roles[assignment.RoleID]; !exists {
			return fmt.Errorf("assignment %q has unknown role %q", assignment.ID, assignment.RoleID)
		}
		switch assignment.SubjectKind {
		case "person":
			if _, exists := people[assignment.SubjectID]; !exists {
				return fmt.Errorf("assignment %q has unknown person %q", assignment.ID, assignment.SubjectID)
			}
		case "group":
			if _, exists := groups[assignment.SubjectID]; !exists {
				return fmt.Errorf("assignment %q has unknown group %q", assignment.ID, assignment.SubjectID)
			}
		default:
			return fmt.Errorf("assignment %q has unknown subject kind %q", assignment.ID, assignment.SubjectKind)
		}
		assignments[assignment.ID] = assignment
	}
	uses := make(map[string]Use, len(graph.Uses))
	for _, use := range graph.Uses {
		if use.ID == "" || uses[use.ID].ID != "" {
			return fmt.Errorf("empty or duplicate use ID %q", use.ID)
		}
		if _, exists := resources[use.ConsumerID]; !exists {
			return fmt.Errorf("use %q has unknown consumer %q", use.ID, use.ConsumerID)
		}
		if _, exists := resources[use.ProviderID]; !exists {
			return fmt.Errorf("use %q has unknown provider %q", use.ID, use.ProviderID)
		}
		if use.Order < 1 {
			return fmt.Errorf("use %q has invalid catalog order %d", use.ID, use.Order)
		}
		uses[use.ID] = use
	}
	for _, replacement := range graph.Replacements {
		if replacement.ID == "" || replacement.Kind == "" {
			return fmt.Errorf("replacement has missing ID or kind: %+v", replacement)
		}
		if _, exists := people[replacement.PersonID]; !exists {
			return fmt.Errorf("replacement %q has unknown person %q", replacement.ID, replacement.PersonID)
		}
		if _, exists := people[replacement.ReplacementPersonID]; !exists {
			return fmt.Errorf("replacement %q has unknown replacement person %q", replacement.ID, replacement.ReplacementPersonID)
		}
	}
	checks := expectationValidator{
		graph: graph, resources: resources, roles: roles, people: people,
		memberships: memberships, assignments: assignments,
	}
	return checks.validate(expected)
}

type expectationValidator struct {
	graph       Graph
	resources   map[string]Resource
	roles       map[string]struct{}
	people      map[string]struct{}
	memberships map[string]Membership
	assignments map[string]Assignment
}

func (v expectationValidator) validate(expected Expectations) error {
	for _, check := range expected.RoleCandidates {
		if err := v.roleCandidates(check); err != nil {
			return err
		}
	}
	for _, check := range expected.ReverseUses {
		if err := v.reverseUses(check); err != nil {
			return err
		}
	}
	for _, check := range expected.Replacements {
		if err := v.replacements(check); err != nil {
			return err
		}
	}
	return nil
}

func (v expectationValidator) roleCandidates(check RoleCandidateCheck) error {
	if _, exists := v.resources[check.ResourceID]; !exists {
		return fmt.Errorf("role check has unknown resource %q", check.ResourceID)
	}
	if _, exists := v.roles[check.RoleID]; !exists {
		return fmt.Errorf("role check has unknown role %q", check.RoleID)
	}
	for _, person := range check.People {
		if _, exists := v.people[person.PersonID]; !exists {
			return fmt.Errorf("role check has unknown person %q", person.PersonID)
		}
		if len(person.Paths) == 0 {
			return fmt.Errorf("role check has no path for person %q", person.PersonID)
		}
		for _, path := range person.Paths {
			if err := v.candidatePath(check, person.PersonID, path); err != nil {
				return err
			}
		}
	}
	return nil
}

func (v expectationValidator) candidatePath(check RoleCandidateCheck, personID string, path []string) error {
	if len(path) < 1 || len(path) > 2 {
		return fmt.Errorf("invalid expected path for person %q", personID)
	}
	assignment, exists := v.assignments[path[0]]
	if !exists || assignment.ResourceID != check.ResourceID || assignment.RoleID != check.RoleID {
		return fmt.Errorf("expected path uses wrong assignment %q", path[0])
	}
	if len(path) == 1 {
		if assignment.SubjectKind != "person" || assignment.SubjectID != personID {
			return fmt.Errorf("direct expected path does not reach %q", personID)
		}
		return nil
	}
	membership, exists := v.memberships[path[1]]
	if !exists || assignment.SubjectKind != "group" || membership.GroupID != assignment.SubjectID || membership.PersonID != personID {
		return fmt.Errorf("group expected path does not reach %q", personID)
	}
	return nil
}

func (v expectationValidator) reverseUses(check ReverseUseCheck) error {
	if _, exists := v.resources[check.ProviderID]; !exists {
		return fmt.Errorf("reverse-use check has unknown provider %q", check.ProviderID)
	}
	for index, consumerID := range check.ConsumerIDsInCatalogOrder {
		found := false
		for _, use := range v.graph.Uses {
			if use.ProviderID == check.ProviderID && use.ConsumerID == consumerID && use.Order == index+1 {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("reverse-use check has no catalog link for %q at order %d", consumerID, index+1)
		}
	}
	return nil
}

func (v expectationValidator) replacements(check ReplacementCheck) error {
	if _, exists := v.people[check.PersonID]; !exists {
		return fmt.Errorf("replacement check has unknown person %q", check.PersonID)
	}
	for _, replacementPersonID := range check.ReplacementPersonIDs {
		found := false
		for _, replacement := range v.graph.Replacements {
			if replacement.PersonID == check.PersonID && replacement.ReplacementPersonID == replacementPersonID && replacement.Kind == check.Kind {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("replacement check has no link to %q", replacementPersonID)
		}
	}
	return nil
}

func namedIDs(kind string, values []Named) (map[string]struct{}, error) {
	ids := make(map[string]struct{}, len(values))
	for _, value := range values {
		if value.ID == "" || value.Name == "" {
			return nil, fmt.Errorf("%s has missing ID or name", kind)
		}
		if _, exists := ids[value.ID]; exists {
			return nil, fmt.Errorf("duplicate %s %q", kind, value.ID)
		}
		ids[value.ID] = struct{}{}
	}
	return ids, nil
}
