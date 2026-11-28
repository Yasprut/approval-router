package adminhttp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"

	"approvalrouter/internal/catalogpg"
	"approvalrouter/internal/impact"
	"approvalrouter/internal/jsoncheck"
	"approvalrouter/internal/responsibility"
)

type authorityKey struct{}

func authority(ctx context.Context) responsibility.Document {
	d, _ := ctx.Value(authorityKey{}).(responsibility.Document)
	return d
}
func chief(r *http.Request) bool {
	d := authority(r.Context())
	return !d.Config.Enabled || d.Config.Chief(requestActor(r.Context()).ID)
}
func (s Server) readAuthority(w http.ResponseWriter, r *http.Request) {
	d, err := s.Catalog.Responsibility(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	if !d.Config.Enabled && requestActor(r.Context()).Role != "admin" {
		writeError(w, ErrForbidden)
		return
	}
	if d.Config.Enabled && !d.Config.Chief(requestActor(r.Context()).ID) {
		account := requestActor(r.Context()).ID
		c := d.Config
		active, e := s.Catalog.Pin(r.Context())
		if e != nil {
			writeError(w, e)
			return
		}
		full, e := responsibility.Parse(active.SnapshotJSON)
		if e != nil {
			writeError(w, e)
			return
		}
		visible := c.Project(account, full).Graph
		d.Config.Grants = []responsibility.Grant{}
		for _, g := range c.Grants {
			if g.AccountID == account || c.Can(account, g.AreaID, "delegate") {
				d.Config.Grants = append(d.Config.Grants, g)
			}
		}
		d.Config.Areas = []responsibility.Area{}
		for _, a := range c.Areas {
			if c.Can(account, a.ID, "view") {
				d.Config.Areas = append(d.Config.Areas, a)
			}
		}
		owners := map[string]map[string]string{}
		for key, values := range c.Owners {
			owners[key] = map[string]string{}
			for id, a := range values {
				allowed := c.Can(account, a, "view")
				for _, row := range responsibility.Rows(visible, key) {
					allowed = allowed || responsibility.ID(row, "id") == id
				}
				if allowed {
					owners[key][id] = a
				}
			}
		}
		d.Config.Owners = owners
		d.Config.Chiefs = nil
		d.Config.CategoryAccess = []responsibility.CategoryAccess{}
		for _, a := range c.CategoryAccess {
			if c.Can(account, a.AreaID, "view") {
				d.Config.CategoryAccess = append(d.Config.CategoryAccess, a)
			}
		}
	}
	labels := map[string]string{}
	original := authority(r.Context()).Config
	for _, values := range d.Config.Owners {
		for _, owner := range values {
			for _, a := range original.Areas {
				if a.ID == owner {
					labels[owner] = a.Name
				}
			}
		}
	}
	d.Config.ReferenceAccess = []responsibility.ReferenceAccess{}
	for _, grant := range original.ReferenceAccess {
		if chief(r) || original.Can(requestActor(r.Context()).ID, grant.AreaID, "view") {
			d.Config.ReferenceAccess = append(d.Config.ReferenceAccess, grant)
		}
	}
	accounts := []map[string]string{}
	if chief(r) {
		for _, a := range s.Access.accounts {
			accounts = append(accounts, map[string]string{"id": a.ID, "name": a.Name, "role": a.Role})
		}
	}
	writeJSON(w, 200, map[string]any{"revision": d.Revision, "config": d.Config, "chief": chief(r), "accounts": accounts, "owner_labels": labels})
}
func (s Server) updateAuthority(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ExpectedRevision int64                 `json:"expected_revision"`
		Config           responsibility.Config `json:"config"`
	}
	if err := decode(r, &in); err != nil {
		badRequest(w, err)
		return
	}
	current, err := s.Catalog.Responsibility(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	if !current.Config.Enabled && requestActor(r.Context()).Role != "admin" {
		writeError(w, ErrForbidden)
		return
	}
	for _, id := range in.Config.Chiefs {
		if account, ok := s.Access.accounts[id]; !ok || account.Role != "admin" {
			badRequest(w, errors.New("главным администратором может быть существующая учётная запись администратора"))
			return
		}
	}
	for _, g := range in.Config.Grants {
		if _, ok := s.Access.accounts[g.AccountID]; !ok {
			badRequest(w, errors.New("неизвестная учётная запись"))
			return
		}
	}
	if !chief(r) { // Only grant rows are submitted by a delegated administrator.
		if !reflect.DeepEqual(current.Config.Areas, in.Config.Areas) || !reflect.DeepEqual(current.Config.Owners, in.Config.Owners) {
			badRequest(w, errors.New("делегирование меняет только полномочия, используйте /grants"))
			return
		}
	}
	out, err := s.Catalog.UpdateResponsibility(r.Context(), requestActor(r.Context()).ID, in.ExpectedRevision, in.Config)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, out)
}
func (s Server) updateGrants(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ExpectedRevision int64                  `json:"expected_revision"`
		Grants           []responsibility.Grant `json:"grants"`
	}
	if err := decode(r, &in); err != nil {
		badRequest(w, err)
		return
	}
	d, err := s.Catalog.Responsibility(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	if !d.Config.Enabled {
		writeError(w, ErrForbidden)
		return
	}
	account := requestActor(r.Context()).ID
	next := d.Config
	next.Grants = []responsibility.Grant{}
	for _, g := range d.Config.Grants {
		if g.AccountID == account || !d.Config.Can(account, g.AreaID, "delegate") {
			next.Grants = append(next.Grants, g)
		}
	}
	for _, g := range in.Grants {
		if g.AccountID == account {
			continue
		}
		if !d.Config.Can(account, g.AreaID, "delegate") {
			writeError(w, ErrForbidden)
			return
		}
		if _, ok := s.Access.accounts[g.AccountID]; !ok {
			badRequest(w, errors.New("неизвестная учётная запись"))
			return
		}
		next.Grants = append(next.Grants, g)
	}
	out, err := s.Catalog.UpdateResponsibility(r.Context(), account, in.ExpectedRevision, next)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"revision": out.Revision})
}
func requiredAreas(d responsibility.Document, p catalogpg.PullRequest) []string {
	before, _ := responsibility.Parse(p.BaseGraphJSON)
	after, _ := responsibility.Parse(p.GraphJSON)
	return d.Config.Affected(before, after)
}
func (s Server) approveArea(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ExpectedRevision  int64  `json:"expected_revision"`
		AuthorityRevision int64  `json:"authority_revision"`
		CandidateID       string `json:"candidate_id"`
		AreaID            string `json:"area_id"`
	}
	if err := decode(r, &in); err != nil {
		badRequest(w, err)
		return
	}
	p, err := s.Catalog.ReadPullRequest(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	d := authority(r.Context())
	needed := false
	for _, a := range requiredAreas(d, p) {
		needed = needed || a == in.AreaID
	}
	if !d.Config.Enabled || !needed {
		writeError(w, ErrForbidden)
		return
	}
	if err = s.Catalog.ApproveArea(r.Context(), p.ID, requestActor(r.Context()).ID, in.AreaID, in.CandidateID, in.ExpectedRevision, in.AuthorityRevision); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"approved": true})
}
func (s Server) authorizeAreaPR(r *http.Request, p catalogpg.PullRequest, permission string) error {
	d := authority(r.Context())
	if !d.Config.Enabled {
		return nil
	}
	account := requestActor(r.Context()).ID
	if permission == "view" && p.AuthorID == account {
		return nil
	}
	for _, area := range requiredAreas(d, p) {
		if d.Config.Can(account, area, permission) {
			return nil
		}
	}
	return ErrForbidden
}

