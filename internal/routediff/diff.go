// Package routediff compares approval obligations using both immutable catalogs.
// Presentation changes are separate; timestamps and versions are not obligations.
package routediff

import (
	"encoding/json"
	"reflect"
	"sort"

	"approvalrouter/internal/catalog"
	"approvalrouter/internal/route"
)

const FormatVersion = 1

type Change struct {
	Kind   string      `json:"kind"`
	Task   *route.Task `json:"task,omitempty"`
	Stage  int         `json:"stage,omitempty"`
	From   int         `json:"from,omitempty"`
	Before any         `json:"before,omitempty"`
	After  any         `json:"after,omitempty"`
}
type Difference struct {
	FormatVersion int      `json:"format_version"`
	Structural    bool     `json:"structural"`
	Changes       []Change `json:"changes"`
}
type placed struct {
	task  route.Task
	stage int
}

func key(t route.Task) string {
	identity := t.ID
	if t.PolicyTaskID != "" {
		identity = encoded([]string{t.PolicyTaskID, t.ReplacementFor})
	}
	b, _ := json.Marshal([]string{identity, t.PolicyID, t.ApprovalResourceID})
	return string(b)
}
func tasks(r *route.Result) map[string]placed {
	m := map[string]placed{}
	if r == nil || !r.IsReady() {
		return m
	}
	for i, s := range r.Ready {
		for _, t := range s.Tasks {
			m[key(t)] = placed{t, i + 1}
		}
	}
	return m
}
func set(v []string) []string {
	m := map[string]bool{}
	for _, s := range v {
		m[s] = true
	}
	r := make([]string, 0, len(m))
	for s := range m {
		r = append(r, s)
	}
	sort.Strings(r)
	return r
}
func encoded(v any) string { b, _ := json.Marshal(v); return string(b) }
func reasonSet(r *route.Result) []string {
	var values []string
	if r != nil {
		for _, v := range r.Reasons {
			v.LayoutIDs = set(v.LayoutIDs)
			v.Message = ""
			values = append(values, encoded(v))
		}
	}
	return set(values)
}
func records(g catalog.Graph) map[string]string {
	m := map[string]string{}
	for _, v := range g.Assignments {
		m["assignment:"+v.ID] = encoded(v)
	}
	for _, v := range g.Memberships {
		m["membership:"+v.ID] = encoded(v)
	}
	for _, v := range g.Replacements {
		m["replacement:"+v.ID] = encoded(v)
	}
	// Explicit reverse uses order and endpoints are part of a task's basis too.
	for _, v := range g.Uses {
		m["uses:"+v.ID] = encoded(v)
	}
	return m
}

type Basis struct {
	graph         catalog.Graph
	relationships map[string]string
	reverseTasks  map[string]bool
}

func NewBasis(g catalog.Graph) Basis {
	b := Basis{graph: g, relationships: records(g), reverseTasks: map[string]bool{}}
	for _, p := range g.Policies {
		for _, t := range p.Tasks {
			if t.Source == "reverse_uses" {
				b.reverseTasks[t.ID] = true
			}
		}
	}
	return b
}
func evidence(t route.Task, basis Basis, targetResourceID string) []string {
	rec := basis.relationships
	g := basis.graph
	var values []string
	for _, v := range t.Evidence {
		var paths []string
		for _, p := range v.Paths {
			var steps []string
			for _, s := range p {
				steps = append(steps, encoded([]string{s.Kind, s.ID, rec[s.Kind+":"+s.ID]}))
			}
			paths = append(paths, encoded(steps))
		}
		values = append(values, encoded([]any{v.UserID, set(paths)}))
	}
	for _, u := range g.Uses {
		if basis.reverseTasks[t.PolicyTaskID] && u.ConsumerID == t.ApprovalResourceID &&
			(targetResourceID == "" || u.ProviderID == targetResourceID) {
			values = append(values, "uses:"+rec["uses:"+u.ID])
		}
	}
	return set(values)
}
func Compare(before *route.Result, after route.Result, beforeGraph, afterGraph catalog.Graph) Difference {
	return ComparePrepared(before, after, NewBasis(beforeGraph), NewBasis(afterGraph), "")
}

// ComparePrepared reuses snapshot facts across a bounded batch; it never caches
// route decisions or availability. Each result is compared afresh.
func ComparePrepared(before *route.Result, after route.Result, beforeBasis, afterBasis Basis, targetResourceID string) Difference {
	beforeGraph, afterGraph := beforeBasis.graph, afterBasis.graph
	d := Difference{FormatVersion: FormatVersion, Changes: []Change{}}
	add := func(c Change) {
		d.Changes = append(d.Changes, c)
		if c.Kind != "name" {
			d.Structural = true
		}
	}
	if before == nil {
		add(Change{Kind: "initial"})
		return d
	}
	if before.IsReady() != after.IsReady() {
		add(Change{Kind: "readiness", Before: before.IsReady(), After: after.IsReady()})
	}
	if before.SelectedLayoutID != after.SelectedLayoutID {
		add(Change{Kind: "layout", Before: before.SelectedLayoutID, After: after.SelectedLayoutID})
	}
	if !reflect.DeepEqual(reasonSet(before), reasonSet(&after)) {
		add(Change{Kind: "reasons", Before: before.Reasons, After: after.Reasons})
	}
	old, next := tasks(before), tasks(&after)
	var keys []string
	for k := range old {
		keys = append(keys, k)
	}
	for k := range next {
		if _, ok := old[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		a, hasOld := old[k]
		b, hasNew := next[k]
		if !hasNew {
			t := a.task
			add(Change{Kind: "removed", Task: &t, Stage: a.stage})
			continue
		}
		t := b.task
		if !hasOld {
			add(Change{Kind: "added", Task: &t, Stage: b.stage})
			continue
		}
		if a.stage != b.stage {
			add(Change{Kind: "moved", Task: &t, Stage: b.stage, From: a.stage})
		}
		if a.task.Mode != b.task.Mode {
			add(Change{Kind: "mode", Task: &t, Stage: b.stage, Before: a.task.Mode})
		}
		if !reflect.DeepEqual(set(a.task.CandidateUserIDs), set(b.task.CandidateUserIDs)) {
			add(Change{Kind: "candidates", Task: &t, Stage: b.stage, Before: a.task.CandidateUserIDs})
		}
		if !reflect.DeepEqual(evidence(a.task, beforeBasis, targetResourceID), evidence(b.task, afterBasis, targetResourceID)) {
			add(Change{Kind: "evidence", Task: &t, Stage: b.stage})
		}
		if a.task.Name != b.task.Name {
			add(Change{Kind: "name", Task: &t, Stage: b.stage, Before: a.task.Name})
		}
	}
	// Catalog labels remain visible even when task names did not change.
	labels := func(g catalog.Graph) map[string]string {
		m := map[string]string{}
		for _, r := range g.Resources {
			m["resource:"+r.ID] = r.Name
		}
		for _, p := range g.People {
			m["person:"+p.ID] = p.Name
		}
		for _, l := range g.Layouts {
			m["layout:"+l.ID] = l.Name
		}
		return m
	}
	oldLabels, newLabels := labels(beforeGraph), labels(afterGraph)
	var labelKeys []string
	for k := range newLabels {
		if oldLabels[k] != "" && oldLabels[k] != newLabels[k] {
			labelKeys = append(labelKeys, k)
		}
	}
	sort.Strings(labelKeys)
	for _, k := range labelKeys {
		add(Change{Kind: "name", Before: k + ": " + oldLabels[k], After: newLabels[k]})
	}
	return d
}
