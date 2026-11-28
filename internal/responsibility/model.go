// Package responsibility controls cabinet authority independently of the
// business graph. Graph edits cannot grant their author administrative access.
package responsibility

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
)

var ErrDenied = errors.New("нет полномочий в этой области")

const System = "system"

type Area struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	ParentID   string `json:"parent_id,omitempty"`
	RootID     string `json:"root_id"`
	ExposeName bool   `json:"expose_name"`
}
type Grant struct {
	AccountID   string `json:"account_id"`
	AreaID      string `json:"area_id"`
	Descendants bool   `json:"descendants"`
	View        bool   `json:"view"`
	Edit        bool   `json:"edit"`
	Review      bool   `json:"review"`
	Publish     bool   `json:"publish"`
	Delegate    bool   `json:"delegate"`
	Related     bool   `json:"related"`
}
type ReferenceAccess struct {
	Collection string `json:"collection"`
	ID         string `json:"id"`
	AreaID     string `json:"area_id"`
}
type CategoryAccess struct {
	Descendants bool   `json:"descendants"`
	CategoryID  string `json:"category_id"`
	AreaID      string `json:"area_id"`
}
type Config struct {
	Enabled         bool                         `json:"enabled"`
	Chiefs          []string                     `json:"chiefs"`
	Areas           []Area                       `json:"areas"`
	Grants          []Grant                      `json:"grants"`
	Owners          map[string]map[string]string `json:"owners"`
	ReferenceAccess []ReferenceAccess            `json:"reference_access,omitempty"`
	CategoryAccess  []CategoryAccess             `json:"category_access"`
}
type Document struct {
	Revision int64  `json:"revision"`
	Config   Config `json:"config"`
}

func (c Config) Chief(account string) bool {
	for _, id := range c.Chiefs {
		if id == account {
			return true
		}
	}
	return false
}
func (c Config) Within(area, ancestor string) bool {
	for n := 0; n <= len(c.Areas); n++ {
		if area == ancestor {
			return true
		}
		next := ""
		for _, a := range c.Areas {
			if a.ID == area {
				next = a.ParentID
				break
			}
		}
		if next == "" {
			return false
		}
		area = next
	}
	return false
}
func (c Config) Can(account, area, permission string) bool {
	if c.Chief(account) {
		return true
	}
	if area == System || area == "" {
		return false
	}
	for _, g := range c.Grants {
		if g.AccountID != account || !(g.AreaID == area || g.Descendants && c.Within(area, g.AreaID)) {
			continue
		}
		switch permission {
		case "view":
			if g.View {
				return true
			}
		case "edit":
			if g.Edit {
				return true
			}
		case "review":
			if g.Review {
				return true
			}
		case "publish":
			if g.Publish {
				return true
			}
		case "delegate":
			if g.Delegate {
				return true
			}
		case "related":
			if g.Related {
				return true
			}
		}
	}
	return false
}
func (c Config) Owner(collection, id string) string {
	if owner := c.Owners[collection][id]; owner != "" {
		return owner
	}
	return System
}
func (c Config) Validate() error {
	if !c.Enabled {
		return nil
	}
	if len(c.Chiefs) == 0 || len(c.Areas) > 256 || len(c.Grants) > 2048 {
		return errors.New("нужен главный администратор; превышен предел областей/полномочий")
	}
	seen := map[string]bool{}
	roots := map[string]bool{}
	for _, a := range c.Areas {
		if a.ID == "" || a.ID == System || a.Name == "" || a.RootID == "" || seen[a.ID] || roots[a.RootID] {
			return errors.New("некорректная или повторная область")
		}
		seen[a.ID] = true
		roots[a.RootID] = true
	}
	for _, a := range c.Areas {
		if a.ParentID != "" && !seen[a.ParentID] {
			return errors.New("неизвестная родительская область")
		}
		p := a.ParentID
		for n := 0; p != ""; n++ {
			if n >= len(c.Areas) || p == a.ID {
				return errors.New("цикл областей")
			}
			for _, other := range c.Areas {
				if other.ID == p {
					p = other.ParentID
					break
				}
			}
		}
	}
	keys := map[string]bool{}
	for _, g := range c.Grants {
		key := g.AccountID + ":" + g.AreaID
		if g.AccountID == "" || !seen[g.AreaID] || keys[key] || (g.Edit || g.Review || g.Publish || g.Delegate || g.Related) && !g.View || g.Publish && !g.Review {
			return errors.New("некорректные или повторные полномочия")
		}
		keys[key] = true
	}
	for _, owners := range c.Owners {
		for _, a := range owners {
			if a != System && !seen[a] {
				return errors.New("неизвестный владелец")
			}
		}
	}
	for _, a := range c.ReferenceAccess {
		if a.ID == "" || !seen[a.AreaID] || (a.Collection != "people" && a.Collection != "groups" && a.Collection != "roles" && a.Collection != "replacement_templates") {
			return errors.New("некорректное предоставление справочной записи")
		}
	}
	for _, a := range c.CategoryAccess {
		if a.CategoryID == "" || !seen[a.AreaID] {
			return errors.New("некорректное предоставление категории")
		}
	}
	return nil
}

