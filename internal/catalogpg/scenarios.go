package catalogpg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

var ErrInvalidScenarios = errors.New("invalid additional scenarios")
var ErrScenariosChanged = errors.New("additional scenarios revision changed")

type ResearchRequest struct {
	RequesterID  string `json:"requester_id"`
	ResourceID   string `json:"resource_id"`
	AccessTypeID string `json:"access_type_id"`
	Purpose      string `json:"purpose"`
	DurationDays string `json:"duration_days"`
}

// Tasks are explicit independent expectations, never generated from a result.
// A stage number and exact candidates also distinguish ALL replacement tasks.
type ResearchTaskExpectation struct {
	TaskID       string   `json:"task_id"`
	ResourceID   string   `json:"resource_id"`
	Mode         string   `json:"mode"`
	Stage        int      `json:"stage"`
	CandidateIDs []string `json:"candidate_ids"`
}
type ResearchExpectation struct {
	State      string                    `json:"state"`
	ReasonCode string                    `json:"reason_code"`
	Note       string                    `json:"note"`
	CheckTasks bool                      `json:"check_tasks"`
	Tasks      []ResearchTaskExpectation `json:"tasks"`
}
type ResearchScenario struct {
	ID          string              `json:"id"`
	Title       string              `json:"title"`
	Request     ResearchRequest     `json:"request"`
	VirtualIDs  []string            `json:"virtual_ids"`
	Expectation ResearchExpectation `json:"expectation"`
	Source      string              `json:"source"`
}
type ResearchScenarios struct {
	Revision  int64              `json:"revision"`
	Scenarios []ResearchScenario `json:"scenarios"`
}

func validResearchText(text string, max int, required bool) bool {
	return len(text) <= max && (!required || strings.TrimSpace(text) != "")
}
func uniqueResearchIDs(ids []string, max int) bool {
	if len(ids) > max {
		return false
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if !validResearchText(id, 1000, true) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

// References may intentionally belong to an older snapshot. Compatibility is
// checked when applying the scenario to the operator's selected snapshot.
func ValidateResearchScenarios(items []ResearchScenario) error {
	if len(items) > 50 {
		return ErrInvalidScenarios
	}
	seen := map[string]bool{}
	for _, item := range items {
		e := item.Expectation
		r := item.Request
		if !validResearchText(item.ID, 200, true) || seen[item.ID] || !validResearchText(item.Title, 200, true) || !validResearchText(item.Source, 1000, false) || !validResearchText(e.Note, 4000, true) || !validResearchText(e.ReasonCode, 100, false) || !uniqueResearchIDs(item.VirtualIDs, 32) {
			return ErrInvalidScenarios
		}
		seen[item.ID] = true
		if e.State != "ready" && e.State != "unresolved" {
			return ErrInvalidScenarios
		}
		if e.State == "unresolved" && strings.TrimSpace(e.ReasonCode) == "" {
			return ErrInvalidScenarios
		}
		if e.State == "unresolved" && e.CheckTasks {
			return ErrInvalidScenarios
		}
		for _, v := range []string{r.RequesterID, r.ResourceID, r.AccessTypeID} {
			if !validResearchText(v, 1000, true) {
				return ErrInvalidScenarios
			}
		}
		if !validResearchText(r.Purpose, 1000, false) || strings.TrimSpace(r.Purpose) != r.Purpose || len(r.DurationDays) > 1000 {
			return ErrInvalidScenarios
		}
		if value := strings.TrimSpace(r.DurationDays); value != "" {
			for _, ch := range value {
				if ch < '0' || ch > '9' {
					return ErrInvalidScenarios
				}
			}
			n, err := strconv.ParseUint(value, 10, 32)
			if err != nil || n == 0 {
				return ErrInvalidScenarios
			}
		}
		if len(e.Tasks) > 100 || e.CheckTasks && len(e.Tasks) == 0 {
			return ErrInvalidScenarios
		}
		for _, task := range e.Tasks {
			if !validResearchText(task.TaskID, 1000, true) || !validResearchText(task.ResourceID, 1000, true) || (task.Mode != "any_one" && task.Mode != "all") || task.Stage < 1 || task.Stage > 100 || len(task.CandidateIDs) == 0 || !uniqueResearchIDs(task.CandidateIDs, 200) {
				return ErrInvalidScenarios
			}
		}
	}
	data, err := json.Marshal(items)
	if err != nil || len(data) > 512<<10 {
		return fmt.Errorf("%w: maximum 512 KiB", ErrInvalidScenarios)
	}
	return nil
}
func (s *Store) ResearchScenarios(ctx context.Context) (ResearchScenarios, error) {
	var out ResearchScenarios
	var data []byte
	err := s.pool.QueryRow(ctx, `SELECT revision,scenarios_json FROM operator_research_scenarios WHERE singleton=true`).Scan(&out.Revision, &data)
	if err != nil {
		return out, err
	}
	err = json.Unmarshal(data, &out.Scenarios)
	return out, err
}
func (s *Store) UpdateResearchScenarios(ctx context.Context, expected int64, items []ResearchScenario) (ResearchScenarios, error) {
	if expected < 0 {
		return ResearchScenarios{}, ErrInvalidScenarios
	}
	if items == nil {
		items = []ResearchScenario{}
	}
	if err := ValidateResearchScenarios(items); err != nil {
		return ResearchScenarios{}, err
	}
	data, _ := json.Marshal(items)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ResearchScenarios{}, err
	}
	defer tx.Rollback(ctx)
	out := ResearchScenarios{Scenarios: items}
	err = tx.QueryRow(ctx, `UPDATE operator_research_scenarios SET revision=revision+1,scenarios_json=$2,updated_at=now() WHERE singleton=true AND revision=$1 RETURNING revision`, expected, data).Scan(&out.Revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, ErrScenariosChanged
	}
	if err != nil {
		return out, err
	}
	if err = ctx.Err(); err != nil {
		return out, err
	}
	if err = tx.Commit(ctx); err != nil {
		return out, err
	}
	return out, nil
}
