package spikefixture

import "fmt"

type AttributeChange struct {
	ResourceID string `json:"resource_id"`
	Attribute  string `json:"attribute"`
	Value      string `json:"value"`
}

type PublicationObservation struct {
	ActiveCaseID  string `json:"active_case_id"`
	PreviewCaseID string `json:"preview_case_id"`
}

// PublicationExample describes the same request against two immutable snapshots.
// It is an experiment fixture, not a catalog mutation API.
type PublicationExample struct {
	Status                     string                 `json:"status"`
	BaseSnapshotID             string                 `json:"base_snapshot_id"`
	DraftSnapshotID            string                 `json:"draft_snapshot_id"`
	RemoveAssignmentIDs        []string               `json:"remove_assignment_ids"`
	SetResourceAttributes      []AttributeChange      `json:"set_resource_attributes"`
	ExpectedDuringDraft        PublicationObservation `json:"expected_during_draft"`
	ExpectedAfterPublish       PublicationObservation `json:"expected_after_publish"`
	ExpectedAfterFailedPrepare PublicationObservation `json:"expected_after_failed_prepare"`
}

func LoadPublication(path string, graph Graph, routes RouteExamples) (PublicationExample, error) {
	var example PublicationExample
	if err := decodeFile(path, &example); err != nil {
		return PublicationExample{}, err
	}
	if err := ValidatePublication(example, graph, routes); err != nil {
		return PublicationExample{}, err
	}
	return example, nil
}

func ValidatePublication(example PublicationExample, graph Graph, routes RouteExamples) error {
	if example.BaseSnapshotID == "" || example.BaseSnapshotID != routes.BaseSnapshotID || example.DraftSnapshotID == "" || example.DraftSnapshotID == example.BaseSnapshotID {
		return fmt.Errorf("publication example has invalid snapshot IDs")
	}
	assignments := make(map[string]bool, len(graph.Assignments))
	for _, assignment := range graph.Assignments {
		assignments[assignment.ID] = true
	}
	if len(example.RemoveAssignmentIDs) == 0 && len(example.SetResourceAttributes) == 0 {
		return fmt.Errorf("publication example has no draft changes")
	}
	if err := uniqueNonempty(example.RemoveAssignmentIDs); err != nil {
		return fmt.Errorf("invalid removed assignments: %w", err)
	}
	for _, id := range example.RemoveAssignmentIDs {
		if !assignments[id] {
			return fmt.Errorf("draft removes unknown assignment %q", id)
		}
	}
	resources := make(map[string]Resource, len(graph.Resources))
	for _, resource := range graph.Resources {
		resources[resource.ID] = resource
	}
	changedAttributes := make(map[string]bool)
	for _, change := range example.SetResourceAttributes {
		resource, exists := resources[change.ResourceID]
		key := change.ResourceID + "\x00" + change.Attribute
		if !exists || change.Attribute == "" || change.Value == "" || changedAttributes[key] || resource.Attributes[change.Attribute] == change.Value {
			return fmt.Errorf("invalid draft attribute change for resource %q", change.ResourceID)
		}
		changedAttributes[key] = true
	}
	cases := make(map[string]RouteCase, len(routes.Cases))
	for _, route := range routes.Cases {
		cases[route.ID] = route
	}
	before, exists := cases[example.ExpectedDuringDraft.ActiveCaseID]
	if !exists || before.SnapshotID != "" {
		return fmt.Errorf("publication example has no base active case")
	}
	draft, exists := cases[example.ExpectedDuringDraft.PreviewCaseID]
	if !exists || draft.SnapshotID != example.DraftSnapshotID || draft.Request != before.Request {
		return fmt.Errorf("publication example has no matching draft preview case")
	}
	if example.ExpectedAfterPublish.ActiveCaseID != draft.ID || example.ExpectedAfterPublish.PreviewCaseID != "" ||
		example.ExpectedAfterFailedPrepare.ActiveCaseID != before.ID || example.ExpectedAfterFailedPrepare.PreviewCaseID != "" {
		return fmt.Errorf("publication example has inconsistent activation or failure expectations")
	}
	return nil
}