// Delegation only changes grant rows below an explicitly delegated area. It
// cannot change ownership, chief accounts, shared definitions or its own grant.
func (c Config) AuthorizeConfigChange(account string, next Config, graphs ...Graph) error {
	if err := next.Validate(); err != nil {
		return err
	}
	if c.Chief(account) || !c.Enabled {
		return nil
	}
	before, after := c, next
	before.Grants = nil
	after.Grants = nil
	before.CategoryAccess = nil
	after.CategoryAccess = nil
	if !reflect.DeepEqual(before, after) {
		return ErrDenied
	}
	categoryOwner := func(id string) string {
		if len(graphs) > 0 {
			return c.EntityOwner(graphs[0], "categories", id)
		}
		return c.Owner("categories", id)
	}
	accesses := map[string]CategoryAccess{}
	for _, a := range c.CategoryAccess {
		accesses[a.CategoryID+":"+a.AreaID] = a
	}
	for _, a := range next.CategoryAccess {
		key := a.CategoryID + ":" + a.AreaID
		if reflect.DeepEqual(accesses[key], a) {
			delete(accesses, key)
			continue
		}
		if !c.Can(account, categoryOwner(a.CategoryID), "edit") || !c.Can(account, a.AreaID, "delegate") {
			return ErrDenied
		}
		if a.Descendants && !c.canDelegateDescendants(account, a.AreaID) {
			return ErrDenied
		}
		delete(accesses, key)
	}
	for _, a := range accesses {
		if !c.Can(account, categoryOwner(a.CategoryID), "edit") || !c.Can(account, a.AreaID, "delegate") {
			return ErrDenied
		}
	}
	old := map[string]Grant{}
	for _, g := range c.Grants {
		old[g.AccountID+":"+g.AreaID] = g
	}
	for _, g := range next.Grants {
		k := g.AccountID + ":" + g.AreaID
		if reflect.DeepEqual(old[k], g) {
			delete(old, k)
			continue
		}
		if g.AccountID == account || !c.Can(account, g.AreaID, "delegate") {
			return ErrDenied
		}
		for _, p := range []string{"view", "edit", "review", "publish", "delegate", "related"} {
			flag := map[string]bool{"view": g.View, "edit": g.Edit, "review": g.Review, "publish": g.Publish, "delegate": g.Delegate, "related": g.Related}[p]
			if flag && !c.Can(account, g.AreaID, p) {
				return ErrDenied
			}
		}
		if g.Descendants {
			if !c.canDelegateDescendants(account, g.AreaID) {
				return ErrDenied
			}
		}
		delete(old, k)
	}
	for _, g := range old {
		if g.AccountID == account || !c.Can(account, g.AreaID, "delegate") {
			return ErrDenied
		}
	}
	return nil
}
func (c Config) canDelegateDescendants(account, area string) bool {
	for _, own := range c.Grants {
		if own.AccountID == account && own.Delegate && own.Descendants && c.Within(area, own.AreaID) {
			return true
		}
	}
	return false
}
func (c Config) CategoryAllowed(account, category, area string) bool {
	if c.Chief(account) {
		return true
	}
	owner := c.Owner("categories", category)
	if owner == area {
		return true
	}
	for _, a := range c.CategoryAccess {
		if a.CategoryID == category && (a.AreaID == area || a.Descendants && c.Within(area, a.AreaID)) {
			return c.Can(account, area, "view")
		}
	}
	return false
}

type Graph map[string]any

