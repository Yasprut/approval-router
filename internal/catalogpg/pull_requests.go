package catalogpg

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"approvalrouter/internal/catalogmerge"
	"github.com/jackc/pgx/v5"
)

var (
	ErrUnknownPullRequest = errors.New("pull request does not exist")
	ErrPullRequestChanged = errors.New("pull request revision or active base changed")
	ErrPullRequestClosed  = errors.New("pull request is already closed")
	ErrInvalidPullRequest = errors.New("invalid pull request")
	ErrDraftUnowned       = errors.New("draft has no branch owner; create a personal copy first")
)

const EmptyBranchGraph = `{"format_version":1,"policy_semantics_version":1,"categories":[],"resources":[],"people":[],"groups":[],"roles":[],"memberships":[],"assignments":[],"uses":[]}`

type DraftBranch struct {
	OwnerID       string `json:"owner_id"`
	BaseVersionID string `json:"base_version_id"`
	BaseGraphJSON []byte `json:"-"`
}

func (s *Store) ReadDraftBranch(ctx context.Context, id string) (DraftBranch, error) {
	var b DraftBranch
	err := s.pool.QueryRow(ctx, `SELECT owner_id,base_version_id,base_graph_json FROM draft_branches WHERE draft_id=$1`, id).Scan(&b.OwnerID, &b.BaseVersionID, &b.BaseGraphJSON)
	if errors.Is(err, pgx.ErrNoRows) {
		return b, ErrDraftUnowned
	}
	return b, err
}

