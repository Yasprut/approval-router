package integration

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"approvalrouter/internal/responsibility"
)

type HTTP struct{ Service *Service }
type sourceKey struct{}

func (h HTTP) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/connection", h.connection)
	mux.HandleFunc("GET /api/v1/references", h.references)
	mux.HandleFunc("GET /api/v1/operations/{id}", h.operation)
	mux.HandleFunc("POST /api/v1/batches", h.batch)
	mux.HandleFunc("POST /api/v1/batches/validate", h.validateBatch)
	for _, pair := range [][2]string{{"categories", "category"}, {"resources", "resource"}, {"relations", "relation"}} {
		plural, kind := pair[0], pair[1]
		mux.HandleFunc("POST /api/v1/"+plural, func(w http.ResponseWriter, r *http.Request) { h.mutate(w, r, kind, "create") })
		mux.HandleFunc("GET /api/v1/"+plural, func(w http.ResponseWriter, r *http.Request) { h.list(w, r, kind) })
		mux.HandleFunc("GET /api/v1/"+plural+"/{id}", func(w http.ResponseWriter, r *http.Request) { h.get(w, r, kind) })
		if kind != "relation" {
			mux.HandleFunc("PATCH /api/v1/"+plural+"/{id}", func(w http.ResponseWriter, r *http.Request) { h.mutate(w, r, kind, "update") })
		}
		if kind != "category" {
			mux.HandleFunc("DELETE /api/v1/"+plural+"/{id}", func(w http.ResponseWriter, r *http.Request) { h.mutate(w, r, kind, "delete") })
		}
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeProblem(w, problem(404, "NOT_FOUND", "Ручка не найдена"))
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Request-Id", newID("req_"))
		header := r.Header.Get("Authorization")
		if !strings.HasPrefix(header, "Bearer ") {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeProblem(w, problem(401, "UNAUTHORIZED", "Нужен токен интеграции"))
			return
		}
		source, ok := h.Service.Config.Authenticate(strings.TrimPrefix(header, "Bearer "))
		if !ok {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeProblem(w, problem(401, "UNAUTHORIZED", "Токен интеграции не принят"))
			return
		}
		mux.ServeHTTP(w, r.WithContext(withSource(r, source)))
	})
}
func withSource(r *http.Request, s Source) context.Context {
	return context.WithValue(r.Context(), sourceKey{}, s)
}
func requestSource(r *http.Request) Source { return r.Context().Value(sourceKey{}).(Source) }
func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func writeProblem(w http.ResponseWriter, p *Problem) {
	w.Header().Set("Content-Type", "application/problem+json")
	if p.Status == 429 || p.Status == 503 {
		w.Header().Set("Retry-After", "3")
	}
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(p)
}
func body(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	if strings.Split(r.Header.Get("Content-Type"), ";")[0] != "application/json" {
		return nil, problem(415, "UNSUPPORTED_MEDIA_TYPE", "Требуется application/json")
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxRequestBytes))
	if err != nil {
		if _, ok := err.(*http.MaxBytesError); ok {
			return nil, problem(413, "PAYLOAD_TOO_LARGE", "Запрос превышает 1 МиБ")
		}
		return nil, problem(400, "INVALID_REQUEST", "Не удалось прочитать тело")
	}
	if !utf8.Valid(data) {
		return nil, problem(400, "INVALID_REQUEST", "Требуется UTF-8")
	}
	return data, nil
}
func idempotencyKey(r *http.Request) (string, error) {
	key := r.Header.Get("Idempotency-Key")
	if strings.TrimSpace(key) == "" || len(key) > 128 {
		return "", problem(400, "INVALID_REQUEST", "Нужен Idempotency-Key длиной 1–128 символов")
	}
	return key, nil
}
func expectedRevision(r *http.Request) (int64, error) {
	tag := r.Header.Get("If-Match")
	if tag == "" {
		return 0, problem(428, "PRECONDITION_REQUIRED", "Нужен актуальный If-Match")
	}
	n, err := strconv.ParseInt(strings.Trim(tag, "\""), 10, 64)
	if err != nil || n < 1 || tag != fmt.Sprintf("\"%d\"", n) {
		return 0, problem(400, "INVALID_REQUEST", "If-Match должен содержать один сильный ETag")
	}
	return n, nil
}
func (h HTTP) mutate(w http.ResponseWriter, r *http.Request, kind, action string) {
	key, err := idempotencyKey(r)
	if err != nil {
		writeProblem(w, asProblem(err))
		return
	}
	it := Item{ItemID: "item-1", Kind: kind, Action: action, ID: r.PathValue("id")}
	if action != "create" {
		it.ExpectedRevision, err = expectedRevision(r)
		if err != nil {
			writeProblem(w, asProblem(err))
			return
		}
	}
	if action == "delete" {
		data, readErr := io.ReadAll(io.LimitReader(r.Body, 2))
		if readErr != nil || len(data) != 0 {
			writeProblem(w, problem(400, "INVALID_REQUEST", "Удаление не содержит тела"))
			return
		}
	} else {
		data, readErr := body(w, r)
		if readErr != nil {
			writeProblem(w, asProblem(readErr))
			return
		}
		if action == "create" {
			var fields map[string]json.RawMessage
			if err = decode(data, &fields); err != nil || fields == nil {
				writeProblem(w, problem(400, "INVALID_REQUEST", "Ожидается JSON-объект без повторных ключей"))
				return
			}
			if err = json.Unmarshal(fields["external_id"], &it.ExternalID); err != nil {
				writeProblem(w, problem(400, "INVALID_REQUEST", "Нужен external_id"))
				return
			}
			delete(fields, "external_id")
			it.Data, _ = json.Marshal(fields)
		} else {
			it.Data = data
		}
	}
	h.accept(w, r, key, Batch{ClientRequestID: key, Items: []Item{it}})
}
func (h HTTP) batch(w http.ResponseWriter, r *http.Request) {
	key, err := idempotencyKey(r)
	if err != nil {
		writeProblem(w, asProblem(err))
		return
	}
	data, err := body(w, r)
	if err != nil {
		writeProblem(w, asProblem(err))
		return
	}
	var batch Batch
	if err = decode(data, &batch); err != nil {
		writeProblem(w, problem(400, "INVALID_REQUEST", err.Error()))
		return
	}
	h.accept(w, r, key, batch)
}
func (h HTTP) accept(w http.ResponseWriter, r *http.Request, key string, batch Batch) {
	if err := batch.Validate(); err != nil {
		writeProblem(w, asProblem(err))
		return
	}
	op, replay, err := h.Service.Store.Accept(r.Context(), requestSource(r), r.Method+" "+r.URL.Path, key, batch)
	if err != nil {
		writeProblem(w, asProblem(err))
		return
	}
	h.Service.Notify()
	code := 202
	if replay && (op.Status == "applied" || op.Status == "failed") {
		code = 200
	}
	w.Header().Set("Location", "/api/v1/operations/"+op.ID)
	w.Header().Set("Retry-After", "3")
	view := operationView(op)
	view["message"] = "Принято в обработку"
	if replay {
		view["message"] = "Возвращена ранее принятая операция"
	}
	writeJSON(w, code, view)
}
func operationView(op Operation) map[string]any {
	encoded, _ := json.Marshal(op)
	var view map[string]any
	_ = json.Unmarshal(encoded, &view)
	view["status_url"] = "/api/v1/operations/" + op.ID
	return view
}
func (h HTTP) operation(w http.ResponseWriter, r *http.Request) {
	op, err := h.Service.Store.Operation(r.Context(), requestSource(r).ID, r.PathValue("id"))
	if err != nil {
		writeProblem(w, asProblem(err))
		return
	}
	writeJSON(w, 200, operationView(op))
}
func (h HTTP) connection(w http.ResponseWriter, r *http.Request) {
	source := requestSource(r)
	mode := "mandatory_suite"
	if h.Service.Config.CatalogOnly {
		mode = "catalog_only"
	}
	writeJSON(w, 200, map[string]any{"contract_version": "1", "source_id": source.ID, "source_name": source.Name, "application_mode": "automatic", "check_mode": mode, "allowed_root_ids": source.AllowedRootIDs, "allow_root_creation": source.AllowRootCreation, "receipt": "HTTP 202 с operation_id; результат через GET /operations/{id}", "limits": map[string]int{"max_request_bytes": MaxRequestBytes, "max_batch_items": MaxBatchItems, "max_page_size": 100}})
}
func (h HTTP) get(w http.ResponseWriter, r *http.Request, kind string) {
	state, err := h.Service.Store.State(r.Context())
	if err != nil {
		writeProblem(w, asProblem(err))
		return
	}
	source := requestSource(r)
	e, ok := state.entity(kind, r.PathValue("id"))
	// Shared category definitions may be used without transferring their ownership.
	// Such reads contain no other source's external identifiers and are read-only.
	if kind == "category" && (!ok || e.SourceID != source.ID) && referenceVisible(state, source, kind, r.PathValue("id")) {
		for _, c := range state.Graph.Categories {
			if c.ID == r.PathValue("id") {
				encoded, _ := json.Marshal(categoryData(c))
				var doc map[string]any
				_ = json.Unmarshal(encoded, &doc)
				doc["id"], doc["readonly"] = c.ID, true
				writeJSON(w, 200, doc)
				return
			}
		}
	}
	if !ok || e.SourceID != source.ID {
		writeProblem(w, problem(404, "NOT_FOUND", "Объект не найден"))
		return
	}
	if e.Deleted {
		writeProblem(w, problem(410, "RESOURCE_DELETED", "Объект удалён"))
		return
	}
	if !canReadEntity(state, source, e) {
		writeProblem(w, problem(404, "NOT_FOUND", "Объект не найден"))
		return
	}
	doc, err := entityDocument(state, e)
	if err != nil {
		writeProblem(w, asProblem(err))
		return
	}
	w.Header().Set("ETag", fmt.Sprintf("\"%d\"", e.Revision))
	writeJSON(w, 200, doc)
}
func canReadEntity(state State, source Source, e Entity) bool {
	if e.SourceID != source.ID {
		return false
	}
	if e.Kind == "resource" {
		return referenceVisible(state, source, e.Kind, e.ID)
	}
	if e.Kind == "category" {
		return referenceVisible(state, source, e.Kind, e.ID)
	}
	for _, u := range state.Graph.Uses {
		if u.ID == e.ID {
			return referenceVisible(state, source, "resource", u.ConsumerID) && referenceVisible(state, source, "resource", u.ProviderID)
		}
	}
	return false
}

