// Package catalog describes the versioned business graph and policy data
// independently of their OpenFGA projection.
package catalog

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"approvalrouter/internal/jsoncheck"
)

const GraphFormatVersion = 1
const PolicySemanticsVersion = 1 // Existing snapshots keep their original version.
const ExtendedPolicySemanticsVersion = 2
const ScopedPolicySemanticsVersion = 3
const CommonPolicySemanticsVersion = 4
const MixedParallelPolicySemanticsVersion = 5
const AssignedLayoutPolicySemanticsVersion = 6

// Integer attributes also pass through JavaScript forms. Reject values that
// those forms cannot represent exactly, rather than silently rounding them.
const MaxSafeInteger int64 = 9007199254740991

var ErrUsingResourceOrderUndefined = errors.New("using resource order is undefined")
var ErrUnknownResource = errors.New("resource does not exist in catalog graph")
var ErrResourceNotRequestable = errors.New("resource is not requestable")
var ErrAccessTypeUnavailable = errors.New("access type is unavailable on resource")

type Named struct {
	OwnerAreaID string `json:"owner_area_id,omitempty"`
	ID          string `json:"id"`
	Name        string `json:"name"`
}

type AttributeDefinition struct {
	ID             string  `json:"id"`
	Name           string  `json:"name"`
	Kind           string  `json:"kind"`                      // string, integer, boolean
	Values         []Named `json:"values,omitempty"`          // optional display dictionary; does not restrict stored values
	RestrictValues bool    `json:"restrict_values,omitempty"` // explicit opt-in; old dictionaries stay open
}

type Category struct {
	OwnerAreaID     string                `json:"owner_area_id,omitempty"`
	OriginAreaID    string                `json:"origin_area_id,omitempty"`
	DefaultLayoutID string                `json:"default_layout_id,omitempty"` // suggestion for new resources, never a runtime fallback
	ID              string                `json:"id"`
	Name            string                `json:"name"`
	AccessTypes     []Named               `json:"access_types"`
	Attributes      []AttributeDefinition `json:"attributes"`
}

type Resource struct {
	OwnerAreaID           string                     `json:"owner_area_id,omitempty"`
	LayoutID              string                     `json:"layout_id,omitempty"`
	AccessLayoutIDs       map[string]string          `json:"access_layout_ids,omitempty"`
	ID                    string                     `json:"id"`
	Name                  string                     `json:"name"`
	CategoryID            string                     `json:"category_id"`
	ParentID              string                     `json:"parent_id,omitempty"`
	Requestable           bool                       `json:"requestable"`
	DisabledAccessTypeIDs []string                   `json:"disabled_access_type_ids,omitempty"`
	Attributes            map[string]json.RawMessage `json:"attributes,omitempty"`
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
	SubjectKind string `json:"subject_kind"` // person or group
	SubjectID   string `json:"subject_id"`
}

type Use struct {
	ID         string `json:"id"`
	ConsumerID string `json:"consumer_id"`
	ProviderID string `json:"provider_id"`
	Order      int    `json:"order,omitempty"` // 0 means not configured
}

type Parent struct {
	ResourceID string
	ParentID   string
}

// Replacement is an explicit person-to-person link used only by a task whose
// replacement template permits its kind. It does not replace an assignment.
type Replacement struct {
	ID                  string `json:"id"`
	PersonID            string `json:"person_id"`
	ReplacementPersonID string `json:"replacement_person_id"`
	Kind                string `json:"kind"` // delegate, manager or peer
}

type ReplacementTemplate struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Kinds []string `json:"kinds"` // priority order
}

// Graph is one versioned, self-contained catalog component. IDs are stable;
// names are display data.
type Graph struct {
	FormatVersion          int                   `json:"format_version"`
	PolicySemanticsVersion int                   `json:"policy_semantics_version,omitempty"`
	PurposeValues          []Named               `json:"purpose_values,omitempty"` // display names for existing request codes
	Categories             []Category            `json:"categories"`
	Resources              []Resource            `json:"resources"`
	People                 []Named               `json:"people"`
	Groups                 []Named               `json:"groups"`
	Roles                  []Named               `json:"roles"`
	Memberships            []Membership          `json:"memberships"`
	Assignments            []Assignment          `json:"assignments"`
	Uses                   []Use                 `json:"uses"`
	Replacements           []Replacement         `json:"replacements,omitempty"`
	ReplacementTemplates   []ReplacementTemplate `json:"replacement_templates,omitempty"`
	CommonStages           []CommonStage         `json:"common_stages,omitempty"`
	Layouts                []Layout              `json:"layouts,omitempty"`
	Policies               []Policy              `json:"policies,omitempty"`
}

