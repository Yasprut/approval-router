package integration

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"sort"

	"approvalrouter/internal/catalog"
	"approvalrouter/internal/responsibility"
)

type Plan struct {
	Graph   catalog.Graph
	Creates []Entity
	Results []EntityResult
}

// Build changes a copy of one pinned graph. Forward references are resolved
// after reserving all in-memory IDs; only the final complete graph is validated.
func Build(state State, source Source, batch Batch) (Plan, error) {
	var plan Plan
	if err := batch.Validate(); err != nil {
		return plan, err
	}
	data, _ := json.Marshal(state.Graph)
	if err := json.Unmarshal(data, &plan.Graph); err != nil {
		return plan, err
	}
	expanded := state
	expanded.Entities = append([]Entity(nil), state.Entities...)
	records := make(map[string]Entity)
	for _, it := range batch.Items {
		var e Entity
		if it.Action == "create" {
			if old, ok := expanded.external(source.ID, it.Kind, it.ExternalID); ok {
				code := "EXTERNAL_ID_EXISTS"
				if old.Deleted {
					code = "EXTERNAL_ID_RETIRED"
				}
				return plan, itemProblem(it, problem(409, code, "Внешний ID уже использован"))
			}
			e = Entity{Kind: it.Kind, ID: newID("int_" + it.Kind + "_"), SourceID: source.ID, ExternalID: it.ExternalID}
			plan.Creates = append(plan.Creates, e)
			expanded.Entities = append(expanded.Entities, e)
		} else {
			var ok bool
			e, ok = state.entity(it.Kind, it.ID)
			if !ok || e.SourceID != source.ID {
				return plan, itemProblem(it, problem(404, "NOT_FOUND", "Объект не принадлежит источнику"))
			}
			if e.Deleted {
				return plan, itemProblem(it, problem(410, "RESOURCE_DELETED", "Объект удалён"))
			}
			if e.Revision != it.ExpectedRevision {
				return plan, itemProblem(it, problem(412, "REVISION_CONFLICT", "Ревизия объекта изменилась"))
			}
			if state.Authority.Config.Enabled {
				g := graphForAuthority(state.Graph)
				collection := map[string]string{"resource": "resources", "category": "categories", "relation": "uses"}[it.Kind]
				canEdit := false
				for _, row := range responsibility.Rows(g, collection) {
					if responsibility.ID(row, "id") == e.ID {
						for _, area := range state.Authority.Config.EntityAreas(g, collection, row) {
							canEdit = canEdit || state.Authority.Config.Can(source.AccountID, area, "edit")
						}
					}
				}
				if !canEdit {
					return plan, itemProblem(it, problem(403, "FORBIDDEN", "Право изменения объекта отозвано или не предоставлено"))
				}
			}
		}
		records[it.ItemID] = e
	}
	for _, kind := range []string{"category", "resource", "relation"} {
		for _, it := range batch.Items {
			if it.Kind != kind || it.Action == "delete" {
				continue
			}
			e := records[it.ItemID]
			var err error
			switch kind {
			case "category":
				err = applyCategory(&plan.Graph, e, source, it)
			case "resource":
				err = applyResource(&plan.Graph, expanded, e, source, it)
			case "relation":
				err = applyRelation(&plan.Graph, expanded, e, source, it)
			}
			if err != nil {
				return plan, itemProblem(it, err)
			}
		}
	}
	for _, it := range batch.Items {
		if it.Action == "delete" {
			removeEntity(&plan.Graph, it.Kind, it.ID)
		}
	}
	// Rights are checked against both old and final placement. Moving an object
	// cannot take it outside the configured roots or move another source's data.
	for _, it := range batch.Items {
		e := records[it.ItemID]
		if it.Kind == "resource" {
			if it.Action != "create" {
				if err := checkResourceRoot(state, source, e.ID); err != nil {
					return plan, itemProblem(it, err)
				}
			}
			if it.Action != "delete" {
				after := expanded
				after.Graph = plan.Graph
				if err := checkResourceRoot(after, source, e.ID); err != nil {
					return plan, itemProblem(it, err)
				}
			}
		}
		if it.Kind == "relation" {
			for _, g := range []catalog.Graph{state.Graph, plan.Graph} {
				for _, u := range g.Uses {
					if u.ID == e.ID {
						for _, id := range []string{u.ConsumerID, u.ProviderID} {
							view := expanded
							view.Graph = g
							if err := checkResourceRoot(view, source, id); err != nil {
								return plan, itemProblem(it, err)
							}
						}
					}
				}
			}
		}
	}
	if err := plan.Graph.Validate(); err != nil {
		code := "INVALID_GRAPH"
		status := 422
		for _, it := range batch.Items {
			if it.Action == "delete" {
				code = "DEPENDENCIES_EXIST"
				status = 409
				break
			}
		}
		detail := err.Error()
		if state.Authority.Config.Enabled && !state.Authority.Config.Chief(source.AccountID) {
			detail = "Изменение нарушает целостность каталога; проверьте свои атрибуты, ссылки и зависимости"
		}
		return plan, problem(status, code, detail)
	}
	if err := authorizeGraph(source, state, plan.Graph); err != nil {
		return plan, err
	}
	for _, it := range batch.Items {
		e := records[it.ItemID]
		effect := "updated"
		revision := e.Revision + 1
		switch it.Action {
		case "create":
			effect = "created"
		case "delete":
			effect = "deleted"
		}
		if it.Action == "update" && reflect.DeepEqual(nativeValue(state.Graph, it.Kind, e.ID), nativeValue(plan.Graph, it.Kind, e.ID)) {
			effect = "unchanged"
			revision = e.Revision
		}
		plan.Results = append(plan.Results, EntityResult{ItemID: it.ItemID, Kind: it.Kind, ID: e.ID, ExternalID: e.ExternalID, Revision: revision, Effect: effect})
	}
	return plan, nil
}

