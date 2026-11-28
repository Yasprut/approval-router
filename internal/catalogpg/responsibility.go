package catalogpg

import (
	"approvalrouter/internal/responsibility"
	"context"
	"encoding/json"
	"errors"
)

var ErrAuthorityChanged = errors.New("полномочия изменились; перечитайте настройки и одобрения")

func (s *Store) Responsibility(ctx context.Context) (responsibility.Document, error) {
	var d responsibility.Document
	var data []byte
	err := s.pool.QueryRow(ctx, `SELECT revision,config_json FROM cabinet_responsibility WHERE singleton=true`).Scan(&d.Revision, &data)
	if err == nil {
		err = json.Unmarshal(data, &d.Config)
	}
	return d, err
}
func (s *Store) UpdateResponsibility(ctx context.Context, account string, expected int64, next responsibility.Config) (responsibility.Document, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return responsibility.Document{}, err
	}
	defer tx.Rollback(ctx)
	var d responsibility.Document
	var data []byte
	err = tx.QueryRow(ctx, `SELECT revision,config_json FROM cabinet_responsibility WHERE singleton=true FOR UPDATE`).Scan(&d.Revision, &data)
	if err != nil {
		return d, err
	}
	if d.Revision != expected {
		return d, ErrAuthorityChanged
	}
	if err = json.Unmarshal(data, &d.Config); err != nil {
		return d, err
	}
	graphs := []responsibility.Graph{}
	if d.Config.Enabled && !d.Config.Chief(account) {
		var snapshot []byte
		err = tx.QueryRow(ctx, `SELECT v.snapshot_json FROM active_catalog_version a JOIN catalog_versions v ON v.id=a.version_id`).Scan(&snapshot)
		if err != nil {
			return d, err
		}
		g, e := responsibility.Parse(snapshot)
		if e != nil {
			return d, e
		}
		graphs = append(graphs, g)
	}
	if err = d.Config.AuthorizeConfigChange(account, next, graphs...); err != nil {
		return d, err
	}
	data, err = json.Marshal(next)
	if err != nil {
		return d, err
	}
	_, err = tx.Exec(ctx, `UPDATE cabinet_responsibility SET revision=revision+1,config_json=$1 WHERE singleton=true`, data)
	if err != nil {
		return d, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO cabinet_responsibility_events(revision,actor_id,config_json) VALUES($1,$2,$3)`, d.Revision+1, account, data)
	if err != nil {
		return d, err
	}
	if err = tx.Commit(ctx); err != nil {
		return d, err
	}
	return responsibility.Document{Revision: d.Revision + 1, Config: next}, nil
}

type AreaApproval struct {
	AreaID  string `json:"area_id"`
	ActorID string `json:"actor_id"`
}

func (s *Store) ApproveArea(ctx context.Context, id, actor, area, candidate string, prRevision, authorityRevision int64) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var current int64
	var config []byte
	if err = tx.QueryRow(ctx, `SELECT revision,config_json FROM cabinet_responsibility WHERE singleton=true FOR SHARE`).Scan(&current, &config); err != nil {
		return err
	}
	if current != authorityRevision {
		return ErrAuthorityChanged
	}
	var c responsibility.Config
	if err = json.Unmarshal(config, &c); err != nil {
		return err
	}
	if !c.Can(actor, area, "review") {
		return responsibility.ErrDenied
	}
	p, err := openPR(ctx, tx, id, prRevision)
	if err != nil {
		return err
	}
	if p.AuthorID == actor || p.CandidateVersionID != candidate || candidate == "" {
		return responsibility.ErrDenied
	}
	_, err = tx.Exec(ctx, `INSERT INTO cabinet_area_approvals(pr_id,pr_revision,candidate_id,authority_revision,area_id,actor_id) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`, id, prRevision, candidate, authorityRevision, area, actor)
	if err != nil {
		return err
	}
	if err = prEvent(ctx, tx, id, actor, "area_approved", "Рассмотрена область: "+area); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func (s *Store) AreaApprovals(ctx context.Context, p PullRequest, revision int64) ([]AreaApproval, error) {
	rows, err := s.pool.Query(ctx, `SELECT area_id,actor_id FROM cabinet_area_approvals WHERE pr_id=$1 AND pr_revision=$2 AND candidate_id=$3 AND authority_revision=$4 ORDER BY area_id,actor_id`, p.ID, p.Revision, p.CandidateVersionID, revision)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AreaApproval{}
	for rows.Next() {
		var a AreaApproval
		if err = rows.Scan(&a.AreaID, &a.ActorID); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Hold through a mutation so revocation cannot race its authorization check.
func (s *Store) GuardAuthority(ctx context.Context, expected int64) (func(), error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	var current int64
	if err = tx.QueryRow(ctx, `SELECT revision FROM cabinet_responsibility WHERE singleton=true FOR SHARE`).Scan(&current); err != nil {
		tx.Rollback(ctx)
		return nil, err
	}
	if current != expected {
		tx.Rollback(ctx)
		return nil, ErrAuthorityChanged
	}
	return func() { _ = tx.Rollback(context.Background()) }, nil
}

// Published snapshots are shared through a projection. A private prepared
// snapshot is only visible through its own draft or a readable PR.
func (s *Store) PublishedVersion(ctx context.Context, id string) (bool, error) {
	var published bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM route_reviews WHERE candidate_version_id=$1 AND published_at IS NOT NULL) OR EXISTS(SELECT 1 FROM active_catalog_version WHERE version_id=$1) OR EXISTS(SELECT 1 FROM integration_operations WHERE status='applied' AND result_json->>'catalog_version'=$1)`, id).Scan(&published)
	return published, err
}
func (s *Store) PullRequestsForVersion(ctx context.Context, id string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM catalog_pull_requests WHERE candidate_version_id=$1`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
