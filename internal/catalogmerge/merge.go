// Package catalogmerge applies one proposal to a newer catalog without replacing
// independent changes. Entity IDs are stable; ordered nested lists stay atomic.
package catalogmerge

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"approvalrouter/internal/catalog"
)

type Conflict struct {
	Path           string `json:"path"`
	Before         any    `json:"before"`
	Current        any    `json:"current"`
	Proposed       any    `json:"proposed"`
	BeforeExists   bool   `json:"before_exists"`
	CurrentExists  bool   `json:"current_exists"`
	ProposedExists bool   `json:"proposed_exists"`
}
type Change struct {
	Path   string `json:"path"`
	Before any    `json:"before"`
	After  any    `json:"after"`
	Kind   string `json:"kind"`
}
type Result struct {
	Graph     json.RawMessage `json:"graph,omitempty"`
	Conflicts []Conflict      `json:"conflicts"`
}
type value struct {
	data   any
	exists bool
}

func equal(a, b value) bool { return a.exists == b.exists && reflect.DeepEqual(a.data, b.data) }
func part(key string) string {
	return strings.ReplaceAll(strings.ReplaceAll(key, "~", "~0"), "/", "~1")
}
func object(data []byte) (map[string]any, error) {
	if _, err := catalog.ParseGraph(data); err != nil {
		return nil, err
	}
	var result map[string]any
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	err := d.Decode(&result)
	return result, err
}

var collections = map[string]bool{"purpose_values": true, "categories": true, "resources": true, "people": true, "groups": true, "roles": true, "memberships": true, "assignments": true, "uses": true, "replacements": true, "replacement_templates": true, "layouts": true, "policies": true}

func keys(maps ...map[string]any) []string {
	seen := map[string]bool{}
	for _, m := range maps {
		for k := range m {
			seen[k] = true
		}
	}
	result := []string{}
	for k := range seen {
		result = append(result, k)
	}
	sort.Strings(result)
	return result
}
func at(m map[string]any, k string) value { v, ok := m[k]; return value{v, ok} }
func entities(v value) (map[string]any, []string, error) {
	result := map[string]any{}
	order := []string{}
	if !v.exists || v.data == nil {
		return result, order, nil
	}
	list, ok := v.data.([]any)
	if !ok {
		return nil, nil, fmt.Errorf("catalog collection is not a list")
	}
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf("catalog entity is not an object")
		}
		id, ok := m["id"].(string)
		if !ok || id == "" {
			return nil, nil, fmt.Errorf("catalog entity has no ID")
		}
		result[id] = m
		order = append(order, id)
	}
	return result, order, nil
}

// Merge reports all overlaps. A resolution is an explicit choice of current or
// proposed at the reported path. Unknown resolutions are rejected. The final
// graph is domain-validated, so deleting a referenced object cannot sneak in.
func Merge(base, current, proposed []byte, resolutions map[string]string) (Result, error) {
	b, err := object(base)
	if err != nil {
		return Result{}, err
	}
	c, err := object(current)
	if err != nil {
		return Result{}, err
	}
	p, err := object(proposed)
	if err != nil {
		return Result{}, err
	}
	conflicts := []Conflict{}
	used := map[string]bool{}
	var merge func(string, value, value, value) value
	merge = func(path string, b, c, p value) value {
		if equal(b, p) {
			return c
		}
		if equal(b, c) || equal(c, p) {
			return p
		}
		bm, bok := b.data.(map[string]any)
		cm, cok := c.data.(map[string]any)
		pm, pok := p.data.(map[string]any)
		if b.exists && c.exists && p.exists && bok && cok && pok {
			out := map[string]any{}
			for _, k := range keys(bm, cm, pm) {
				v := merge(path+"/"+part(k), at(bm, k), at(cm, k), at(pm, k))
				if v.exists {
					out[k] = v.data
				}
			}
			return value{out, true}
		}
		conflict := Conflict{path, b.data, c.data, p.data, b.exists, c.exists, p.exists}
		if choice, ok := resolutions[path]; ok {
			used[path] = true
			if choice == "current" {
				return c
			}
			if choice == "proposed" {
				return p
			}
		}
		conflicts = append(conflicts, conflict)
		return c
	}
	out := map[string]any{}
	for _, key := range keys(b, c, p) {
		if !collections[key] {
			v := merge("/"+part(key), at(b, key), at(c, key), at(p, key))
			if v.exists {
				out[key] = v.data
			}
			continue
		}
		bm, _, err := entities(at(b, key))
		if err != nil {
			return Result{}, err
		}
		cm, co, err := entities(at(c, key))
		if err != nil {
			return Result{}, err
		}
		pm, po, err := entities(at(p, key))
		if err != nil {
			return Result{}, err
		}
		merged := map[string]any{}
		for _, id := range keys(bm, cm, pm) {
			v := merge("/"+part(key)+"/"+part(id), at(bm, id), at(cm, id), at(pm, id))
			if v.exists {
				merged[id] = v.data
			}
		}
		list := []any{}
		seen := map[string]bool{}
		for _, id := range append(co, po...) {
			if v, ok := merged[id]; ok && !seen[id] {
				list = append(list, v)
				seen[id] = true
			}
		}
		out[key] = list
	}
	for path, choice := range resolutions {
		if !used[path] || (choice != "current" && choice != "proposed") {
			return Result{}, fmt.Errorf("unknown conflict resolution %q", path)
		}
	}
	if len(conflicts) > 0 {
		return Result{Conflicts: conflicts}, nil
	}
	data, err := json.Marshal(out)
	if err != nil {
		return Result{}, err
	}
	if _, err = catalog.ParseGraph(data); err != nil {
		return Result{}, fmt.Errorf("merged catalog is invalid: %w", err)
	}
	return Result{Graph: data, Conflicts: conflicts}, nil
}

func Diff(before, after []byte) ([]Change, error) {
	b, err := object(before)
	if err != nil {
		return nil, err
	}
	a, err := object(after)
	if err != nil {
		return nil, err
	}
	result := []Change{}
	var diff func(string, value, value)
	diff = func(path string, b, a value) {
		if equal(b, a) {
			return
		}
		bm, bok := b.data.(map[string]any)
		am, aok := a.data.(map[string]any)
		if b.exists && a.exists && bok && aok {
			for _, k := range keys(bm, am) {
				diff(path+"/"+part(k), at(bm, k), at(am, k))
			}
			return
		}
		kind := "changed"
		if !b.exists {
			kind = "added"
		} else if !a.exists {
			kind = "removed"
		}
		result = append(result, Change{path, b.data, a.data, kind})
	}
	for _, key := range keys(b, a) {
		if collections[key] {
			bm, _, err := entities(at(b, key))
			if err != nil {
				return nil, err
			}
			am, _, err := entities(at(a, key))
			if err != nil {
				return nil, err
			}
			for _, id := range keys(bm, am) {
				diff("/"+part(key)+"/"+part(id), at(bm, id), at(am, id))
			}
		} else {
			diff("/"+part(key), at(b, key), at(a, key))
		}
	}
	return result, nil
}
