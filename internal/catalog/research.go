package catalog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	"approvalrouter/internal/jsoncheck"
)

// ParseResearchGraph validates catalog facts but permits unfinished policy
// actions. Its result is for condition research only, never preparation or
// publication. Each item's conditions still need ValidateResearchConditions.
func ParseResearchGraph(data []byte) (*Catalog, Graph, error) {
	if err := jsoncheck.UniqueObjectKeys(data); err != nil {
		return nil, Graph{}, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var graph Graph
	if err := decoder.Decode(&graph); err != nil {
		return nil, Graph{}, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, Graph{}, fmt.Errorf("catalog research has trailing JSON")
	}
	facts := graph
	// Research validates facts independently of unfinished layout definitions.
	facts.Resources = append([]Resource(nil), graph.Resources...)
	for i := range facts.Resources {
		facts.Resources[i].LayoutID = ""
		facts.Resources[i].AccessLayoutIDs = nil
	}
	facts.Categories = append([]Category(nil), graph.Categories...)
	for i := range facts.Categories {
		facts.Categories[i].DefaultLayoutID = ""
	}
	facts.Policies, facts.Layouts, facts.CommonStages = nil, nil, nil
	encoded, err := json.Marshal(facts)
	if err != nil {
		return nil, Graph{}, err
	}
	parsed, err := ParseGraph(encoded)
	return parsed, graph, err
}

func (catalog *Catalog) ValidateResearchConditions(conditions []Condition) error {
	accesses := map[string]bool{}
	attributes := map[string]map[string]bool{}
	for _, category := range catalog.categories {
		for _, access := range category.AccessTypes {
			accesses[access.ID] = true
		}
		for _, attribute := range category.Attributes {
			if attributes[attribute.ID] == nil {
				attributes[attribute.ID] = map[string]bool{}
			}
			attributes[attribute.ID][attribute.Kind] = true
		}
	}
	return validateConditions(catalog.graph.PolicySemanticsVersion, conditions, catalog.categories, catalog.resources, accesses, attributes)
}