// Restricted endpoints are explicitly listed. New endpoints must opt into the
// visibility boundary rather than accidentally returning an unrestricted report.
func scopedEndpoint(path string) bool {
	switch path {
	case "/admin/area-updates", "/admin/impacts", "/admin/session/logout", "/admin/responsibility", "/admin/responsibility/grants", "/admin/responsibility/category-access", "/admin/active", "/admin/active/graph", "/admin/drafts", "/admin/prepare", "/admin/previews", "/admin/pull-requests", "/admin/check-suite", "/admin/research-scenarios", "/admin/policy-context", "/admin/policy-scope", "/admin/policy-interactions", "/admin/approver-roles", "/admin/approval-problems":
		return true
	}
	for _, prefix := range []string{"/admin/impacts/", "/admin/drafts/", "/admin/versions/", "/admin/previews/", "/admin/pull-requests/"} {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}
func (s Server) areaProtect(next http.Handler, w http.ResponseWriter, r *http.Request) {
	if s.Catalog == nil {
		next.ServeHTTP(w, r)
		return
	}
	d, err := s.Catalog.Responsibility(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	r = r.WithContext(context.WithValue(r.Context(), authorityKey{}, d))
	if !d.Config.Enabled || d.Config.Chief(requestActor(r.Context()).ID) {
		next.ServeHTTP(w, r)
		return
	}
	if !scopedEndpoint(r.URL.Path) {
		writeJSON(w, 403, map[string]string{"error": "Этот общий инструмент доступен главному администратору. Используйте ресурс и проверочные заявки своей области."})
		return
	}
	if r.URL.Path == "/admin/responsibility" || r.URL.Path == "/admin/responsibility/grants" || r.URL.Path == "/admin/responsibility/category-access" || r.URL.Path == "/admin/session/logout" {
		next.ServeHTTP(w, r)
		return
	}
	// The original handlers consume full authoritative snapshots, never browser
	// projections. Expand graph-bearing requests before any validation or write.
	var body map[string]json.RawMessage
	if r.Method != "GET" && r.Body != nil {
		data, e := io.ReadAll(io.LimitReader(r.Body, (2<<20)+1))
		if e != nil || len(data) > 2<<20 {
			badRequest(w, errors.New("некорректный размер запроса"))
			return
		}
		if len(data) > 0 {
			if e = jsoncheck.UniqueObjectKeys(data); e != nil {
				badRequest(w, e)
				return
			}
			if e = json.Unmarshal(data, &body); e != nil {
				badRequest(w, e)
				return
			}
			full, e := s.scopeInputGraph(r, body)
			if e != nil {
				writeError(w, e)
				return
			}
			for _, key := range []string{"graph", "before"} {
				if raw, ok := body[key]; ok {
					submitted, e := responsibility.Parse(raw)
					if e != nil {
						badRequest(w, e)
						return
					}
					var expanded responsibility.Graph
					if key == "before" {
						expanded = d.Config.Project(requestActor(r.Context()).ID, full).Graph
						if !reflect.DeepEqual(submitted, expanded) {
							writeError(w, ErrForbidden)
							return
						}
						expanded = full
					} else {
						expanded, e = d.Config.ApplyView(requestActor(r.Context()).ID, full, submitted)
						if e != nil {
							writeError(w, e)
							return
						}
					}
					body[key] = responsibility.Encode(expanded)
				}
			}
			if e = s.checkScopeInput(r, body, full); e != nil {
				writeError(w, e)
				return
			}
			data, _ = json.Marshal(body)
		}
		r.Body = io.NopCloser(bytes.NewReader(data))
	}
	if r.Method != "GET" && !strings.HasSuffix(r.URL.Path, "/accept") && !strings.HasSuffix(r.URL.Path, "/approve-area") {
		release, e := s.Catalog.GuardAuthority(r.Context(), d.Revision)
		if e != nil {
			writeError(w, e)
			return
		}
		defer release()
	}
	rec := httptest.NewRecorder()
	next.ServeHTTP(rec, r)
	if rec.Code >= 400 {
		writeJSON(w, rec.Code, map[string]string{"error": "Операция не выполнена: проверьте полномочия, актуальность ревизии и настройки своей области."})
		return
	}
	var value any
	if err = json.Unmarshal(rec.Body.Bytes(), &value); err != nil {
		writeError(w, ErrForbidden)
		return
	}
	full, err := s.scopeInputGraph(r, nil)
	if err != nil {
		writeError(w, err)
		return
	}
	if response, ok := value.(map[string]any); ok {
		versionID := responsibility.ID(response, "version_id")
		if preview, ok := response["preview"].(map[string]any); ok {
			versionID = responsibility.ID(preview, "candidate_version_id")
		}
		if response["candidate_version_id"] != nil {
			versionID = responsibility.ID(response, "candidate_version_id")
		}
		if versionID != "" {
			if version, e := s.Catalog.Prepared(r.Context(), versionID); e == nil {
				if graph, e := responsibility.Parse(version.SnapshotJSON); e == nil {
					full = graph
				}
			}
		}
	}
	visible := d.Config.Project(requestActor(r.Context()).ID, full)
	caseResources := map[string]string{}
	for _, check := range s.Review.Suite.Checks {
		caseResources[check.ID] = check.Request.ResourceID
	}
	value = filterScopedValue(value, "", d.Config, requestActor(r.Context()).ID, full, visible, caseResources)
	writeJSON(w, rec.Code, value)
}
func (s Server) scopeInputGraph(r *http.Request, body map[string]json.RawMessage) (responsibility.Graph, error) {
	var graph []byte
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) >= 3 && parts[1] == "previews" {
		review, err := s.Catalog.ReadReview(r.Context(), parts[2])
		if err != nil {
			return nil, err
		}
		v, err := s.Catalog.Prepared(r.Context(), review.CandidateVersionID)
		if err != nil {
			return nil, err
		}
		graph = v.SnapshotJSON
	} else if len(parts) >= 3 && parts[1] == "drafts" {
		if err := s.authorizeDraft(r, parts[2], false); err != nil {
			return nil, err
		}
		d, err := s.Catalog.ReadDraft(r.Context(), parts[2])
		if err != nil {
			return nil, err
		}
		graph = d.GraphJSON
	} else if len(parts) >= 3 && parts[1] == "impacts" {
		report, err := (impact.Service{Review: s.Review}).Read(r.Context(), parts[2])
		if err != nil {
			return nil, err
		}
		if err = s.authorizeImpact(r, report); err != nil {
			return nil, err
		}
		version, err := s.Catalog.Prepared(r.Context(), report.CandidateVersionID)
		if err != nil {
			return nil, err
		}
		graph = version.SnapshotJSON
	} else if r.URL.Path == "/admin/impacts" && body != nil {
		var id string
		json.Unmarshal(body["candidate_version_id"], &id)
		if err := s.authorizeVersion(r, id); err != nil {
			return nil, err
		}
		version, err := s.Catalog.Prepared(r.Context(), id)
		if err != nil {
			return nil, err
		}
		graph = version.SnapshotJSON
	} else if len(parts) >= 3 && parts[1] == "versions" {
		v, err := s.Catalog.Prepared(r.Context(), parts[2])
		if err != nil {
			return nil, err
		}
		graph = v.SnapshotJSON
	} else if len(parts) >= 3 && parts[1] == "pull-requests" {
		p, err := s.Catalog.ReadPullRequest(r.Context(), parts[2])
		if err != nil {
			return nil, err
		}
		if err = s.authorizeAreaPR(r, p, "view"); err != nil {
			return nil, err
		}
		graph = p.GraphJSON
	} else if body != nil && r.URL.Path == "/admin/drafts" {
		var base string
		json.Unmarshal(body["base_version_id"], &base)
		if base != "" {
			if err := s.authorizeVersion(r, base); err != nil {
				return nil, err
			}
			v, err := s.Catalog.Prepared(r.Context(), base)
			if err != nil {
				return nil, err
			}
			graph = v.SnapshotJSON
		}
	}
	if graph == nil {
		if draft := r.Header.Get("X-Workspace-Draft"); draft != "" && body != nil && body["graph"] != nil {
			if err := s.authorizeDraft(r, draft, false); err != nil {
				return nil, err
			}
			d, err := s.Catalog.ReadDraft(r.Context(), draft)
			if err != nil {
				return nil, err
			}
			graph = d.GraphJSON
		} else {
			v, err := s.Catalog.Pin(r.Context())
			if err != nil {
				return nil, err
			}
			graph = v.SnapshotJSON
		}
	}
	return responsibility.Parse(graph)
}
func (s Server) checkScopeInput(r *http.Request, body map[string]json.RawMessage, g responsibility.Graph) error {
	d := authority(r.Context())
	account := requestActor(r.Context()).ID
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) > 3 && parts[1] == "pull-requests" {
		p, err := s.Catalog.ReadPullRequest(r.Context(), parts[2])
		if err != nil {
			return err
		}
		permission := "view"
		if parts[3] == "reject" || parts[3] == "prepare" {
			permission = "review"
		}
		if parts[3] == "accept" {
			permission = "publish"
		}
		if err = s.authorizeAreaPR(r, p, permission); err != nil {
			return err
		}
	}
	var resource, policy, category, layout string
	json.Unmarshal(body["resource_id"], &resource)
	json.Unmarshal(body["policy_id"], &policy)
	json.Unmarshal(body["category_id"], &category)
	json.Unmarshal(body["layout_id"], &layout)
	if resource != "" && !d.Config.Can(account, d.Config.ResourceArea(g, resource), "view") {
		return ErrForbidden
	}
	view := d.Config.Project(account, g)
	has := func(key, id string) bool {
		for _, row := range responsibility.Rows(view.Graph, key) {
			if responsibility.ID(row, "id") == id {
				return true
			}
		}
		return false
	}
	if policy != "" && !has("policies", policy) || category != "" && !has("categories", category) || layout != "" && !has("layouts", layout) {
		return ErrForbidden
	}
	var requester string
	json.Unmarshal(body["requester_id"], &requester)
	if requester != "" && !has("people", requester) {
		return ErrForbidden
	}
	var absent []string
	json.Unmarshal(body["virtual_absent_user_ids"], &absent)
	for _, id := range absent {
		if !has("people", id) {
			return ErrForbidden
		}
	}
	if raw := body["policy"]; raw != nil {
		var p map[string]any
		json.Unmarshal(raw, &p)
		for _, id := range d.Config.PolicyResources(g, p) {
			if !d.Config.Can(account, d.Config.ResourceArea(g, id), "view") {
				return ErrForbidden
			}
		}
	}
	if raw := body["graph"]; raw != nil {
		expanded, e := responsibility.Parse(raw)
		if e != nil {
			return e
		}
		knownResource := func(id string) bool {
			if has("resources", id) {
				return true
			}
			exists := false
			for _, r := range responsibility.Rows(g, "resources") {
				exists = exists || responsibility.ID(r, "id") == id
			}
			return !exists && d.Config.Can(account, d.Config.ResourceArea(expanded, id), "edit")
		}
		for _, key := range []string{"uses", "memberships", "policies"} {
			previous := map[string]map[string]any{}
			for _, row := range responsibility.Rows(g, key) {
				previous[responsibility.ID(row, "id")] = row
			}
			for _, row := range responsibility.Rows(expanded, key) {
				if reflect.DeepEqual(previous[responsibility.ID(row, "id")], row) {
					continue
				}
				if key == "uses" && (!knownResource(responsibility.ID(row, "consumer_id")) || !knownResource(responsibility.ID(row, "provider_id"))) {
					return ErrForbidden
				}
				if key == "memberships" {
					if !has("people", responsibility.ID(row, "person_id")) {
						return ErrForbidden
					}
					group := responsibility.ID(row, "group_id")
					if !has("groups", group) && !d.Config.Can(account, d.Config.EntityOwner(expanded, "groups", group), "edit") {
						return ErrForbidden
					}
				}
				if key == "policies" {
					tasks, _ := row["tasks"].([]any)
					for _, raw := range tasks {
						task, _ := raw.(map[string]any)
						template := responsibility.ID(task, "replacement_template_id")
						if !has("roles", responsibility.ID(task, "role_id")) || template != "" && !has("replacement_templates", template) {
							return ErrForbidden
						}
					}
				}
			}
		}
		old := map[string]map[string]any{}
		for _, row := range responsibility.Rows(g, "assignments") {
			old[responsibility.ID(row, "id")] = row
		}
		for _, row := range responsibility.Rows(expanded, "assignments") {
			if reflect.DeepEqual(old[responsibility.ID(row, "id")], row) {
				continue
			}
			subject := "people"
			if responsibility.ID(row, "subject_kind") == "group" {
				subject = "groups"
			}
			knownSubject := has(subject, responsibility.ID(row, "subject_id"))
			if !knownSubject {
				for _, entity := range responsibility.Rows(expanded, subject) {
					if responsibility.ID(entity, "id") == responsibility.ID(row, "subject_id") && d.Config.Can(account, d.Config.EntityOwner(expanded, subject, responsibility.ID(entity, "id")), "edit") {
						knownSubject = true
					}
				}
			}
			if !knownSubject || !has("roles", responsibility.ID(row, "role_id")) {
				return ErrForbidden
			}
		}
	}

	return nil
}

