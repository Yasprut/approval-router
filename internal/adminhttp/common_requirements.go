package adminhttp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"

	"approvalrouter/internal/catalog"
	"approvalrouter/internal/catalogpg"
)

// Editing local configuration cannot strip, downgrade or introduce protected
// requirements through JSON. Administrators make such changes explicitly.
func (s Server) authorizeCommonChanges(r *http.Request, before, after []byte) error {
	if s.Access == nil || requestActor(r.Context()).Role == "admin" && chief(r) {
		return nil
	}
	if err := commonConfigurationUnchanged(before, after); err != nil {
		return err
	}
	return nil
}

func commonConfigurationUnchanged(before, after []byte) error {
	var b, a catalog.Graph
	if err := json.Unmarshal(before, &b); err != nil {
		return err
	}
	if err := json.Unmarshal(after, &a); err != nil {
		return err
	}
	protected := func(g catalog.Graph) map[string]catalog.Policy {
		out := map[string]catalog.Policy{}
		for _, p := range g.Policies {
			if p.Protected {
				out[p.ID] = p
			}
		}
		return out
	}
	// JSON compares nil and empty optional lists identically after canonicalization.
	equal := func(a, b any) bool { x, _ := json.Marshal(a); y, _ := json.Marshal(b); return bytes.Equal(x, y) }
	bs, as := b.CommonStages, a.CommonStages
	if len(bs) == 0 {
		bs = nil
	}
	if len(as) == 0 {
		as = nil
	}
	if !equal(bs, as) || !equal(protected(b), protected(a)) {
		return fmt.Errorf("%w: общие этапы и защищённые политики изменяет администратор; предложите явное исключение с причиной и областью", ErrForbidden)
	}
	return nil
}

type commonWarning struct {
	Code     string `json:"code"`
	Message  string `json:"message"`
	EntityID string `json:"entity_id,omitempty"`
}

// Warnings describe configuration changes, never evaluate policy applicability
// in Go. Conservative resource warnings include ancestor moves and attributes.
func commonChangeWarnings(before, after []byte) ([]commonWarning, error) {
	if _, err := catalog.ParseGraph(before); err != nil {
		return nil, err
	}
	if _, err := catalog.ParseGraph(after); err != nil {
		return nil, err
	}
	var bg, ag catalog.Graph
	_ = json.Unmarshal(before, &bg)
	_ = json.Unmarshal(after, &ag)
	out := []commonWarning{}
	protected := map[string]catalog.Policy{}
	for _, p := range bg.Policies {
		if p.Protected {
			protected[p.ID] = p
		}
	}
	for _, p := range ag.Policies {
		if p.Protected {
			protected[p.ID] = p
		}
	}
	if len(protected) == 0 && len(bg.CommonStages) == 0 && len(ag.CommonStages) == 0 {
		return out, nil
	}
	if !reflect.DeepEqual(bg.CommonStages, ag.CommonStages) {
		out = append(out, commonWarning{Code: "common_stages_changed", Message: "Изменены общие этапы или их порядок. Это влияет на все использующие их ресурсы."})
	}
	oldPolicies := map[string]catalog.Policy{}
	newPolicies := map[string]catalog.Policy{}
	for _, p := range bg.Policies {
		oldPolicies[p.ID] = p
	}
	for _, p := range ag.Policies {
		newPolicies[p.ID] = p
	}
	// Catalog order makes the review deterministic, including deleted policies.
	seen := map[string]bool{}
	for _, p := range append(append([]catalog.Policy(nil), bg.Policies...), ag.Policies...) {
		if seen[p.ID] {
			continue
		}
		seen[p.ID] = true
		old, oldOK := oldPolicies[p.ID]
		next, nextOK := newPolicies[p.ID]
		if oldOK == nextOK && reflect.DeepEqual(old, next) {
			continue
		}
		if old.Protected || next.Protected {
			out = append(out, commonWarning{Code: "protected_policy_changed", EntityID: p.ID, Message: "Изменено защищённое общее требование «" + p.Name + "», его условия, область или задачи."})
		}
		if !next.Protected && nextOK && ag.PolicySemanticsVersion >= catalog.MixedParallelPolicySemanticsVersion {
			for _, task := range next.Tasks {
				for _, stage := range ag.CommonStages {
					if task.Position == stage.ID {
						out = append(out, commonWarning{Code: "mixed_parallel_task_changed", EntityID: p.ID, Message: "Обычная задача «" + p.Name + "» в общей параллельной позиции «" + stage.Name + "». Её область и защита остаются собственными; проверьте совместную готовность задач."})
					}
				}
			}
		}
		if old.ExceptionReason != "" || next.ExceptionReason != "" {
			out = append(out, commonWarning{Code: "protected_exception_changed", EntityID: p.ID, Message: "Изменено явное исключение «" + p.Name + "». Причина: " + next.ExceptionReason})
		}
	}
	oldResources := map[string]catalog.Resource{}
	newResources := map[string]catalog.Resource{}
	for _, v := range bg.Resources {
		oldResources[v.ID] = v
	}
	for _, v := range ag.Resources {
		newResources[v.ID] = v
	}
	seen = map[string]bool{}
	for _, v := range append(append([]catalog.Resource(nil), bg.Resources...), ag.Resources...) {
		if seen[v.ID] {
			continue
		}
		seen[v.ID] = true
		old, oldOK := oldResources[v.ID]
		next, nextOK := newResources[v.ID]
		if old.LayoutID != next.LayoutID || !reflect.DeepEqual(old.AccessLayoutIDs, next.AccessLayoutIDs) {
			out = append(out, commonWarning{Code: "layout_assignment_changed", EntityID: v.ID, Message: "Изменён назначенный порядок ресурса «" + v.Name + "». Проверьте размещение подходящих задач; защищённые требования сохраняются."})
		}
		if oldOK != nextOK || old.CategoryID != next.CategoryID || old.ParentID != next.ParentID || old.Requestable != next.Requestable || !reflect.DeepEqual(old.Attributes, next.Attributes) || !reflect.DeepEqual(old.DisabledAccessTypeIDs, next.DisabledAccessTypeIDs) {
			out = append(out, commonWarning{Code: "resource_coverage_changed", EntityID: v.ID, Message: "Изменён ресурс «" + v.Name + "»: проверьте охват общих требований для него и потомков. Категория, дерево и явные атрибуты могут менять применимость политик."})
		}
	}
	return out, nil
}

func (s Server) draftCommonBase(r *http.Request, baseID string) ([]byte, error) {
	if baseID == "" {
		return []byte(catalogpg.EmptyBranchGraph), nil
	}
	v, err := s.Catalog.Prepared(r.Context(), baseID)
	return v.SnapshotJSON, err
}