func (s *Store) CreateOwnedDraft(ctx context.Context, id, owner, baseID string, graph []byte) (Draft, error) {
	canonical, hash, err := validateDraft(id, graph)
	if err != nil {
		return Draft{}, err
	}
	if owner == "" {
		return Draft{}, ErrInvalidDraft
	}
	base := []byte(EmptyBranchGraph)
	if baseID != "" {
		v, err := s.Prepared(ctx, baseID)
		if err != nil {
			return Draft{}, err
		}
		base = v.SnapshotJSON
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Draft{}, err
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `INSERT INTO catalog_drafts(id,graph_json,graph_sha256) VALUES($1,$2,$3)`, id, canonical, hash)
	if uniqueViolation(err) {
		return Draft{}, ErrDuplicateDraft
	}
	if err != nil {
		return Draft{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO draft_branches(draft_id,owner_id,base_version_id,base_graph_json) VALUES($1,$2,$3,$4)`, id, owner, baseID, base)
	if err != nil {
		return Draft{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Draft{}, err
	}
	return Draft{ID: id, Revision: 1, GraphJSON: canonical, GraphSHA256: hash}, nil
}

func (s *Store) ListOwnedDrafts(ctx context.Context, owner string) ([]DraftSummary, error) {
	rows, err := s.pool.Query(ctx, `SELECT d.id,d.revision,d.graph_sha256,to_char(d.updated_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS"Z"')
 FROM catalog_drafts d LEFT JOIN draft_branches b ON b.draft_id=d.id WHERE $1='' OR b.owner_id=$1 ORDER BY d.updated_at DESC,d.id`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []DraftSummary{}
	for rows.Next() {
		var item DraftSummary
		if err = rows.Scan(&item.ID, &item.Revision, &item.GraphSHA256, &item.UpdatedAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

type PullRequest struct {
	ID                  string          `json:"id"`
	AuthorID            string          `json:"author_id"`
	Title               string          `json:"title"`
	Description         string          `json:"description"`
	SourceDraftID       string          `json:"source_draft_id"`
	SourceDraftRevision int64           `json:"source_draft_revision"`
	Revision            int64           `json:"revision"`
	Status              string          `json:"status"`
	BaseVersionID       string          `json:"base_version_id"`
	BaseGraphJSON       json.RawMessage `json:"base_graph"`
	GraphJSON           json.RawMessage `json:"graph"`
	CandidateVersionID  string          `json:"candidate_version_id"`
	ReviewID            string          `json:"review_id"`
	PublishedBy         string          `json:"published_by"`
	PublishedAt         *time.Time      `json:"published_at,omitempty"`
	CreatedAt           time.Time       `json:"created_at"`
	UpdatedAt           time.Time       `json:"updated_at"`
}
type PullRequestSummary struct {
	ID        string    `json:"id"`
	AuthorID  string    `json:"author_id"`
	Title     string    `json:"title"`
	Revision  int64     `json:"revision"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}
type PullRequestEvent struct {
	ID        int64     `json:"id"`
	ActorID   string    `json:"actor_id"`
	Kind      string    `json:"kind"`
	Message   string    `json:"message"`
	CreatedAt time.Time `json:"created_at"`
}

const pullRequestColumns = `id,author_id,title,description,source_draft_id,source_draft_revision,revision,status,base_version_id,base_graph_json,graph_json,COALESCE(candidate_version_id,''),COALESCE(review_id,''),COALESCE(published_by,''),published_at,created_at,updated_at`

func scanPullRequest(row pgx.Row) (PullRequest, error) {
	var p PullRequest
	err := row.Scan(&p.ID, &p.AuthorID, &p.Title, &p.Description, &p.SourceDraftID, &p.SourceDraftRevision, &p.Revision, &p.Status, &p.BaseVersionID, &p.BaseGraphJSON, &p.GraphJSON, &p.CandidateVersionID, &p.ReviewID, &p.PublishedBy, &p.PublishedAt, &p.CreatedAt, &p.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrUnknownPullRequest
	}
	return p, err
}
func (s *Store) ReadPullRequest(ctx context.Context, id string) (PullRequest, error) {
	return scanPullRequest(s.pool.QueryRow(ctx, `SELECT `+pullRequestColumns+` FROM catalog_pull_requests WHERE id=$1`, id))
}
func (s *Store) ListPullRequests(ctx context.Context, after string) ([]PullRequestSummary, string, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,author_id,title,revision,status,created_at FROM catalog_pull_requests
 WHERE $1='' OR (created_at,id)<(SELECT created_at,id FROM catalog_pull_requests WHERE id=$1)
 ORDER BY created_at DESC,id DESC LIMIT 101`, after)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	items := []PullRequestSummary{}
	for rows.Next() {
		var p PullRequestSummary
		if err = rows.Scan(&p.ID, &p.AuthorID, &p.Title, &p.Revision, &p.Status, &p.CreatedAt); err != nil {
			return nil, "", err
		}
		items = append(items, p)
	}
	next := ""
	if len(items) > 100 {
		items = items[:100]
		next = items[99].ID
	}
	return items, next, rows.Err()
}
func validProposalText(title, description string) bool {
	return strings.TrimSpace(title) != "" && len([]rune(title)) <= 200 && len(description) <= 16000
}
func prEvent(ctx context.Context, tx pgx.Tx, id, actor, kind, message string) error {
	_, err := tx.Exec(ctx, `INSERT INTO pull_request_events(pr_id,actor_id,kind,message) VALUES($1,$2,$3,$4)`, id, actor, kind, message)
	return err
}
func (s *Store) SubmitPullRequest(ctx context.Context, id, draftID, actor, title, description string, revision int64) (PullRequest, error) {
	if id == "" || actor == "" || revision < 1 || !validProposalText(title, description) {
		return PullRequest{}, ErrInvalidPullRequest
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return PullRequest{}, err
	}
	defer tx.Rollback(ctx)
	var actual int64
	var graph, base []byte
	var owner, baseID string
	err = tx.QueryRow(ctx, `SELECT d.revision,d.graph_json,b.owner_id,b.base_version_id,b.base_graph_json FROM catalog_drafts d JOIN draft_branches b ON b.draft_id=d.id WHERE d.id=$1 FOR SHARE OF d`, draftID).Scan(&actual, &graph, &owner, &baseID, &base)
	if errors.Is(err, pgx.ErrNoRows) {
		return PullRequest{}, ErrDraftUnowned
	}
	if err != nil {
		return PullRequest{}, err
	}
	if actual != revision || owner != actor {
		return PullRequest{}, ErrDraftChanged
	}
	changes, err := catalogmerge.Diff(base, graph)
	if err != nil {
		return PullRequest{}, err
	}
	if len(changes) == 0 {
		return PullRequest{}, ErrInvalidPullRequest
	}
	_, err = tx.Exec(ctx, `INSERT INTO catalog_pull_requests(id,author_id,title,description,source_draft_id,source_draft_revision,base_version_id,base_graph_json,graph_json) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, id, actor, title, description, draftID, revision, baseID, base, graph)
	if uniqueViolation(err) {
		return PullRequest{}, ErrInvalidPullRequest
	}
	if err != nil {
		return PullRequest{}, err
	}
	if err = prEvent(ctx, tx, id, actor, "submitted", description); err != nil {
		return PullRequest{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return PullRequest{}, err
	}
	return s.ReadPullRequest(ctx, id)
}
func openPR(ctx context.Context, tx pgx.Tx, id string, expected int64) (PullRequest, error) {
	p, err := scanPullRequest(tx.QueryRow(ctx, `SELECT `+pullRequestColumns+` FROM catalog_pull_requests WHERE id=$1 FOR UPDATE`, id))
	if err != nil {
		return p, err
	}
	if p.Status != "open" {
		return p, ErrPullRequestClosed
	}
	if p.Revision != expected {
		return p, ErrPullRequestChanged
	}
	return p, nil
}

func (s *Store) EditPullRequest(ctx context.Context, id, actor, title, description string, expected int64, graph []byte) (PullRequest, error) {
	if !validProposalText(title, description) {
		return PullRequest{}, ErrInvalidPullRequest
	}
	canonical, _, err := validateDraft(id, graph)
	if err != nil {
		return PullRequest{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return PullRequest{}, err
	}
	defer tx.Rollback(ctx)
	if _, err = openPR(ctx, tx, id, expected); err != nil {
		return PullRequest{}, err
	}
	_, err = tx.Exec(ctx, `UPDATE catalog_pull_requests SET title=$2,description=$3,graph_json=$4,revision=revision+1,candidate_version_id=NULL,review_id=NULL,updated_at=now() WHERE id=$1`, id, title, description, canonical)
	if err != nil {
		return PullRequest{}, err
	}
	if err = prEvent(ctx, tx, id, actor, "edited", "Предложение изменено; прежняя подготовка снята."); err != nil {
		return PullRequest{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return PullRequest{}, err
	}
	return s.ReadPullRequest(ctx, id)
}

// Rebase serializes only local database operations, not calls to OpenFGA.
// Lock the active pointer before the PR, matching publication's lock order.
func (s *Store) RebasePullRequest(ctx context.Context, id, actor, expectedActive string, expected int64, resolutions map[string]string) (PullRequest, []catalogmerge.Conflict, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return PullRequest{}, nil, err
	}
	defer tx.Rollback(ctx)
	var activeID string
	err = tx.QueryRow(ctx, `SELECT COALESCE(version_id,'') FROM active_catalog_version WHERE singleton=true FOR SHARE`).Scan(&activeID)
	if err != nil {
		return PullRequest{}, nil, err
	}
	if activeID != expectedActive {
		return PullRequest{}, nil, ErrPullRequestChanged
	}
	p, err := openPR(ctx, tx, id, expected)
	if err != nil {
		return p, nil, err
	}
	current := []byte(EmptyBranchGraph)
	if activeID != "" {
		err = tx.QueryRow(ctx, `SELECT snapshot_json FROM catalog_versions WHERE id=$1`, activeID).Scan(&current)
		if err != nil {
			return p, nil, err
		}
	}
	result, err := catalogmerge.Merge(p.BaseGraphJSON, current, p.GraphJSON, resolutions)
	if err != nil {
		return p, nil, errors.Join(ErrInvalidPullRequest, err)
	}
	if len(result.Conflicts) > 0 {
		return p, result.Conflicts, nil
	}
	_, err = tx.Exec(ctx, `UPDATE catalog_pull_requests SET base_version_id=$2,base_graph_json=$3,graph_json=$4,revision=revision+1,candidate_version_id=NULL,review_id=NULL,updated_at=now() WHERE id=$1`, id, activeID, current, []byte(result.Graph))
	if err != nil {
		return p, nil, err
	}
	if err = prEvent(ctx, tx, id, actor, "rebased", "Основание обновлено; проверка кандидата нужна заново."); err != nil {
		return p, nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return p, nil, err
	}
	p, err = s.ReadPullRequest(ctx, id)
	return p, nil, err
}

func (s *Store) AttachPullRequestReview(ctx context.Context, id, actor, versionID, reviewID, expectedActive string, expected int64) (PullRequest, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return PullRequest{}, err
	}
	defer tx.Rollback(ctx)
	var activeID string
	if err = tx.QueryRow(ctx, `SELECT COALESCE(version_id,'') FROM active_catalog_version WHERE singleton=true FOR SHARE`).Scan(&activeID); err != nil {
		return PullRequest{}, err
	}
	if activeID != expectedActive {
		return PullRequest{}, ErrPullRequestChanged
	}
	p, err := openPR(ctx, tx, id, expected)
	if err != nil {
		return p, err
	}
	if p.BaseVersionID != activeID {
		return p, ErrPullRequestChanged
	}
	var candidateGraph []byte
	var reviewBase, reviewCandidate string
	err = tx.QueryRow(ctx, `SELECT v.snapshot_json,r.base_active_id,r.candidate_version_id FROM route_reviews r JOIN catalog_versions v ON v.id=$2 WHERE r.id=$1 AND v.state='prepared'`, reviewID, versionID).Scan(&candidateGraph, &reviewBase, &reviewCandidate)
	if err != nil {
		return p, err
	}
	if reviewBase != activeID || reviewCandidate != versionID || string(candidateGraph) != string(p.GraphJSON) {
		return p, ErrPullRequestChanged
	}
	_, err = tx.Exec(ctx, `UPDATE catalog_pull_requests SET candidate_version_id=$2,review_id=$3,revision=revision+1,updated_at=now() WHERE id=$1`, id, versionID, reviewID)
	if err != nil {
		return p, err
	}
	if err = prEvent(ctx, tx, id, actor, "checked", "Подготовлен точный снимок и сохранён обязательный предпросмотр."); err != nil {
		return p, err
	}
	if err = tx.Commit(ctx); err != nil {
		return p, err
	}
	return s.ReadPullRequest(ctx, id)
}
func (s *Store) RejectPullRequest(ctx context.Context, id, actor, message string, expected int64) (PullRequest, error) {
	if strings.TrimSpace(message) == "" || len(message) > 8000 {
		return PullRequest{}, ErrInvalidPullRequest
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return PullRequest{}, err
	}
	defer tx.Rollback(ctx)
	if _, err = openPR(ctx, tx, id, expected); err != nil {
		return PullRequest{}, err
	}
	_, err = tx.Exec(ctx, `UPDATE catalog_pull_requests SET status='rejected',revision=revision+1,updated_at=now() WHERE id=$1`, id)
	if err != nil {
		return PullRequest{}, err
	}
	if err = prEvent(ctx, tx, id, actor, "rejected", message); err != nil {
		return PullRequest{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return PullRequest{}, err
	}
	return s.ReadPullRequest(ctx, id)
}
func (s *Store) CommentPullRequest(ctx context.Context, id, actor, message string) error {
	if strings.TrimSpace(message) == "" || len(message) > 8000 {
		return ErrInvalidPullRequest
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var exists string
	err = tx.QueryRow(ctx, `SELECT id FROM catalog_pull_requests WHERE id=$1 FOR SHARE`, id).Scan(&exists)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrUnknownPullRequest
	}
	if err != nil {
		return err
	}
	if err = prEvent(ctx, tx, id, actor, "comment", message); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func (s *Store) PullRequestEvents(ctx context.Context, id string) ([]PullRequestEvent, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,actor_id,kind,message,created_at FROM pull_request_events WHERE pr_id=$1 ORDER BY id DESC LIMIT 200`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []PullRequestEvent{}
	for rows.Next() {
		var e PullRequestEvent
		if err = rows.Scan(&e.ID, &e.ActorID, &e.Kind, &e.Message, &e.CreatedAt); err != nil {
			return nil, err
		}
		items = append(items, e)
	}
	for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
		items[i], items[j] = items[j], items[i]
	}
	return items, rows.Err()
}

type PullRequestApproval struct {
	AuthorityRevision         int64
	RequiredAreas             []string
	CommonChangesAcknowledged bool
	ID                        string
	Revision                  int64
	ActorID                   string
}

func (s *Store) SharedVersion(ctx context.Context, id string) (bool, error) {
	var visible bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM catalog_pull_requests WHERE candidate_version_id=$1) OR EXISTS(SELECT 1 FROM route_reviews WHERE candidate_version_id=$1 AND published_at IS NOT NULL) OR EXISTS(SELECT 1 FROM active_catalog_version WHERE version_id=$1) OR EXISTS(SELECT 1 FROM integration_operations WHERE status='applied' AND result_json->>'catalog_version'=$1)`, id).Scan(&visible)
	return visible, err
}