// Catalog owns a parsed graph; callers cannot mutate its person universe or
// relationship list after validation.
type Catalog struct {
	graph             Graph
	personIDs         []string
	fingerprint       string
	resources         map[string]Resource
	categories        map[string]Category
	people, roles     map[string]bool
	assignments       map[[2]string][]Assignment
	memberships       map[[2]string][]Membership
	replacements      map[[2]string][]Replacement
	uses              map[string][]Use
	templates         map[string]ReplacementTemplate
	layouts           map[string]Layout
	policyNames       map[string]string
	groupMemberships  map[string][]Membership
	policyIndex       map[policyScope][]int
	resourceAncestors map[string][]string
}

func ParseGraph(data []byte) (*Catalog, error) {
	if err := jsoncheck.UniqueObjectKeys(data); err != nil {
		return nil, fmt.Errorf("decode catalog graph: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var graph Graph
	if err := decoder.Decode(&graph); err != nil {
		return nil, fmt.Errorf("decode catalog graph: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, errors.New("catalog graph has trailing JSON data")
	}
	if err := graph.Validate(); err != nil {
		return nil, err
	}
	people := make([]string, 0, len(graph.People))
	for _, person := range graph.People {
		people = append(people, person.ID)
	}
	sort.Strings(people)
	hash := sha256.Sum256(data)
	c := &Catalog{
		graph: graph, personIDs: people, fingerprint: hex.EncodeToString(hash[:]),
		resources: map[string]Resource{}, categories: map[string]Category{}, people: map[string]bool{}, roles: map[string]bool{},
		assignments: map[[2]string][]Assignment{}, memberships: map[[2]string][]Membership{}, groupMemberships: map[string][]Membership{},
		replacements: map[[2]string][]Replacement{}, uses: map[string][]Use{}, templates: map[string]ReplacementTemplate{},
		layouts: map[string]Layout{}, policyNames: map[string]string{},
	}
	for _, v := range graph.Resources {
		c.resources[v.ID] = v
	}
	for _, v := range graph.Categories {
		c.categories[v.ID] = v
	}
	for _, v := range graph.People {
		c.people[v.ID] = true
	}
	for _, v := range graph.Roles {
		c.roles[v.ID] = true
	}
	for _, v := range graph.Assignments {
		k := [2]string{v.ResourceID, v.RoleID}
		c.assignments[k] = append(c.assignments[k], v)
	}
	for _, v := range graph.Memberships {
		c.groupMemberships[v.GroupID] = append(c.groupMemberships[v.GroupID], v)
		k := [2]string{v.GroupID, v.PersonID}
		c.memberships[k] = append(c.memberships[k], v)
	}
	for _, v := range graph.Replacements {
		k := [2]string{v.PersonID, v.Kind}
		c.replacements[k] = append(c.replacements[k], v)
	}
	for _, v := range graph.Uses {
		c.uses[v.ProviderID] = append(c.uses[v.ProviderID], v)
	}
	for _, v := range graph.ReplacementTemplates {
		c.templates[v.ID] = v
	}
	for _, v := range graph.Layouts {
		c.layouts[v.ID] = v
	}
	for _, v := range graph.Policies {
		c.policyNames[v.ID] = v.Name
	}
	c.buildResourceAncestors()
	c.buildPolicyIndex()
	return c, nil
}

// RequestableResourceIDs preserves catalog order only for cache warm-up.
// Route ordering remains controlled by layouts and explicit uses positions.
func (catalog *Catalog) RequestableResourceIDs() []string {
	var ids []string
	for _, resource := range catalog.graph.Resources {
		if resource.Requestable {
			ids = append(ids, resource.ID)
		}
	}
	return ids
}

// PersonIDs returns a copy of the complete person universe of this snapshot.
func (catalog *Catalog) PersonIDs() []string {
	return append([]string(nil), catalog.personIDs...)
}

func (catalog *Catalog) Fingerprint() string        { return catalog.fingerprint }
func (catalog *Catalog) HasPerson(id string) bool   { return catalog.people[id] }
func (catalog *Catalog) HasResource(id string) bool { _, ok := catalog.resources[id]; return ok }
func (catalog *Catalog) HasRole(id string) bool     { return catalog.roles[id] }
func (catalog *Catalog) AssignmentsFor(resource, role string) []Assignment {
	return append([]Assignment(nil), catalog.assignments[[2]string{resource, role}]...)
}
func (catalog *Catalog) GroupMemberships(group string) []Membership {
	return append([]Membership(nil), catalog.groupMemberships[group]...)
}
func (catalog *Catalog) MembershipsFor(group, person string) []Membership {
	return append([]Membership(nil), catalog.memberships[[2]string{group, person}]...)
}
func (catalog *Catalog) ReplacementsFor(person, kind string) []Replacement {
	return append([]Replacement(nil), catalog.replacements[[2]string{person, kind}]...)
}
func (catalog *Catalog) Layout(id string) (Layout, bool) {
	v, ok := catalog.layouts[id]
	return cloneLayout(v), ok
}
func (catalog *Catalog) PolicyName(id string) string { return catalog.policyNames[id] }

// HasAssignment distinguishes a known role with no assignment from an
// assignment whose people are absent or unavailable later in the route.
func (catalog *Catalog) HasAssignment(resourceID, roleID string) bool {
	return len(catalog.assignments[[2]string{resourceID, roleID}]) > 0
}

// CheckRequestedAccess applies only the target node's flag and category
// access types. Selecting a parent never includes or enables descendants.
func (catalog *Catalog) CheckRequestedAccess(resourceID, accessTypeID string) error {
	target, ok := catalog.resources[resourceID]
	if !ok {
		return fmt.Errorf("resource %q: %w", resourceID, ErrUnknownResource)
	}
	if !target.Requestable {
		return fmt.Errorf("resource %q: %w", resourceID, ErrResourceNotRequestable)
	}
	for _, disabledID := range target.DisabledAccessTypeIDs {
		if disabledID == accessTypeID {
			return fmt.Errorf("resource %q access %q: %w", resourceID, accessTypeID, ErrAccessTypeUnavailable)
		}
	}
	for _, access := range catalog.categories[target.CategoryID].AccessTypes {
		if access.ID == accessTypeID {
			return nil
		}
	}
	return fmt.Errorf("resource %q access %q: %w", resourceID, accessTypeID, ErrAccessTypeUnavailable)
}

// Relationship facts are returned as copies for projection into OpenFGA.
func (catalog *Catalog) Parents() []Parent {
	var parents []Parent
	for _, resource := range catalog.graph.Resources {
		if resource.ParentID != "" {
			parents = append(parents, Parent{ResourceID: resource.ID, ParentID: resource.ParentID})
		}
	}
	return parents
}

func (catalog *Catalog) Memberships() []Membership {
	return append([]Membership(nil), catalog.graph.Memberships...)
}

func (catalog *Catalog) Assignments() []Assignment {
	return append([]Assignment(nil), catalog.graph.Assignments...)
}

func (catalog *Catalog) Uses() []Use {
	return append([]Use(nil), catalog.graph.Uses...)
}

func (catalog *Catalog) Replacements() []Replacement {
	return append([]Replacement(nil), catalog.graph.Replacements...)
}

func (catalog *Catalog) ReplacementTemplate(id string) (ReplacementTemplate, bool) {
	v, ok := catalog.templates[id]
	v.Kinds = append([]string(nil), v.Kinds...)
	return v, ok
}

// UsingResources returns every direct consumer of providerID in explicit
// order. One consumer needs no relative order; two or more must all have
// distinct positive positions. No UID-order fallback is used.
func (catalog *Catalog) UsingResources(providerID string) ([]string, error) {
	if !catalog.HasResource(providerID) {
		return nil, fmt.Errorf("resource %q: %w", providerID, ErrUnknownResource)
	}
	uses := append([]Use(nil), catalog.uses[providerID]...)
	if len(uses) > 1 {
		orders := make(map[int]bool, len(uses))
		for _, use := range uses {
			if use.Order == 0 || orders[use.Order] {
				return nil, fmt.Errorf("resource %q: %w", providerID, ErrUsingResourceOrderUndefined)
			}
			orders[use.Order] = true
		}
	}
	sort.Slice(uses, func(i, j int) bool { return uses[i].Order < uses[j].Order })
	consumers := make([]string, len(uses))
	for i, use := range uses {
		consumers[i] = use.ConsumerID
	}
	return consumers, nil
}

func validID(value string) bool {
	return value != "" && value == strings.TrimSpace(value)
}

func namedIndex(kind string, items []Named) (map[string]bool, error) {
	index := make(map[string]bool, len(items))
	for _, item := range items {
		if !validID(item.ID) || strings.TrimSpace(item.Name) == "" {
			return nil, fmt.Errorf("%s has empty or invalid ID/name", kind)
		}
		if index[item.ID] {
			return nil, fmt.Errorf("duplicate %s %q", kind, item.ID)
		}
		index[item.ID] = true
	}
	return index, nil
}

func validAttributeValue(kind string, value json.RawMessage) bool {
	value = bytes.TrimSpace(value)
	if len(value) == 0 || !json.Valid(value) {
		return false
	}
	switch kind {
	case "string":
		var decoded string
		return value[0] == '"' && json.Unmarshal(value, &decoded) == nil
	case "integer":
		number, err := strconv.ParseInt(string(value), 10, 64)
		return err == nil && number >= -MaxSafeInteger && number <= MaxSafeInteger
	case "boolean":
		return string(value) == "true" || string(value) == "false"
	default:
		return false
	}
}
