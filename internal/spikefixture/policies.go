package spikefixture

import (
	"encoding/json"
	"fmt"
)

type LayoutFixture struct {
	ID         string            `json:"id"`
	Conditions []json.RawMessage `json:"conditions"`
	Positions  []string          `json:"positions"`
}

type PolicyTaskFixture struct {
	Position string `json:"position"`
	Source   string `json:"source"`
	RoleID   string `json:"role_id"`
	Mode     string `json:"mode"`
}

type PolicyFixture struct {
	ID         string              `json:"id"`
	Conditions []json.RawMessage   `json:"conditions"`
	Tasks      []PolicyTaskFixture `json:"tasks"`
}

type PolicyInventory struct {
	Spike struct {
		Layouts  []LayoutFixture `json:"layouts"`
		Policies []PolicyFixture `json:"policies"`
	} `json:"spike"`
}

// ValidateRoutePolicyReferences checks fixture references, not policy matching.
// The Rego experiment remains responsible for deciding which policies apply.
func ValidateRoutePolicyReferences(routes RouteExamples, layouts map[string][]string, policies map[string][]string) error {
	for _, route := range routes.Cases {
		if route.SelectedLayoutID == "" {
			continue
		}
		positions, exists := layouts[route.SelectedLayoutID]
		if !exists {
			return fmt.Errorf("route case %q has unknown layout %q", route.ID, route.SelectedLayoutID)
		}
		available := make(map[string]bool, len(positions))
		for _, position := range positions {
			available[position] = true
		}
		for _, policyID := range route.MatchingPolicyIDs {
			taskPositions, exists := policies[policyID]
			if !exists {
				return fmt.Errorf("route case %q has unknown policy %q", route.ID, policyID)
			}
			for _, position := range taskPositions {
				if !available[position] {
					return fmt.Errorf("route case %q has no position %q for policy %q", route.ID, position, policyID)
				}
			}
		}
	}
	return nil
}

func LoadPolicyInventory(path string, graph Graph) (map[string][]string, map[string][]string, error) {
	var inventory PolicyInventory
	if err := decodeFile(path, &inventory); err != nil {
		return nil, nil, err
	}
	roles := make(map[string]bool, len(graph.Roles))
	for _, role := range graph.Roles {
		roles[role.ID] = true
	}
	layouts := make(map[string][]string, len(inventory.Spike.Layouts))
	for _, layout := range inventory.Spike.Layouts {
		if layout.ID == "" || len(layout.Positions) == 0 {
			return nil, nil, fmt.Errorf("policy fixture has an invalid layout")
		}
		if _, exists := layouts[layout.ID]; exists {
			return nil, nil, fmt.Errorf("duplicate layout %q", layout.ID)
		}
		if err := uniqueNonempty(layout.Positions); err != nil {
			return nil, nil, fmt.Errorf("layout %q: %w", layout.ID, err)
		}
		layouts[layout.ID] = layout.Positions
	}
	policies := make(map[string][]string, len(inventory.Spike.Policies))
	for _, policy := range inventory.Spike.Policies {
		if policy.ID == "" || len(policy.Tasks) == 0 {
			return nil, nil, fmt.Errorf("policy fixture has an invalid policy")
		}
		if _, exists := policies[policy.ID]; exists {
			return nil, nil, fmt.Errorf("duplicate policy %q", policy.ID)
		}
		positions := make([]string, 0, len(policy.Tasks))
		for _, task := range policy.Tasks {
			if task.Position == "" || !roles[task.RoleID] {
				return nil, nil, fmt.Errorf("policy %q has invalid task reference", policy.ID)
			}
			positions = append(positions, task.Position)
		}
		policies[policy.ID] = positions
	}
	return layouts, policies, nil
}