func itemProblem(it Item, err error) error {
	if p, ok := err.(*Problem); ok {
		copy := *p
		copy.ItemID = it.ItemID
		return &copy
	}
	return &Problem{Type: "urn:catalog-integration:problem:invalid-request", Title: "Invalid request", Status: 400, Code: "INVALID_REQUEST", Detail: err.Error(), ItemID: it.ItemID}
}
func requiredFields(raw []byte, names ...string) error {
	var fields map[string]json.RawMessage
	if err := decode(raw, &fields); err != nil {
		return problem(400, "INVALID_REQUEST", err.Error())
	}
	if fields == nil {
		return problem(400, "INVALID_REQUEST", "Ожидается JSON-объект")
	}
	for _, name := range names {
		v, ok := fields[name]
		if !ok || string(v) == "null" && name != "parent" {
			return problem(400, "INVALID_REQUEST", "Не передано обязательное поле "+name)
		}
	}
	return nil
}

func applyCategory(g *catalog.Graph, e Entity, source Source, it Item) error {
	var d CategoryData
	current := catalog.Category{ID: e.ID, OwnerAreaID: source.OwnerAreaID, OriginAreaID: source.OwnerAreaID}
	index := -1
	for i, c := range g.Categories {
		if c.ID == e.ID {
			current = c
			index = i
		}
	}
	if it.Action == "update" {
		encoded, _ := json.Marshal(categoryData(current))
		d = categoryData(current)
		merged, err := mergePatch(encoded, it.Data)
		if err != nil {
			return err
		}
		if err = decode(merged, &d); err != nil {
			return err
		}
	} else {
		if err := requiredFields(it.Data, "name", "access_types", "attribute_definitions"); err != nil {
			return err
		}
		if err := decode(it.Data, &d); err != nil {
			return err
		}
	}
	if len(d.AccessTypes) == 0 {
		return problem(422, "INVALID_REQUEST", "Нужен хотя бы один вид доступа")
	}
	current.Name = d.Name
	if it.Action == "create" || hasField(it.Data, "access_types") {
		current.AccessTypes = []catalog.Named{}
		for _, n := range d.AccessTypes {
			current.AccessTypes = append(current.AccessTypes, catalog.Named{ID: n.ID, Name: n.Name})
		}
	}
	if it.Action == "create" || hasField(it.Data, "attribute_definitions") {
		current.Attributes = []catalog.AttributeDefinition{}
		for _, a := range d.AttributeDefinitions {
			definition := catalog.AttributeDefinition{ID: a.ID, Name: a.Name, Kind: a.Type}
			if a.AllowedValues != nil {
				if a.Type != "string" || len(a.AllowedValues) == 0 {
					return problem(422, "INVALID_ATTRIBUTE", "allowed_values требует строковый атрибут и непустой список")
				}
				definition.RestrictValues = true
				for _, v := range a.AllowedValues {
					definition.Values = append(definition.Values, catalog.Named{ID: v, Name: v})
				}
			}
			current.Attributes = append(current.Attributes, definition)
		}
	}
	if index >= 0 {
		g.Categories[index] = current
	} else {
		g.Categories = append(g.Categories, current)
	}
	return nil
}
func categoryData(c catalog.Category) CategoryData {
	d := CategoryData{Name: c.Name, AccessTypes: []Named{}, AttributeDefinitions: []AttributeDefinition{}}
	for _, n := range c.AccessTypes {
		d.AccessTypes = append(d.AccessTypes, Named{ID: n.ID, Name: n.Name})
	}
	for _, a := range c.Attributes {
		v := AttributeDefinition{ID: a.ID, Name: a.Name, Type: a.Kind}
		if a.RestrictValues {
			v.AllowedValues = []string{}
			for _, n := range a.Values {
				v.AllowedValues = append(v.AllowedValues, n.ID)
			}
		}
		d.AttributeDefinitions = append(d.AttributeDefinitions, v)
	}
	return d
}
func applyResource(g *catalog.Graph, state State, e Entity, source Source, it Item) error {
	current := catalog.Resource{ID: e.ID, OwnerAreaID: source.OwnerAreaID}
	index := -1
	for i, r := range g.Resources {
		if r.ID == e.ID {
			current = r
			index = i
		}
	}
	var d ResourceData
	if it.Action == "update" {
		original := resourceData(*g, current)
		encoded, _ := json.Marshal(original)
		merged, err := mergePatch(encoded, it.Data)
		if err != nil {
			return err
		}
		if err = decode(merged, &d); err != nil {
			return err
		}
	} else {
		if err := requiredFields(it.Data, "name", "category", "parent", "requestable", "attributes", "responsibles"); err != nil {
			return err
		}
		if err := decode(it.Data, &d); err != nil {
			return err
		}
	}
	categoryID, err := resolve(state, source, "category", d.Category)
	if err != nil {
		return err
	}
	current.Name = d.Name
	current.CategoryID = categoryID
	current.ParentID = ""
	if d.Parent != nil {
		id, err := resolve(state, source, "resource", *d.Parent)
		if err != nil {
			return err
		}
		current.ParentID = id
	}
	if it.Action == "create" {
		if current.ParentID == "" {
			if !source.AllowRootCreation {
				return problem(403, "FORBIDDEN", "Создание корневого ресурса не разрешено")
			}
		} else if state.Authority.Config.Enabled {
			current.OwnerAreaID = state.Authority.Config.ResourceArea(graphForAuthority(*g), current.ParentID)
		}
	}
	current.Requestable = d.Requestable
	current.Attributes = d.Attributes
	if index >= 0 {
		g.Resources[index] = current
	} else {
		g.Resources = append(g.Resources, current)
	}
	if it.Action == "update" && !hasField(it.Data, "responsibles") {
		return nil
	}
	assignments := []catalog.Assignment{}
	for _, a := range g.Assignments {
		if a.ResourceID != e.ID {
			assignments = append(assignments, a)
		}
	}
	for _, r := range d.Responsibles {
		if !referenceVisible(state, source, "role", r.RoleID) || !referenceVisible(state, source, r.Subject.Type, r.Subject.ID) {
			return problem(403, "FORBIDDEN", "Назначение ссылается на недоступную роль или субъекта")
		}
		encoded, _ := json.Marshal([]string{e.ID, r.RoleID, r.Subject.Type, r.Subject.ID})
		hash := sha256.Sum256(encoded)
		assignments = append(assignments, catalog.Assignment{ID: "int_assignment_" + hex.EncodeToString(hash[:]), ResourceID: e.ID, RoleID: r.RoleID, SubjectKind: r.Subject.Type, SubjectID: r.Subject.ID})
	}
	g.Assignments = assignments
	return nil
}
func resourceData(g catalog.Graph, r catalog.Resource) ResourceData {
	d := ResourceData{Name: r.Name, Category: Reference{ID: r.CategoryID}, Requestable: r.Requestable, Attributes: r.Attributes, Responsibles: []Responsible{}}
	if r.ParentID != "" {
		d.Parent = &Reference{ID: r.ParentID}
	}
	if d.Attributes == nil {
		d.Attributes = map[string]json.RawMessage{}
	}
	for _, a := range g.Assignments {
		if a.ResourceID == r.ID {
			d.Responsibles = append(d.Responsibles, Responsible{RoleID: a.RoleID, Subject: Subject{Type: a.SubjectKind, ID: a.SubjectID}})
		}
	}
	return d
}
func applyRelation(g *catalog.Graph, state State, e Entity, source Source, it Item) error {
	if err := requiredFields(it.Data, "type", "from", "to"); err != nil {
		return err
	}
	var d RelationData
	if err := decode(it.Data, &d); err != nil {
		return err
	}
	if d.Type != "uses" {
		return problem(422, "INVALID_REQUEST", "Поддерживается только связь uses")
	}
	from, err := resolve(state, source, "resource", d.From)
	if err != nil {
		return err
	}
	to, err := resolve(state, source, "resource", d.To)
	if err != nil {
		return err
	}
	for _, u := range g.Uses {
		if u.ConsumerID == from && u.ProviderID == to {
			return problem(409, "DUPLICATE_RELATION", "Связь уже существует")
		}
	}
	g.Uses = append(g.Uses, catalog.Use{ID: e.ID, ConsumerID: from, ProviderID: to})
	return nil
}
func mergePatch(original, patch []byte) ([]byte, error) {
	var a, b map[string]json.RawMessage
	if err := decode(original, &a); err != nil {
		return nil, err
	}
	if err := decode(patch, &b); err != nil {
		return nil, err
	}
	if b == nil || len(b) == 0 {
		return nil, problem(400, "INVALID_REQUEST", "PATCH требует непустой объект")
	}
	for k, v := range b {
		if _, ok := a[k]; !ok {
			return nil, problem(400, "INVALID_REQUEST", "Неизвестное или неизменяемое поле "+k)
		}
		if string(v) == "null" && k != "parent" {
			return nil, problem(400, "INVALID_REQUEST", "null не разрешён для "+k)
		}
		a[k] = v
	}
	return json.Marshal(a)
}
func removeEntity(g *catalog.Graph, kind, id string) {
	switch kind {
	case "resource":
		out := []catalog.Resource{}
		for _, r := range g.Resources {
			if r.ID != id {
				out = append(out, r)
			}
		}
		g.Resources = out
		a := []catalog.Assignment{}
		for _, v := range g.Assignments {
			if v.ResourceID != id {
				a = append(a, v)
			}
		}
		g.Assignments = a
	case "relation":
		out := []catalog.Use{}
		for _, r := range g.Uses {
			if r.ID != id {
				out = append(out, r)
			}
		}
		g.Uses = out
	}
}
func resolve(state State, source Source, kind string, ref Reference) (string, error) {
	if (ref.ID == "") == (ref.ExternalID == "") {
		return "", problem(400, "INVALID_REQUEST", "Ссылка требует ровно одно из id/external_id")
	}
	if ref.ID != "" {
		if !referenceVisible(state, source, kind, ref.ID) {
			return "", problem(404, "REFERENCE_NOT_FOUND", "Ссылка неизвестна или недоступна")
		}
		return ref.ID, nil
	}
	if e, ok := state.external(source.ID, kind, ref.ExternalID); ok && !e.Deleted {
		return e.ID, nil
	}
	return "", problem(422, "REFERENCE_NOT_FOUND", "Внешний ID ссылки не найден: "+ref.ExternalID)
}
func graphForAuthority(g catalog.Graph) responsibility.Graph {
	encoded, _ := json.Marshal(g)
	parsed, _ := responsibility.Parse(encoded)
	return parsed
}
func referenceVisible(state State, source Source, kind, id string) bool {
	collection := map[string]string{"category": "categories", "resource": "resources", "role": "roles", "group": "groups", "person": "people"}[kind]
	if collection == "" {
		return false
	}
	graph := graphForAuthority(state.Graph)
	if state.Authority.Config.Enabled {
		if kind == "resource" && !state.Authority.Config.Can(source.AccountID, state.Authority.Config.ResourceArea(graph, id), "view") {
			return false
		}
		graph = state.Authority.Config.Project(source.AccountID, graph).Graph
	}
	for _, row := range responsibility.Rows(graph, collection) {
		if responsibility.ID(row, "id") == id {
			if kind == "resource" {
				return checkResourceRoot(state, source, id) == nil
			}
			return true
		}
	}
	return false
}
func checkResourceRoot(state State, source Source, id string) error {
	resources := map[string]catalog.Resource{}
	for _, r := range state.Graph.Resources {
		resources[r.ID] = r
	}
	cursor := id
	for n := 0; n <= len(resources); n++ {
		r, ok := resources[cursor]
		if !ok {
			break
		}
		for _, root := range source.AllowedRootIDs {
			if root == cursor {
				return nil
			}
		}
		if r.ParentID == "" && source.AllowRootCreation {
			if e, ok := state.entity("resource", cursor); ok && e.SourceID == source.ID {
				return nil
			}
		}
		cursor = r.ParentID
	}
	return problem(403, "FORBIDDEN", "Ресурс вне разрешённых корней источника")
}
func authorizeGraph(source Source, state State, after catalog.Graph) error {
	c := state.Authority.Config
	if !c.Enabled {
		return nil
	}
	beforeGraph := graphForAuthority(state.Graph)
	afterGraph := graphForAuthority(after)
	if err := c.AuthorizeEdit(source.AccountID, beforeGraph, afterGraph); err != nil {
		return problem(403, "FORBIDDEN", err.Error())
	}
	for _, area := range c.Affected(beforeGraph, afterGraph) {
		if !c.Can(source.AccountID, area, "publish") {
			return problem(403, "FORBIDDEN", "Для автоматического применения нужно право публикации всех затронутых областей")
		}
	}
	return nil
}
func nativeValue(g catalog.Graph, kind, id string) any {
	var value any
	switch kind {
	case "category":
		for _, c := range g.Categories {
			if c.ID == id {
				value = c
			}
		}
	case "resource":
		for _, r := range g.Resources {
			if r.ID == id {
				a := []catalog.Assignment{}
				for _, v := range g.Assignments {
					if v.ResourceID == id {
						a = append(a, v)
					}
				}
				sort.Slice(a, func(i, j int) bool { return a[i].ID < a[j].ID })
				value = struct {
					Resource    catalog.Resource
					Assignments []catalog.Assignment
				}{r, a}
			}
		}
	case "relation":
		for _, r := range g.Uses {
			if r.ID == id {
				value = r
			}
		}
	}
	encoded, _ := json.Marshal(value)
	var canonical any
	_ = json.Unmarshal(encoded, &canonical)
	return canonical
}
func catalogOnlyGraph(g catalog.Graph) bool {
	return len(g.Policies) == 0 && len(g.Layouts) == 0 && len(g.CommonStages) == 0
}
func entityDocument(state State, e Entity) (map[string]any, error) {
	var d any
	switch e.Kind {
	case "category":
		for _, c := range state.Graph.Categories {
			if c.ID == e.ID {
				d = categoryData(c)
			}
		}
	case "resource":
		for _, r := range state.Graph.Resources {
			if r.ID == e.ID {
				d = resourceData(state.Graph, r)
			}
		}
	case "relation":
		for _, r := range state.Graph.Uses {
			if r.ID == e.ID {
				d = RelationData{Type: "uses", From: Reference{ID: r.ConsumerID}, To: Reference{ID: r.ProviderID}}
			}
		}
	}
	if d == nil {
		return nil, problem(410, "RESOURCE_DELETED", "Объект удалён")
	}
	encoded, err := json.Marshal(d)
	if err != nil {
		return nil, err
	}
	var doc map[string]any
	if err = json.Unmarshal(encoded, &doc); err != nil {
		return nil, err
	}
	doc["id"] = e.ID
	doc["source_id"] = e.SourceID
	doc["external_id"] = e.ExternalID
	doc["revision"] = e.Revision
	return doc, nil
}

func hasField(raw []byte, key string) bool {
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)
	_, ok := fields[key]
	return ok
}
