package catalogpg

import (
	"context"
	"encoding/json"
	"fmt"

	"approvalrouter/internal/catalog"
	"github.com/jackc/pgx/v5"
)

// ActivateIntegrationCatalogOnly is restricted to initial catalogs without any
// routing configuration, in both the old and candidate snapshots. The caller
// must explicitly enable this mode. It cannot bypass checks on an existing
// routed catalog; that path uses ActivateIntegrationReviewed instead.
func (s *Store) ActivateIntegrationCatalogOnly(ctx context.Context, baseID, candidateID string, saveOperation func(pgx.Tx) error) error {
	if saveOperation == nil {
		return ErrInvalidSnapshot
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var current string
	if err = tx.QueryRow(ctx, `SELECT COALESCE(version_id,'') FROM active_catalog_version WHERE singleton=true FOR UPDATE`).Scan(&current); err != nil {
		return err
	}
	if current != baseID {
		return ErrActiveChanged
	}
	ids := []string{candidateID}
	if baseID != "" {
		ids = append(ids, baseID)
	}
	for _, id := range ids {
		var data []byte
		var state string
		var model bool
		if err = tx.QueryRow(ctx, `SELECT snapshot_json,state,expected_model_sha256 IS NOT NULL FROM catalog_versions WHERE id=$1`, id).Scan(&data, &state, &model); err != nil {
			return err
		}
		if state != "prepared" || !model {
			return ErrVersionNotPrepared
		}
		var g catalog.Graph
		if err = json.Unmarshal(data, &g); err != nil {
			return err
		}
		if len(g.Policies) > 0 || len(g.Layouts) > 0 || len(g.CommonStages) > 0 {
			return fmt.Errorf("catalog-only integration cannot publish routing configuration")
		}
	}
	if err = checkSnapshotSource(ctx, tx, candidateID); err != nil {
		return err
	}
	if err = saveOperation(tx); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE active_catalog_version SET version_id=$1 WHERE singleton=true`, candidateID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
