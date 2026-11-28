package catalogpg

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
)

type PreparedSource struct {
	DraftID       string `json:"draft_id"`
	DraftRevision int64  `json:"draft_revision"`
}

func (s *Store) ReadPreparedSource(ctx context.Context, versionID string) (*PreparedSource, error) {
	var source PreparedSource
	err := s.pool.QueryRow(ctx, `SELECT draft_id,draft_revision FROM prepared_draft_sources WHERE version_id=$1`, versionID).Scan(&source.DraftID, &source.DraftRevision)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &source, nil
}

// This lock lasts until activation commits. UpdateDraft must wait for it, so
// editing and publishing have one definite order. No network call holds it.
func checkSnapshotSource(ctx context.Context, tx pgx.Tx, versionID string) error {
	var origin string
	if err := tx.QueryRow(ctx, `SELECT source_kind FROM catalog_versions WHERE id=$1`, versionID).Scan(&origin); err != nil {
		return err
	}
	if origin == "snapshot" {
		return nil
	}
	if origin != "draft" {
		return ErrUnknownOrigin
	}
	var draftID string
	var expectedRevision int64
	if err := tx.QueryRow(ctx, `SELECT draft_id,draft_revision FROM prepared_draft_sources WHERE version_id=$1`, versionID).Scan(&draftID, &expectedRevision); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnknownOrigin
		}
		return err
	}
	var currentRevision int64
	if err := tx.QueryRow(ctx, `SELECT revision FROM catalog_drafts WHERE id=$1 FOR SHARE`, draftID).Scan(&currentRevision); err != nil {
		return err
	}
	if currentRevision != expectedRevision {
		return ErrReviewChanged
	}
	return nil
}
