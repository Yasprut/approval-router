package catalogpg

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
)

const MaxImpactBytes = 8 << 20

var ErrUnknownImpact = errors.New("impact report does not exist or expired")

func (s *Store) SaveImpact(ctx context.Context, id string, data []byte) (string, error) {
	if id == "" || len(data) > MaxImpactBytes || !json.Valid(data) {
		return "", ErrInvalidReview
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	// Serialize the small persistence step, not analysis. Without this lock two
	// writers can each retain 20 rows while not seeing the other's new report.
	// Readers remain concurrent; mandatory reviews use a different table.
	if _, err = tx.Exec(ctx, `LOCK TABLE policy_impact_reports IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		return "", err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO policy_impact_reports(id,report_json,result_sha256) VALUES($1,$2,$3)`, id, data, digest); err != nil {
		return "", err
	}
	// Bounded retention: these optional reports are not publication approvals.
	if _, err = tx.Exec(ctx, `DELETE FROM policy_impact_reports WHERE id NOT IN (SELECT id FROM policy_impact_reports ORDER BY created_at DESC,id DESC LIMIT 20)`); err != nil {
		return "", err
	}
	return digest, tx.Commit(ctx)
}
func (s *Store) ReadImpact(ctx context.Context, id string) ([]byte, string, error) {
	var data []byte
	var digest string
	err := s.pool.QueryRow(ctx, `SELECT report_json,result_sha256 FROM policy_impact_reports WHERE id=$1`, id).Scan(&data, &digest)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", ErrUnknownImpact
	}
	if err != nil {
		return nil, "", err
	}
	if len(data) > MaxImpactBytes || fmt.Sprintf("%x", sha256.Sum256(data)) != digest {
		return nil, "", ErrInvalidReview
	}
	return data, digest, nil
}
