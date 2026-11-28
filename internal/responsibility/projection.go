package responsibility

import (
	"encoding/json"
	"fmt"
	"reflect"
)

type RelatedResource struct {
	ID       string `json:"id"`
	LocalID  string `json:"local_resource_id"`
	Name     string `json:"name"`
	AreaID   string `json:"area_id"`
	Relation string `json:"relation"`
}
type Projection struct {
	Graph    Graph               `json:"graph"`
	Readonly map[string][]string `json:"readonly"`
	Opaque   map[string][]string `json:"opaque"`
	Related  []RelatedResource   `json:"related_resources"`
	Areas    []Area              `json:"areas"`
}

func (c Config) EntityOwner(g Graph, key, id string) string {
	owner := c.Owner(key, id)
	if owner == System {
		row := index(g, key)[id]
		if a := ID(row, "owner_area_id"); a != "" {
			return a
		}
	}
	return owner
}

// Only the necessary ancestor skeleton and definitions accompany readable
// resources. External uses endpoints are opaque stubs, never a readable branch.
func (c Config) Project(account string, g Graph) Projection {
	out := Projection{Graph: Graph{}, Readonly: map[string][]string{}, Opaque: map[string][]string{}, Related: []RelatedResource{}, Areas: []Area{}}
	if c.Chief(account) {
		out.Graph = g
		out.Areas = c.Areas
		return out
	}
	for _, a := range c.Areas {
		if c.Can(account, a.ID, "view") {
			out.Areas = append(out.Areas, a)
		}
	}
	keep := map[string]map[string]bool{}
	readonly := map[string]map[string]bool{}
	add := func(key, id string, ro bool) {
		if id == "" {
			return
		}
		if keep[key] == nil {
			keep[key] = map[string]bool{}
			readonly[key] = map[string]bool{}
		}
		keep[key][id] = true
		if ro {
			readonly[key][id] = true
		}
	}
	resources := index(g, "resources")
	visible := map[string]bool{}
	for id := range resources {
		if c.Can(account, c.ResourceArea(g, id), "view") {
			visible[id] = true
			add("resources", id, false)
		}
	}
	for id := range visible {
		cursor := ID(resources[id], "parent_id")
		for n := 0; cursor != "" && n <= len(resources); n++ {
			if !visible[cursor] {
				add("resources", cursor, true)
			}
			cursor = ID(resources[cursor], "parent_id")
		}
	}
	for _, p := range Rows(g, "policies") {
		show := false
		for _, r := range c.PolicyResources(g, p) {
			show = show || visible[r]
		}
		owner := c.EntityOwner(g, "policies", ID(p, "id"))
		show = show || c.Can(account, owner, "view")
		if show {
			add("policies", ID(p, "id"), !c.Can(account, owner, "edit") || p["protected"] == true)
			for _, t := range list(p["tasks"]) {
				task, _ := t.(map[string]any)
				add("roles", ID(task, "role_id"), true)
				add("replacement_templates", ID(task, "replacement_template_id"), true)
			}
		}
	}
	for _, a := range Rows(g, "assignments") {
		if visible[ID(a, "resource_id")] {
			add("assignments", ID(a, "id"), false)
			add("roles", ID(a, "role_id"), true)
			if ID(a, "subject_kind") == "group" {
				add("groups", ID(a, "subject_id"), !c.Can(account, c.EntityOwner(g, "groups", ID(a, "subject_id")), "edit"))
			} else {
				add("people", ID(a, "subject_id"), true)
			}
		}
	}
	for _, u := range Rows(g, "uses") {
		consumer, provider := ID(u, "consumer_id"), ID(u, "provider_id")
		if visible[consumer] && visible[provider] {
			add("uses", ID(u, "id"), false)
			continue
		}
		local, external, relation := provider, consumer, "использует ваш ресурс"
		if visible[consumer] {
			local, external, relation = consumer, provider, "используется вашим ресурсом"
		}
		if !visible[local] || visible[external] || !c.Can(account, c.ResourceArea(g, local), "related") {
			continue
		}
		name := "Внешняя система"
		area := c.ResourceArea(g, external)
		for _, a := range c.Areas {
			if a.ID == area && a.ExposeName {
				name = ID(resources[external], "name")
			}
		}
		out.Related = append(out.Related, RelatedResource{ID: external, LocalID: local, Name: name, AreaID: area, Relation: relation})
		add("resources", external, true)
		add("uses", ID(u, "id"), true)
	}
	for _, key := range []string{"people", "groups", "roles", "replacement_templates"} {
		for _, row := range Rows(g, key) {
			id := ID(row, "id")
			if c.Can(account, c.EntityOwner(g, key, id), "view") || c.ReferenceAllowed(account, key, id) {
				add(key, id, key != "groups" || !c.Can(account, c.EntityOwner(g, key, id), "edit"))
			}
		}
	}
	for _, m := range Rows(g, "memberships") {
		if keep["groups"][ID(m, "group_id")] {
			add("memberships", ID(m, "id"), !c.Can(account, c.EntityOwner(g, "groups", ID(m, "group_id")), "edit"))
			add("people", ID(m, "person_id"), true)
		}
	}
	for _, r := range Rows(g, "replacements") {
		if keep["people"][ID(r, "person_id")] {
			add("replacements", ID(r, "id"), true)
			add("people", ID(r, "replacement_person_id"), true)
		}
	}
	for _, r := range Rows(g, "resources") {
		if !visible[ID(r, "id")] {
			continue
		}
		add("categories", ID(r, "category_id"), !c.Can(account, c.EntityOwner(g, "categories", ID(r, "category_id")), "edit"))
		add("layouts", ID(r, "layout_id"), !c.Can(account, c.EntityOwner(g, "layouts", ID(r, "layout_id")), "edit"))
		variants, _ := r["access_layout_ids"].(map[string]any)
		for _, v := range variants {
			if id, ok := v.(string); ok {
				add("layouts", id, !c.Can(account, c.EntityOwner(g, "layouts", id), "edit"))
			}
		}
	}
	for _, category := range Rows(g, "categories") {
		id := ID(category, "id")
		owner := c.EntityOwner(g, "categories", id)
		allowed := c.Can(account, owner, "view")
		for resource := range visible {
			allowed = allowed || c.CategoryAllowedIn(g, account, id, c.ResourceArea(g, resource))
		}
		if allowed {
			add("categories", id, !c.Can(account, owner, "edit"))
		}
		if keep["categories"][id] {
			add("layouts", ID(category, "default_layout_id"), true)
		}
	}
	for _, layout := range Rows(g, "layouts") {
		id := ID(layout, "id")
		if c.Can(account, c.EntityOwner(g, "layouts", id), "view") {
			add("layouts", id, !c.Can(account, c.EntityOwner(g, "layouts", id), "edit"))
		}
	}
	for _, p := range Rows(g, "policies") {
		if !keep["policies"][ID(p, "id")] {
			continue
		}
		for _, t := range list(p["tasks"]) {
			task, _ := t.(map[string]any)
			pos := ID(task, "position")
			for _, s := range Rows(g, "common_stages") {
				if ID(s, "id") == pos {
					add("common_stages", pos, true)
				}
			}
		}
	}
	// Shared display values are not authority and expose no unrelated resources.
	for _, v := range Rows(g, "purpose_values") {
		add("purpose_values", ID(v, "id"), true)
	}
	for _, key := range sortedKeys(g) {
		value := g[key]
		if _, ok := value.([]any); !ok {
			out.Graph[key] = value
			continue
		}
		rows := []any{}
		for _, row := range Rows(g, key) {
			id := ID(row, "id")
			if !keep[key][id] {
				continue
			}
			if readonly[key][id] {
				out.Readonly[key] = append(out.Readonly[key], id)
			}
			if key == "resources" && !visible[id] { // The ID is required to preserve references, not permission to fetch.
				out.Opaque["resources"] = append(out.Opaque["resources"], id)
				stub := map[string]any{"id": id, "name": "Внешний структурный узел", "category_id": ID(row, "category_id"), "requestable": false}
				rows = append(rows, stub)
			} else {
				rows = append(rows, row)
			}
		}
		out.Graph[key] = rows
	}
	// Stub categories provide only shape validation, never outside attributes.
	cats := index(out.Graph, "categories")
	for _, r := range Rows(out.Graph, "resources") {
		id := ID(r, "category_id")
		if cats[id] == nil {
			row := map[string]any{"id": id, "name": "Внешний справочник", "access_types": []any{}, "attributes": []any{}}
			out.Graph["categories"] = append(list(out.Graph["categories"]), row)
			out.Readonly["categories"] = append(out.Readonly["categories"], id)
			out.Opaque["categories"] = append(out.Opaque["categories"], id)
			cats[id] = row
		}
	}
	return out
}

