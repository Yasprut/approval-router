package catalog

import (
	"encoding/json"
	"fmt"
)

func (a AttributeDefinition) acceptsOption(raw json.RawMessage) bool {
	if !a.RestrictValues {
		return true
	}
	var value string
	if json.Unmarshal(raw, &value) != nil {
		return false
	}
	for _, option := range a.Values {
		if option.ID == value {
			return true
		}
	}
	return false
}

// General policies may use an attribute shared by several categories. A
// comparison must be possible in at least one definition in its explicit scope.
func validateAttributeOptions(c Condition, scope string, categories map[string]Category) error {
	var values []string
	switch c.Kind {
	case "resource_attr_eq":
		var value string
		if json.Unmarshal(c.Value, &value) != nil {
			return nil
		}
		values = []string{value}
	case "resource_attr_in":
		if json.Unmarshal(c.Value, &values) != nil {
			return nil
		}
	default:
		return nil
	}
	found := false
	for _, category := range categories {
		if scope != "" && category.ID != scope {
			continue
		}
		for _, attribute := range category.Attributes {
			if attribute.ID != c.Attribute || attribute.Kind != "string" {
				continue
			}
			found = true
			valid := true
			for _, value := range values {
				raw, _ := json.Marshal(value)
				valid = valid && attribute.acceptsOption(raw)
			}
			if valid {
				return nil
			}
		}
	}
	if found {
		return fmt.Errorf("condition attribute %q value is outside its restricted list", c.Attribute)
	}
	return nil // Unknown attributes and malformed types are reported by the main validator.
}