type cursor struct {
	Version string `json:"v"`
	Source  string `json:"s"`
	Kind    string `json:"k"`
	After   string `json:"a"`
	Filter  string `json:"f"`
	Created int64  `json:"t"`
}

func page(r *http.Request, version, source, kind string) (int, cursor, error) {
	limit := 100
	var err error
	if raw := r.URL.Query().Get("limit"); raw != "" {
		limit, err = strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > 100 {
			return 0, cursor{}, problem(400, "INVALID_REQUEST", "limit должен быть 1–100")
		}
	}
	c := cursor{Version: version, Source: source, Kind: kind, Filter: r.URL.Query().Get("external_id"), Created: time.Now().Unix()}
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		data, err := base64.RawURLEncoding.DecodeString(raw)
		if err != nil {
			return 0, c, problem(400, "INVALID_REQUEST", "Некорректный cursor")
		}
		var old cursor
		if err = decode(data, &old); err != nil || old.Source != source || old.Kind != kind || old.Filter != c.Filter {
			return 0, c, problem(400, "INVALID_REQUEST", "Курсор несовместим с запросом")
		}
		if old.Version != version || time.Now().Unix()-old.Created > 900 {
			return 0, c, problem(410, "PAGE_CURSOR_EXPIRED", "Каталог изменился или курсор истёк; начните перечисление заново")
		}
		c = old
	}
	return limit, c, nil
}
func nextCursor(c cursor, id string) string {
	c.After = id
	encoded, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(encoded)
}
func (h HTTP) list(w http.ResponseWriter, r *http.Request, kind string) {
	state, err := h.Service.Store.State(r.Context())
	if err != nil {
		writeProblem(w, asProblem(err))
		return
	}
	source := requestSource(r)
	limit, c, err := page(r, state.VersionID, source.ID, kind)
	if err != nil {
		writeProblem(w, asProblem(err))
		return
	}
	sort.Slice(state.Entities, func(i, j int) bool { return state.Entities[i].ID < state.Entities[j].ID })
	items := []map[string]any{}
	var next any
	last := ""
	for _, e := range state.Entities {
		if e.Kind != kind || e.Deleted || e.ID <= c.After || c.Filter != "" && e.ExternalID != c.Filter || !canReadEntity(state, source, e) {
			continue
		}
		if len(items) == limit {
			next = nextCursor(c, last)
			break
		}
		d, err := entityDocument(state, e)
		if err != nil {
			writeProblem(w, asProblem(err))
			return
		}
		items = append(items, d)
		last = e.ID
	}
	writeJSON(w, 200, map[string]any{"items": items, "next_cursor": next, "catalog_version": state.VersionID})
}
func (h HTTP) references(w http.ResponseWriter, r *http.Request) {
	state, err := h.Service.Store.State(r.Context())
	if err != nil {
		writeProblem(w, asProblem(err))
		return
	}
	source := requestSource(r)
	kind := r.URL.Query().Get("kind")
	collection := map[string]string{"category": "categories", "resource": "resources", "role": "roles", "person": "people", "group": "groups"}[kind]
	if collection == "" {
		writeProblem(w, problem(400, "INVALID_REQUEST", "Нужен kind: category/resource/role/person/group"))
		return
	}
	limit, c, err := page(r, state.VersionID, source.ID, "reference:"+kind)
	if err != nil {
		writeProblem(w, asProblem(err))
		return
	}
	g := graphForAuthority(state.Graph)
	if state.Authority.Config.Enabled {
		g = state.Authority.Config.Project(source.AccountID, g).Graph
	}
	rows := responsibility.Rows(g, collection)
	sort.Slice(rows, func(i, j int) bool { return responsibility.ID(rows[i], "id") < responsibility.ID(rows[j], "id") })
	items := []map[string]any{}
	last := ""
	var next any
	for _, row := range rows {
		id := responsibility.ID(row, "id")
		if id <= c.After || !referenceVisible(state, source, kind, id) {
			continue
		}
		if len(items) == limit {
			next = nextCursor(c, last)
			break
		}
		item := map[string]any{"id": id, "name": responsibility.ID(row, "name"), "usable": true}
		if kind == "resource" {
			item["usable_as_parent"] = true
		}
		items = append(items, item)
		last = id
	}
	writeJSON(w, 200, map[string]any{"items": items, "next_cursor": next})
}
func (h HTTP) validateBatch(w http.ResponseWriter, r *http.Request) {
	data, err := body(w, r)
	if err != nil {
		writeProblem(w, asProblem(err))
		return
	}
	var batch Batch
	if err = decode(data, &batch); err != nil {
		writeProblem(w, problem(400, "INVALID_REQUEST", err.Error()))
		return
	}
	if err = batch.Validate(); err != nil {
		writeProblem(w, asProblem(err))
		return
	}
	state, err := h.Service.Store.State(r.Context())
	if err != nil {
		writeProblem(w, asProblem(err))
		return
	}
	_, err = Build(state, requestSource(r), batch)
	failures := []*Problem{}
	if err != nil {
		failures = append(failures, asProblem(err))
	}
	writeJSON(w, 200, map[string]any{"valid": err == nil, "checked_at_catalog_version": state.VersionID, "requires_review": false, "errors": failures, "warnings": []string{}})
}