func filterScopedValue(value any, key string, c responsibility.Config, account string, g responsibility.Graph, p responsibility.Projection, caseResources ...map[string]string) any {
	switch v := value.(type) {
	case map[string]any:
		// Difference records also carry the previous candidates/name separately
		// from the task. Mask both sides when that approval belongs elsewhere.
		if task, ok := v["task"].(map[string]any); ok {
			if resource := responsibility.ID(task, "ApprovalResourceID"); resource != "" && !c.Can(account, c.ResourceArea(g, resource), "view") {
				delete(v, "before")
				delete(v, "after")
				v["details_restricted"] = true
			}
		}
		if _, hasError := v["error"]; hasError && responsibility.ID(v, "status") != "" {
			v["error"] = "Расчёт этой стороны не выполнен; состояние указано отдельно. Подробности доступны главному администратору."
		}
		if resource := responsibility.ID(v, "ApprovalResourceID"); resource != "" && !c.Can(account, c.ResourceArea(g, resource), "view") {
			v["Evidence"] = []any{}
			v["CandidateUserIDs"] = []any{"external-approver"}
			v["ExternalApproval"] = true
		}
		if resource := responsibility.ID(v, "ResourceID"); resource != "" && !c.Can(account, c.ResourceArea(g, resource), "view") {
			v["Message"] = "Обязательное согласование во внешней области; подробности доступны её владельцу."
		}
		if _, graph := v["format_version"]; graph {
			if _, resources := v["resources"]; resources {
				projection := c.Project(account, responsibility.Graph(v))
				return projection.Graph
			}
		}
		if raw, ok := v["graph"].(map[string]any); ok {
			projection := c.Project(account, responsibility.Graph(raw))
			v["graph"] = projection.Graph
			v["visibility"] = map[string]any{"readonly": projection.Readonly, "opaque": projection.Opaque, "related_resources": projection.Related, "areas": projection.Areas}
		}
		if key == "invalid_conditions" || key == "assignment_warnings" || key == "invalid_layout_conditions" {
			collection := "policies"
			if key == "invalid_layout_conditions" {
				collection = "layouts"
			}
			ids := map[string]bool{}
			for _, row := range responsibility.Rows(p.Graph, collection) {
				ids[responsibility.ID(row, "id")] = true
			}
			for id := range v {
				if !ids[id] {
					delete(v, id)
				}
			}
		}
		for field, child := range v {
			if field == "trace" {
				v[field] = nil
				continue
			}
			if field == "graph" || field == "visibility" {
				continue
			}
			if field == "mandatory_result_bytes_base64" {
				delete(v, field)
				continue
			}
			if field == "events" {
				events := []any{}
				for _, raw := range child.([]any) {
					event, ok := raw.(map[string]any)
					if !ok {
						continue
					}
					if responsibility.ID(event, "actor_id") == account || responsibility.ID(event, "kind") != "comment" && responsibility.ID(event, "kind") != "rejected" && responsibility.ID(event, "kind") != "submitted" {
						events = append(events, raw)
					}
				}
				v[field] = events
				continue
			}
			if field == "cases" {
				if rows, ok := child.([]any); ok {
					v["total_cases"] = len(rows)
					v["scoped_cases"] = true
					v["check_summary"] = summarizeChecks(rows, func(row map[string]any) bool {
						resource := responsibility.ID(row, "resource_id")
						if request, ok := row["request"].(map[string]any); ok {
							resource = responsibility.ID(request, "resource_id")
						}
						if resource == "" && len(caseResources) > 0 {
							resource = caseResources[0][responsibility.ID(row, "id")]
						}
						return resource != "" && c.Can(account, c.ResourceArea(g, resource), "view")
					})
				}
			}
			v[field] = filterScopedValue(child, field, c, account, g, p, caseResources...)
		}
		return v
	case []any:
		out := []any{}
		for _, child := range v {
			if row, ok := child.(map[string]any); ok {
				if key == "policies" || key == "items" || key == "layouts" {
					id := responsibility.ID(row, "policy_id")
					collection := "policies"
					if key == "layouts" {
						id = responsibility.ID(row, "layout_id")
						collection = "layouts"
					}
					if id != "" {
						allowed := false
						for _, record := range responsibility.Rows(p.Graph, collection) {
							allowed = allowed || responsibility.ID(record, "id") == id
						}
						if !allowed {
							continue
						}
					}
				}
				request, _ := row["request"].(map[string]any)
				resource := responsibility.ID(request, "resource_id")
				if resource == "" {
					resource = responsibility.ID(row, "resource_id")
				}
				if key == "cases" && resource == "" {
					if len(caseResources) > 0 {
						resource = caseResources[0][responsibility.ID(row, "id")]
					}
					if resource == "" {
						continue
					}
				}
				if resource != "" && !c.Can(account, c.ResourceArea(g, resource), "view") {
					continue
				}
				if key == "common_warnings" {
					id := responsibility.ID(row, "entity_id")
					if id != "" {
						allowed := false
						for _, collection := range []string{"resources", "policies", "common_stages"} {
							for _, record := range responsibility.Rows(p.Graph, collection) {
								allowed = allowed || responsibility.ID(record, "id") == id && (collection != "resources" || c.Can(account, c.ResourceArea(g, id), "view"))
							}
						}
						if !allowed {
							continue
						}
					}
				}
				if key == "changes" || key == "conflicts" {
					// Route diffs include renamed labels from the entire catalog.
					// Only names of readable projected records belong in this view.
					if key == "changes" && responsibility.ID(row, "kind") == "name" && row["task"] == nil {
						label := responsibility.ID(row, "before")
						visible := false
						for collection, prefix := range map[string]string{"resources": "resource", "people": "person", "layouts": "layout"} {
							for _, record := range responsibility.Rows(p.Graph, collection) {
								id := responsibility.ID(record, "id")
								if strings.HasPrefix(label, prefix+":"+id+": ") && (collection != "resources" || c.Can(account, c.ResourceArea(g, id), "view")) {
									visible = true
								}
							}
						}
						if !visible {
							continue
						}
					}
					path := responsibility.ID(row, "path")
					parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
					if len(parts) > 1 {
						allowed := false
						for _, r := range responsibility.Rows(p.Graph, parts[0]) {
							allowed = allowed || responsibility.ID(r, "id") == parts[1] && (parts[0] != "resources" || c.Can(account, c.ResourceArea(g, parts[1]), "view"))
						}
						if !allowed {
							continue
						}
					}
				}
				if key == "periods" {
					continue
				}
			}
			out = append(out, filterScopedValue(child, key, c, account, g, p, caseResources...))
		}
		return out
	default:
		return value
	}
}

