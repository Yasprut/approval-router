package openfga

import (
	"encoding/json"

	"approvalrouter/internal/catalog"
)

// Business categories and roles are catalog data: adding either does not
// change these technical OpenFGA object/relation types.
const graphModelJSON = `{
  "schema_version": "1.1",
  "type_definitions": [
    {"type":"user","relations":{"delegate":{"this":{}},"manager":{"this":{}},"peer":{"this":{}}},"metadata":{"relations":{"delegate":{"directly_related_user_types":[{"type":"user"}]},"manager":{"directly_related_user_types":[{"type":"user"}]},"peer":{"directly_related_user_types":[{"type":"user"}]}}}},
    {"type":"group","relations":{"member":{"this":{}}},"metadata":{"relations":{"member":{"directly_related_user_types":[{"type":"user"}]}}}},
    {"type":"role_binding","relations":{"assignee":{"this":{}}},"metadata":{"relations":{"assignee":{"directly_related_user_types":[{"type":"user"},{"type":"group","relation":"member"}]}}}},
    {"type":"resource","relations":{"parent":{"this":{}},"uses":{"this":{}}},"metadata":{"relations":{"parent":{"directly_related_user_types":[{"type":"resource"}]},"uses":{"directly_related_user_types":[{"type":"resource"}]}}}}
  ]
}`

// BuildGraphProjection derives every supported relationship tuple from one
// validated graph. The catalog remains the source of truth; OpenFGA receives
// only a versioned, reproducible view of these facts.
func BuildGraphProjection(name string, graph *catalog.Catalog) (Projection, error) {
	if name == "" || graph == nil {
		return Projection{}, ErrInvalidProjection
	}
	projection := Projection{Name: name, Model: json.RawMessage(graphModelJSON)}
	for _, parent := range graph.Parents() {
		projection.Tuples = append(projection.Tuples, Tuple{
			Object: "resource:" + encodedUID(parent.ResourceID), Relation: "parent",
			User: "resource:" + encodedUID(parent.ParentID),
		})
	}
	for _, membership := range graph.Memberships() {
		projection.Tuples = append(projection.Tuples, Tuple{
			Object: "group:" + encodedUID(membership.GroupID), Relation: "member",
			User: "user:" + encodedUID(membership.PersonID),
		})
	}
	for _, assignment := range graph.Assignments() {
		subject := "user:" + encodedUID(assignment.SubjectID)
		if assignment.SubjectKind == "group" {
			subject = "group:" + encodedUID(assignment.SubjectID) + "#member"
		}
		projection.Tuples = append(projection.Tuples, Tuple{
			Object:   "role_binding:" + RoleBindingID(assignment.ResourceID, assignment.RoleID),
			Relation: "assignee", User: subject,
		})
	}
	for _, use := range graph.Uses() {
		projection.Tuples = append(projection.Tuples, Tuple{
			Object: "resource:" + encodedUID(use.ConsumerID), Relation: "uses",
			User: "resource:" + encodedUID(use.ProviderID),
		})
	}
	for _, replacement := range graph.Replacements() {
		projection.Tuples = append(projection.Tuples, Tuple{
			Object: "user:" + encodedUID(replacement.PersonID), Relation: replacement.Kind,
			User: "user:" + encodedUID(replacement.ReplacementPersonID),
		})
	}
	return projection, nil
}