// ApplyView replaces only changed visible records. Hidden records and opaque
// skeletons are preserved; guessed hidden IDs and top-level changes are denied.
func (c Config) ApplyView(account string, full Graph, submitted Graph) (Graph, error) {
	if c.Chief(account) {
		return submitted, nil
	}
	view := c.Project(account, full)
	out := Graph{}
	for k, v := range full {
		out[k] = v
	}
	for key := range submitted {
		if _, ok := full[key]; !ok {
			return nil, ErrDenied
		}
	}
	for key := range full {
		if reflect.DeepEqual(view.Graph[key], submitted[key]) {
			continue
		}
		_, array := full[key].([]any)
		if !array {
			return nil, ErrDenied
		}
		old, new, all := index(view.Graph, key), index(submitted, key), index(full, key)
		ro := map[string]bool{}
		for _, id := range view.Readonly[key] {
			ro[id] = true
		}
		for id, row := range new {
			if old[id] == nil && all[id] != nil {
				return nil, ErrDenied
			}
			if ro[id] && !reflect.DeepEqual(old[id], row) {
				return nil, fmt.Errorf("%w: запись доступна только для чтения", ErrDenied)
			}
		}
		for id := range old {
			if ro[id] && new[id] == nil {
				return nil, ErrDenied
			}
		}
		rows := []any{}
		for _, row := range Rows(full, key) {
			id := ID(row, "id")
			if old[id] == nil || reflect.DeepEqual(old[id], new[id]) {
				rows = append(rows, row)
			} else if new[id] != nil {
				rows = append(rows, new[id])
			}
		}
		for _, row := range Rows(submitted, key) {
			if all[ID(row, "id")] == nil {
				rows = append(rows, row)
			}
		}
		out[key] = rows
	}
	if err := c.AuthorizeEdit(account, full, out); err != nil {
		return nil, err
	}
	return out, nil
}
func Encode(g Graph) []byte { data, _ := json.Marshal(g); return data }
