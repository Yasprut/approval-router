package catalogpg

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

type ActiveProjection struct{ StoreID, ModelID string }

// Read only the active pointer and projection metadata, not the snapshot JSON.
func (s *Store) ActiveProjection(ctx context.Context) (ActiveProjection, error) {
	var projection ActiveProjection
	err := s.pool.QueryRow(ctx, `SELECT v.openfga_store_id,v.openfga_model_id
		FROM active_catalog_version a JOIN catalog_versions v ON v.id=a.version_id
		WHERE a.singleton=true AND v.state='prepared' AND v.expected_model_sha256 IS NOT NULL`).Scan(&projection.StoreID, &projection.ModelID)
	if errors.Is(err, pgx.ErrNoRows) {
		return projection, ErrNoActiveVersion
	}
	return projection, err
}
