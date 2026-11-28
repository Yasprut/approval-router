package catalog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strings"
)

func extendedCondition(kind string) bool {
	switch kind {
	case "access_in", "purpose_in", "duration_gte", "duration_lte", "resource_attr_in", "resource_attr_gte", "resource_attr_lte", "resource_attr_present", "resource_attr_absent":
		return true
	}
	return false
}
func validateExtendedCondition(c Condition, scope string, categories map[string]Category, accesses map[string]bool, attributes map[string]map[string]bool) error {
	isAttribute := strings.HasPrefix(c.Kind, "resource_attr_")
	if !isAttribute && c.Attribute != "" {
		return fmt.Errorf("condition %q cannot have an attribute", c.Kind)
	}
	kinds := attributes[c.Attribute]
	if isAttribute {
		if scope != "" {
			kinds = nil
			for _, a := range categories[scope].Attributes {
				if a.ID == c.Attribute {
					kinds = map[string]bool{a.Kind: true}
				}
			}
		}
		if !validID(c.Attribute) || len(kinds) == 0 {
			return fmt.Errorf("condition refers to unknown attribute %q", c.Attribute)
		}
	}
	switch c.Kind {
	case "resource_attr_present", "resource_attr_absent":
		if !bytes.Equal(bytes.TrimSpace(c.Value), []byte("null")) {
			return fmt.Errorf("condition %q takes null, not a comparison value", c.Kind)
		}
	case "duration_gte", "duration_lte":
		var n int64
		if bytes.Equal(bytes.TrimSpace(c.Value), []byte("null")) || json.Unmarshal(c.Value, &n) != nil || n < 0 || n > math.MaxUint32 {
			return fmt.Errorf("condition %q requires integer in duration range", c.Kind)
		}
	case "resource_attr_gte", "resource_attr_lte":
		if !kinds["integer"] || !validAttributeValue("integer", c.Value) {
			return fmt.Errorf("condition %q requires integer attribute and value in safe range", c.Kind)
		}
	case "access_in", "purpose_in", "resource_attr_in":
		var values []string
		if json.Unmarshal(c.Value, &values) != nil || len(values) == 0 || len(values) > 32 {
			return fmt.Errorf("condition %q requires 1 to 32 string values", c.Kind)
		}
		if c.Kind == "resource_attr_in" && !kinds["string"] {
			return fmt.Errorf("condition %q requires string attribute", c.Kind)
		}
		seen := map[string]bool{}
		for _, v := range values {
			if seen[v] || (c.Kind != "resource_attr_in" && strings.TrimSpace(v) == "") {
				return fmt.Errorf("condition %q has empty or duplicate value", c.Kind)
			}
			seen[v] = true
			if c.Kind == "access_in" {
				if !accesses[v] {
					return fmt.Errorf("unknown access type %q", v)
				}
				if scope != "" {
					found := false
					for _, a := range categories[scope].AccessTypes {
						found = found || a.ID == v
					}
					if !found {
						return fmt.Errorf("access type %q unavailable in category %q", v, scope)
					}
				}
			}
		}
	}
	return nil
}
