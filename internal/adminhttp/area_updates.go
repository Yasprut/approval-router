package adminhttp

import (
	"net/http"
	"reflect"
	"sort"

	"approvalrouter/internal/responsibility"
)

// Published requirements are compared on the server; this response deliberately
// contains descriptions and local resource IDs, never a foreign graph diff.
func (s Server) areaUpdates(w http.ResponseWriter, r *http.Request) {
	active, err := s.Catalog.Pin(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	since := r.URL.Query().Get("since")
	if since == "" {
		ids, e := s.Catalog.PullRequestsForVersion(r.Context(), active.ID)
		if e != nil {
			writeError(w, e)
			return
		}
		for _, id := range ids {
			p, e := s.Catalog.ReadPullRequest(r.Context(), id)
			if e != nil {
				writeError(w, e)
				return
			}
			if p.Status == "published" {
				since = p.BaseVersionID
				break
			}
		}
	}
	response := map[string]any{"active_version_id": active.ID, "before_version_id": since, "updates": []any{}}
	if since == "" || since == active.ID {
		writeJSON(w, 200, response)
		return
	}
	published, err := s.Catalog.PublishedVersion(r.Context(), since)
	if err != nil {
		writeError(w, err)
		return
	}
	if !published {
		writeError(w, ErrForbidden)
		return
	}
	before, err := s.Catalog.Prepared(r.Context(), since)
	if err != nil {
		writeError(w, err)
		return
	}
	a, err := responsibility.Parse(before.SnapshotJSON)
	if err != nil {
		writeError(w, err)
		return
	}
	b, err := responsibility.Parse(active.SnapshotJSON)
	if err != nil {
		writeError(w, err)
		return
	}
	updates, err := visibleRequirementUpdates(authority(r.Context()).Config, requestActor(r.Context()).ID, a, b)
	if err != nil {
		writeError(w, err)
		return
	}
	response["updates"] = updates
	writeJSON(w, 200, response)
}
func visibleRequirementUpdates(c responsibility.Config, account string, before, after responsibility.Graph) ([]map[string]any, error) {
	changes := requirementChanges(before, after)
	out := []map[string]any{}
	projections := []responsibility.Graph{c.Project(account, before).Graph, c.Project(account, after).Graph}
	for _, change := range changes {
		collection, id := change.collection, change.id
		switch collection {
		case "policies", "layouts", "categories", "common_stages", "groups", "memberships", "assignments", "roles", "replacement_templates", "replacements", "uses":
		default:
			continue
		}
		allowed := false
		name := id
		resources := map[string]bool{}
		for index, g := range []responsibility.Graph{before, after} {
			projected := projections[index]
			for _, row := range responsibility.Rows(projected, collection) {
				if responsibility.ID(row, "id") != id {
					continue
				}
				// The projected definition is already readable. Require a consumer in
				// the visible area rather than reporting unused shared definitions.
				if collection == "policies" {
					for _, target := range c.PolicyResources(g, row) {
						if c.Can(account, c.ResourceArea(g, target), "view") {
							resources[target] = true
							allowed = true
						}
					}
				} else if collection == "common_stages" {
					for _, policy := range responsibility.Rows(projected, "policies") {
						tasks, _ := policy["tasks"].([]any)
						used := false
						for _, raw := range tasks {
							task, _ := raw.(map[string]any)
							used = used || (responsibility.ID(task, "position") == id || responsibility.ID(task, "common_stage_id") == id)
						}
						if used {
							for _, target := range c.PolicyResources(g, policy) {
								if c.Can(account, c.ResourceArea(g, target), "view") {
									resources[target] = true
									allowed = true
								}
							}
						}
					}
				} else {
					areas := c.EntityAreas(g, collection, row)
					for _, area := range areas {
						allowed = allowed || c.Can(account, area, "view")
					}
					if collection == "roles" || collection == "replacement_templates" {
						allowed = true
					}
				}
				if value := responsibility.ID(row, "name"); value != "" {
					name = value
				}
			}
		}
		if allowed {
			ids := []string{}
			for id := range resources {
				ids = append(ids, id)
			}
			sort.Strings(ids)
			out = append(out, map[string]any{"collection": collection, "id": id, "name": name, "kind": change.kind, "resource_ids": ids})
		}
	}
	return out, nil
}

type requirementChange struct{ collection, id, kind string }

func requirementChanges(before, after responsibility.Graph) []requirementChange {
	changes := []requirementChange{}
	for _, collection := range []string{"policies", "layouts", "categories", "common_stages", "groups", "memberships", "assignments", "roles", "replacement_templates", "replacements", "uses"} {
		a, b := map[string]map[string]any{}, map[string]map[string]any{}
		oldOrder, newOrder := map[string]int{}, map[string]int{}
		ids := map[string]bool{}
		for i, row := range responsibility.Rows(before, collection) {
			id := responsibility.ID(row, "id")
			a[id] = row
			oldOrder[id] = i
			ids[id] = true
		}
		for i, row := range responsibility.Rows(after, collection) {
			id := responsibility.ID(row, "id")
			b[id] = row
			newOrder[id] = i
			ids[id] = true
		}
		sorted := []string{}
		for id := range ids {
			sorted = append(sorted, id)
		}
		sort.Strings(sorted)
		for _, id := range sorted {
			if reflect.DeepEqual(a[id], b[id]) && (collection != "common_stages" || oldOrder[id] == newOrder[id]) {
				continue
			}
			kind := "changed"
			if a[id] == nil {
				kind = "added"
			}
			if b[id] == nil {
				kind = "removed"
			}
			changes = append(changes, requirementChange{collection, id, kind})
		}
	}
	return changes
}
