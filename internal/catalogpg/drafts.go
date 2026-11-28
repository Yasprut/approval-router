package catalogpg

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"approvalrouter/internal/catalog"
	"github.com/jackc/pgx/v5"
)

var (
	ErrInvalidDraft   = errors.New("invalid catalog graph draft")
	ErrDuplicateDraft = errors.New("catalog draft already exists")
	ErrUnknownDraft   = errors.New("catalog draft does not exist")
	ErrDraftChanged   = errors.New("catalog draft revision changed")
)

type Draft struct {
	ID          string
	Revision    int64
	GraphJSON   []byte
	GraphSHA256 string
}

type DraftSummary struct {
	ID          string `json:"id"`
	Revision    int64  `json:"revision"`
	GraphSHA256 string `json:"graph_sha256"`
	UpdatedAt   string `json:"updated_at"`
}

func (s *Store) ListDrafts(ctx context.Context) ([]DraftSummary, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, revision, graph_sha256, to_char(updated_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"') FROM catalog_drafts ORDER BY updated_at DESC, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []DraftSummary{}
	for rows.Next() {
		var item DraftSummary
		if err := rows.Scan(&item.ID, &item.Revision, &item.GraphSHA256, &item.UpdatedAt); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func validateDraft(id string, graphJSON []byte) ([]byte, string, error) {
	if id == "" || !json.Valid(graphJSON) {
		return nil, "", ErrInvalidDraft
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, graphJSON); err != nil {
		return nil, "", fmt.Errorf("compact graph draft: %w", ErrInvalidDraft)
	}
	canonical := compact.Bytes()
	if _, err := catalog.ParseGraph(canonical); err != nil {
		return nil, "", fmt.Errorf("%w: %v", ErrInvalidDraft, err)
	}
	hash := sha256.Sum256(canonical)
	return canonical, hex.EncodeToString(hash[:]), nil
}

func (s *Store) CreateDraft(ctx context.Context, id string, graphJSON []byte) (Draft, error) {
	canonical, hash, err := validateDraft(id, graphJSON)
	if err != nil {
		return Draft{}, err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO catalog_drafts (id, graph_json, graph_sha256) VALUES ($1, $2, $3)`, id, canonical, hash)
	if uniqueViolation(err) {
		return Draft{}, ErrDuplicateDraft
	}
	if err != nil {
		return Draft{}, err
	}
	return Draft{ID: id, Revision: 1, GraphJSON: canonical, GraphSHA256: hash}, nil
}

// UpdateDraft is compare-and-swap: a second editor must refresh and reapply
// their changes instead of silently overwriting the first editor's graph.
func (s *Store) UpdateDraft(ctx context.Context, id string, expectedRevision int64, graphJSON []byte) (Draft, error) {
	if expectedRevision < 1 {
		return Draft{}, ErrInvalidDraft
	}
	canonical, hash, err := validateDraft(id, graphJSON)
	if err != nil {
		return Draft{}, err
	}
	// A cancelled UPDATE blocked behind publication must not later autocommit
	// after the source lock is released. Keep it in a transaction and commit
	// only after a successful response with a still-live request context.
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Draft{}, err
	}
	defer tx.Rollback(ctx)
	var nextRevision int64
	err = tx.QueryRow(ctx, `UPDATE catalog_drafts
		SET graph_json = $3, graph_sha256 = $4, revision = revision + 1, updated_at = now()
		WHERE id = $1 AND revision = $2 RETURNING revision`, id, expectedRevision, canonical, hash).Scan(&nextRevision)
	if err == nil {
		if err := ctx.Err(); err != nil {
			return Draft{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return Draft{}, err
		}
		return Draft{ID: id, Revision: nextRevision, GraphJSON: canonical, GraphSHA256: hash}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Draft{}, err
	}
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM catalog_drafts WHERE id = $1)`, id).Scan(&exists); err != nil {
		return Draft{}, err
	}
	if !exists {
		return Draft{}, ErrUnknownDraft
	}
	return Draft{}, ErrDraftChanged
}

func (s *Store) ReadDraft(ctx context.Context, id string) (Draft, error) {
	var draft Draft
	err := s.pool.QueryRow(ctx, `SELECT id, revision, graph_json, graph_sha256 FROM catalog_drafts WHERE id = $1`, id).
		Scan(&draft.ID, &draft.Revision, &draft.GraphJSON, &draft.GraphSHA256)
	if errors.Is(err, pgx.ErrNoRows) {
		return Draft{}, ErrUnknownDraft
	}
	if err != nil {
		return Draft{}, err
	}
	hash := sha256.Sum256(draft.GraphJSON)
	if hex.EncodeToString(hash[:]) != draft.GraphSHA256 {
		return Draft{}, fmt.Errorf("draft %q failed integrity check", id)
	}
	if _, err := catalog.ParseGraph(draft.GraphJSON); err != nil {
		return Draft{}, fmt.Errorf("draft %q has invalid graph: %w", id, err)
	}
	return draft, nil
}