func (s Server) previewAuthority(w http.ResponseWriter, r *http.Request) {
	if !chief(r) || requestActor(r.Context()).Role != "admin" {
		writeError(w, ErrForbidden)
		return
	}
	var in struct {
		Config responsibility.Config `json:"config"`
	}
	if err := decode(r, &in); err != nil {
		badRequest(w, err)
		return
	}
	if err := in.Config.Validate(); err != nil {
		badRequest(w, err)
		return
	}
	v, err := s.Catalog.Pin(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	g, err := responsibility.Parse(v.SnapshotJSON)
	if err != nil {
		writeError(w, err)
		return
	}
	counts := map[string]int{}
	unknown := []string{}
	for _, row := range responsibility.Rows(g, "resources") {
		id := responsibility.ID(row, "id")
		area := in.Config.ResourceArea(g, id)
		counts[area]++
		if area == responsibility.System {
			unknown = append(unknown, id)
		}
	}
	for _, a := range in.Config.Areas {
		found := false
		for _, row := range responsibility.Rows(g, "resources") {
			found = found || responsibility.ID(row, "id") == a.RootID
		}
		if !found {
			badRequest(w, errors.New("корень области отсутствует в активном графе"))
			return
		}
	}
	prs, _, err := s.Catalog.ListPullRequests(r.Context(), "")
	if err != nil {
		writeError(w, err)
		return
	}
	pending := []map[string]any{}
	for _, entry := range prs {
		if entry.Status != "open" {
			continue
		}
		p, e := s.Catalog.ReadPullRequest(r.Context(), entry.ID)
		if e != nil {
			writeError(w, e)
			return
		}
		pending = append(pending, map[string]any{"id": p.ID, "title": p.Title, "required_areas": requiredAreas(responsibility.Document{Config: in.Config}, p)})
	}
	writeJSON(w, 200, map[string]any{"active_version_id": v.ID, "resources_by_area": counts, "system_resources": unknown, "open_pull_requests": pending, "read_only": true})
}

// Category sharing is explicit and only adds an already owned definition to a
// delegated area. Other areas' access rows remain untouched.
func (s Server) updateCategoryAccess(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ExpectedRevision int64  `json:"expected_revision"`
		CategoryID       string `json:"category_id"`
		AreaID           string `json:"area_id"`
		Descendants      bool   `json:"descendants"`
		Revoke           bool   `json:"revoke"`
	}
	if err := decode(r, &in); err != nil {
		badRequest(w, err)
		return
	}
	d, err := s.Catalog.Responsibility(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	if !d.Config.Enabled {
		writeError(w, ErrForbidden)
		return
	}
	next := d.Config
	next.CategoryAccess = []responsibility.CategoryAccess{}
	for _, a := range d.Config.CategoryAccess {
		if a.CategoryID != in.CategoryID || a.AreaID != in.AreaID {
			next.CategoryAccess = append(next.CategoryAccess, a)
		}
	}
	if !in.Revoke {
		next.CategoryAccess = append(next.CategoryAccess, responsibility.CategoryAccess{CategoryID: in.CategoryID, AreaID: in.AreaID, Descendants: in.Descendants})
	}
	out, err := s.Catalog.UpdateResponsibility(r.Context(), requestActor(r.Context()).ID, in.ExpectedRevision, next)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"revision": out.Revision})
}
