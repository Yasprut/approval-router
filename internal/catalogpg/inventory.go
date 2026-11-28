package catalogpg

import (
	"context"
	"github.com/jackc/pgx/v5"
)

// Inventory describes retained catalog metadata only. It never verifies, edits
// or deletes OpenFGA stores and cannot change the active version.
type Inventory struct {
	ActiveID      string             `json:"active_id"`
	Versions      int64              `json:"versions"`
	Prepared      int64              `json:"prepared"`
	SnapshotBytes int64              `json:"snapshot_bytes"`
	Reviews       int64              `json:"reviews"`
	ReviewBytes   int64              `json:"review_bytes"`
	Failures      int64              `json:"failures"`
	Items         []InventoryVersion `json:"items"`
	NextAfter     string             `json:"next_after,omitempty"`
}
type InventoryVersion struct {
	ID             string `json:"id"`
	State          string `json:"state"`
	SourceKind     string `json:"source_kind"`
	DraftID        string `json:"draft_id,omitempty"`
	DraftRevision  int64  `json:"draft_revision,omitempty"`
	SnapshotBytes  int64  `json:"snapshot_bytes"`
	StoreID        string `json:"store_id,omitempty"`
	ModelID        string `json:"model_id,omitempty"`
	Reviews        int64  `json:"reviews"`
	LatestReviewID string `json:"latest_review_id,omitempty"`
	Failures       int64  `json:"failures"`
	LastFailure    string `json:"last_failure,omitempty"`
}

func (s *Store) Inventory(ctx context.Context, after string) (Inventory, error) {
	result := Inventory{Items: []InventoryVersion{}}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return result, err
	}
	defer tx.Rollback(ctx)
	err = tx.QueryRow(ctx, `SELECT COALESCE((SELECT version_id FROM active_catalog_version WHERE singleton),''),
 (SELECT count(*) FROM catalog_versions), (SELECT count(*) FROM catalog_versions WHERE state='prepared'),
 (SELECT COALESCE(sum(octet_length(snapshot_json)),0) FROM catalog_versions),
 (SELECT count(*) FROM route_reviews), (SELECT COALESCE(sum(octet_length(result_json)),0) FROM route_reviews),
 (SELECT count(*) FROM preparation_failures)`).Scan(&result.ActiveID, &result.Versions, &result.Prepared, &result.SnapshotBytes, &result.Reviews, &result.ReviewBytes, &result.Failures)
	if err != nil {
		return result, err
	}
	rows, err := tx.Query(ctx, `SELECT v.id,v.state,v.source_kind,COALESCE(s.draft_id,''),COALESCE(s.draft_revision,0),
 octet_length(v.snapshot_json),COALESCE(v.openfga_store_id,''),COALESCE(v.openfga_model_id,''),
 (SELECT count(*) FROM route_reviews r WHERE r.candidate_version_id=v.id),
 COALESCE((SELECT id FROM route_reviews r WHERE r.candidate_version_id=v.id ORDER BY created_at DESC,id DESC LIMIT 1),''),
 (SELECT count(*) FROM preparation_failures f WHERE f.version_id=v.id),
 COALESCE((SELECT left(message,2000) FROM preparation_failures f WHERE f.version_id=v.id ORDER BY id DESC LIMIT 1),'')
 FROM catalog_versions v LEFT JOIN prepared_draft_sources s ON s.version_id=v.id
 WHERE v.id>$1 ORDER BY v.id LIMIT 101`, after)
	if err != nil {
		return result, err
	}
	for rows.Next() {
		var item InventoryVersion
		if err = rows.Scan(&item.ID, &item.State, &item.SourceKind, &item.DraftID, &item.DraftRevision, &item.SnapshotBytes, &item.StoreID, &item.ModelID, &item.Reviews, &item.LatestReviewID, &item.Failures, &item.LastFailure); err != nil {
			rows.Close()
			return result, err
		}
		result.Items = append(result.Items, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	if len(result.Items) > 100 {
		result.Items = result.Items[:100]
		result.NextAfter = result.Items[99].ID
	}
	return result, tx.Commit(ctx)
}