func Parse(data []byte) (Graph, error) { var g Graph; err := json.Unmarshal(data, &g); return g, err }
func Rows(g Graph, key string) []map[string]any {
	rows := []map[string]any{}
	for _, raw := range list(g[key]) {
		if row, ok := raw.(map[string]any); ok {
			rows = append(rows, row)
		}
	}
	return rows
}
func list(v any) []any                         { a, _ := v.([]any); return a }
func ID(row map[string]any, key string) string { v, _ := row[key].(string); return v }
func index(g Graph, key string) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, r := range Rows(g, key) {
		out[ID(r, "id")] = r
	}
	return out
}
func (c Config) ResourceArea(g Graph, id string) string {
	resources := index(g, "resources")
	for n := 0; id != "" && n <= len(resources); n++ {
		if owner := c.Owners["resources"][id]; owner != "" {
			return owner
		}
		if owner := ID(resources[id], "owner_area_id"); owner != "" {
			return owner
		}
		for _, a := range c.Areas {
			if a.RootID == id {
				return a.ID
			}
		}
		id = ID(resources[id], "parent_id")
	}
	return System
}

// This is a conservative structural footprint for authorization, not a
// business matcher. Runtime applicability remains evaluated by Rego.
func (c Config) PolicyResources(g Graph, p map[string]any) []string {
	resources := index(g, "resources")
	scope, _ := p["resource_scope"].(map[string]any)
	root := ID(scope, "root_id")
	exact, category := "", ""
	for _, v := range list(p["conditions"]) {
		cond, _ := v.(map[string]any)
		switch ID(cond, "kind") {
		case "resource_eq":
			exact = ID(cond, "value")
		case "category_eq":
			category = ID(cond, "value")
		}
	}
	under := func(id, ancestor string) bool {
		for n := 0; id != "" && n <= len(resources); n++ {
			if id == ancestor {
				return true
			}
			id = ID(resources[id], "parent_id")
		}
		return false
	}
	contains := func(raw any, id string) bool {
		for _, v := range list(raw) {
			if v == id {
				return true
			}
		}
		return false
	}
	out := []string{}
	for id, r := range resources {
		if exact != "" && id != exact || category != "" && ID(r, "category_id") != category {
			continue
		}
		if root != "" {
			if !under(id, root) {
				continue
			}
			include, _ := scope["include_root"].(bool)
			if id == root && !include {
				continue
			}
			if ID(scope, "mode") == "selected" && id != root && !contains(scope["selected_resource_ids"], id) {
				continue
			}
			if contains(scope["excluded_resource_ids"], id) {
				continue
			}
			excluded := false
			for _, v := range list(scope["excluded_subtree_ids"]) {
				if e, ok := v.(string); ok && under(id, e) {
					excluded = true
				}
			}
			if excluded {
				continue
			}
		}
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}
func (c Config) EntityAreas(g Graph, key string, row map[string]any) []string {
	set := map[string]bool{}
	addResource := func(id string) {
		if id != "" {
			set[c.ResourceArea(g, id)] = true
		}
	}
	id := ID(row, "id")
	switch key {
	case "resources":
		addResource(id)
	case "assignments":
		addResource(ID(row, "resource_id"))
	case "uses":
		addResource(ID(row, "consumer_id"))
		addResource(ID(row, "provider_id"))
	case "policies":
		set[c.EntityOwner(g, key, id)] = true
		for _, r := range c.PolicyResources(g, row) {
			addResource(r)
		}
		if len(set) == 0 {
			set[c.EntityOwner(g, key, id)] = true
		}
	case "layouts":
		set[c.EntityOwner(g, key, id)] = true
		for _, r := range Rows(g, "resources") {
			used := ID(r, "layout_id") == id
			variants, _ := r["access_layout_ids"].(map[string]any)
			for _, v := range variants {
				used = used || v == id
			}
			if used {
				addResource(ID(r, "id"))
			}
		}
	case "categories":
		set[c.EntityOwner(g, key, id)] = true
		for _, r := range Rows(g, "resources") {
			if ID(r, "category_id") == id {
				addResource(ID(r, "id"))
			}
		}
	case "groups":
		set[c.EntityOwner(g, key, id)] = true
		for _, a := range Rows(g, "assignments") {
			if ID(a, "subject_kind") == "group" && ID(a, "subject_id") == id {
				addResource(ID(a, "resource_id"))
			}
		}
	case "memberships":
		set[c.EntityOwner(g, "groups", ID(row, "group_id"))] = true
		for _, a := range Rows(g, "assignments") {
			if ID(a, "subject_kind") == "group" && ID(a, "subject_id") == ID(row, "group_id") {
				addResource(ID(a, "resource_id"))
			}
		}
	default:
		set[c.EntityOwner(g, key, id)] = true
	}
	out := []string{}
	for a := range set {
		out = append(out, a)
	}
	sort.Strings(out)
	return out
}
func (c Config) Affected(before, after Graph) []string {
	set := map[string]bool{}
	for key := range before {
		if !reflect.DeepEqual(before[key], after[key]) {
			b, a := index(before, key), index(after, key)
			if len(b) == 0 && len(a) == 0 {
				set[System] = true
			}
			ids := map[string]bool{}
			for id := range b {
				ids[id] = true
			}
			for id := range a {
				ids[id] = true
			}
			for id := range ids {
				if reflect.DeepEqual(b[id], a[id]) {
					continue
				}
				for _, pair := range []struct {
					g Graph
					r map[string]any
				}{{before, b[id]}, {after, a[id]}} {
					if pair.r != nil {
						for _, area := range c.EntityAreas(pair.g, key, pair.r) {
							set[area] = true
						}
					}
				}
				if key == "resources" && ID(b[id], "parent_id") != ID(a[id], "parent_id") {
					for _, pair := range []struct {
						g Graph
						r map[string]any
					}{{before, b[id]}, {after, a[id]}} {
						if parent := ID(pair.r, "parent_id"); parent != "" {
							set[c.ResourceArea(pair.g, parent)] = true
						}
					}
				}
				if key == "categories" && b[id] == nil || key == "roles" || key == "replacement_templates" || key == "common_stages" || key == "purpose_values" {
					set[System] = true
				}
			}
		}
	}
	// Scope edits must also be reviewed by owners of applicable protected
	// requirements. A private task in a shared stage does not by itself need
	// the chief administrator's approval.
	bResources, aResources := index(before, "resources"), index(after, "resources")
	resourceIDs := map[string]bool{}
	for id := range bResources {
		resourceIDs[id] = true
	}
	for id := range aResources {
		resourceIDs[id] = true
	}
	for id := range resourceIDs {
		next, old := aResources[id], bResources[id]
		scopeChanged := old == nil || next == nil
		for _, field := range []string{"category_id", "parent_id", "requestable", "disabled_access_type_ids", "attributes"} {
			scopeChanged = scopeChanged || !reflect.DeepEqual(old[field], next[field])
		}
		if !scopeChanged {
			continue
		}
		for _, graph := range []Graph{before, after} {
			for _, policy := range Rows(graph, "policies") {
				if policy["protected"] != true {
					continue
				}
				for _, r := range c.PolicyResources(graph, policy) {
					if r == id {
						set[c.EntityOwner(graph, "policies", ID(policy, "id"))] = true
						break
					}
				}
			}
		}
	}
	for _, policy := range Rows(after, "policies") {
		old := index(before, "policies")[ID(policy, "id")]
		if reflect.DeepEqual(old["exclude_task_ids"], policy["exclude_task_ids"]) {
			continue
		}
		for _, graph := range []Graph{before, after} {
			for _, protected := range Rows(graph, "policies") {
				if protected["protected"] != true {
					continue
				}
				for _, task := range list(protected["tasks"]) {
					t, _ := task.(map[string]any)
					for _, ids := range []any{old["exclude_task_ids"], policy["exclude_task_ids"]} {
						for _, id := range list(ids) {
							if id == t["id"] {
								set[c.EntityOwner(graph, "policies", ID(protected, "id"))] = true
							}
						}
					}
				}
			}
		}
	}
	for key := range after {
		if _, ok := before[key]; !ok {
			set[System] = true
		}
	}
	out := []string{}
	for a := range set {
		out = append(out, a)
	}
	sort.Strings(out)
	return out
}
func (c Config) AuthorizeEdit(account string, before, after Graph) error {
	if c.Chief(account) {
		return nil
	}
	for key := range before {
		if reflect.DeepEqual(before[key], after[key]) {
			continue
		}
		b, a := index(before, key), index(after, key)
		if len(b) == 0 && len(a) == 0 {
			return ErrDenied
		}
		ids := map[string]bool{}
		for id := range b {
			ids[id] = true
		}
		for id := range a {
			ids[id] = true
		}
		for id := range ids {
			if reflect.DeepEqual(b[id], a[id]) {
				continue
			}
			if b[id] != nil && a[id] != nil && ID(b[id], "owner_area_id") != ID(a[id], "owner_area_id") {
				return ErrDenied
			}
			areas := []string{}
			for _, pair := range []struct {
				g Graph
				r map[string]any
			}{{before, b[id]}, {after, a[id]}} {
				if pair.r == nil {
					continue
				}
				areas = append(areas, c.EntityAreas(pair.g, key, pair.r)...)
			}
			if len(areas) == 0 {
				return ErrDenied
			}
			own := false
			for _, area := range areas {
				own = own || c.Can(account, area, "edit")
			}
			if !own {
				return fmt.Errorf("%w: %s/%s", ErrDenied, key, id)
			}
			switch key {
			case "resources":
				if b[id] == nil {
					parent := ID(a[id], "parent_id")
					if parent == "" || !c.Can(account, c.ResourceArea(after, parent), "edit") || ID(a[id], "owner_area_id") != "" && ID(a[id], "owner_area_id") != c.ResourceArea(after, parent) {
						return ErrDenied
					}
				}
				for _, r := range []map[string]any{b[id], a[id]} {
					if r == nil {
						continue
					}
					area := c.ResourceArea(before, id)
					if b[id] == nil {
						area = c.ResourceArea(after, id)
					}
					if !c.Can(account, area, "edit") {
						return ErrDenied
					}
					if a[id] != nil && ID(b[id], "category_id") != ID(a[id], "category_id") && !c.CategoryAllowedIn(after, account, ID(a[id], "category_id"), area) {
						return errors.New("категория не предоставлена этой области")
					}
				}
			case "policies":
				owner := c.EntityOwner(before, key, id)
				if b[id] == nil {
					owner = c.EntityOwner(after, key, id)
				}
				if !c.Can(account, owner, "edit") || b[id] != nil && b[id]["protected"] == true {
					return ErrDenied
				}
				if b[id] == nil {
					for _, r := range c.PolicyResources(after, a[id]) {
						if !c.Can(account, c.ResourceArea(after, r), "edit") {
							return errors.New("область новой политики выходит за полномочия")
						}
					}
				}

			case "categories":
				if b[id] != nil && a[id] != nil && ID(b[id], "origin_area_id") != ID(a[id], "origin_area_id") {
					return ErrDenied
				}
				owner := c.EntityOwner(before, key, id)
				if b[id] == nil {
					owner = ID(a[id], "owner_area_id")
				}
				if !c.Can(account, owner, "edit") {
					return ErrDenied
				}
			case "layouts", "groups":
				owner := c.EntityOwner(before, key, id)
				if b[id] == nil {
					owner = ID(a[id], "owner_area_id")
				}
				if !c.Can(account, owner, "edit") {
					return ErrDenied
				}
			case "memberships":
				for _, pair := range []struct {
					g Graph
					r map[string]any
				}{{before, b[id]}, {after, a[id]}} {
					if pair.r != nil && !c.Can(account, c.EntityOwner(pair.g, "groups", ID(pair.r, "group_id")), "edit") {
						return ErrDenied
					}
				}
			case "uses", "assignments":
			default:
				return ErrDenied
			}
		}
	}
	for key := range after {
		if _, ok := before[key]; !ok {
			return ErrDenied
		}
	}
	return nil
}
func sortedKeys(g Graph) []string {
	keys := []string{}
	for key := range g {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
func pathParts(path string) []string {
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	for i, p := range parts {
		parts[i] = strings.ReplaceAll(strings.ReplaceAll(p, "~1", "/"), "~0", "~")
	}
	return parts
}

func (c Config) CategoryAllowedIn(g Graph, account, category, area string) bool {
	return c.EntityOwner(g, "categories", category) == area && c.Can(account, area, "view") || c.CategoryAllowed(account, category, area)
}

func (c Config) ReferenceAllowed(account, collection, id string) bool {
	if c.Chief(account) {
		return true
	}
	for _, a := range c.ReferenceAccess {
		if a.Collection == collection && a.ID == id && c.Can(account, a.AreaID, "view") {
			return true
		}
	}
	return false
}
