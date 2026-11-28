// Package catalogpg persists immutable catalog snapshots and the active pointer.
// OpenFGA preparation is a separate step; only a verified projection can be
// marked prepared and made active.
package catalogpg

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"approvalrouter/internal/cache"
	"approvalrouter/internal/jsoncheck"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrInvalidSnapshot    = errors.New("invalid catalog snapshot")
	ErrDuplicateVersion   = errors.New("catalog version already exists")
	ErrUnknownVersion     = errors.New("catalog version does not exist")
	ErrProjectionMismatch = errors.New("OpenFGA projection does not match catalog snapshot")
	ErrNotFrozen          = errors.New("catalog version is not awaiting preparation")
	ErrActiveChanged      = errors.New("active catalog version changed")
	ErrVersionNotPrepared = errors.New("catalog version is not prepared")
	ErrNoActiveVersion    = errors.New("no active catalog version")
	ErrLegacyPrepared     = errors.New("legacy prepared catalog version has no complete OpenFGA projection identifiers")
	ErrUnknownOrigin      = errors.New("catalog snapshot origin is not recorded; prepare a new version")
)

//go:embed schema.sql migrations/*.sql
var schema embed.FS

type Store struct {
	pool      *pgxpool.Pool
	snapshots *cache.Cache[versionKey, Snapshot]
}

type FrozenSnapshot struct {
	ID                        string
	JSON                      []byte
	ExpectedProjectionSHA256  string
	ExpectedModelSHA256       string
	ExpectedRelationshipCount int
	Source                    *PreparedSource
}

// ProjectionVerifier reads the specified store and model from OpenFGA.
// MarkPrepared invokes it instead of trusting caller-supplied digests.
type ProjectionVerifier interface {
	Verify(ctx context.Context, storeID, modelID string) (relationshipSHA256 string, relationshipCount int, modelSHA256 string, err error)
}

type Version struct {
	ID                        string
	SnapshotJSON              []byte
	SnapshotSHA256            string
	ExpectedProjectionSHA256  string
	ExpectedModelSHA256       string
	ExpectedRelationshipCount int
	OpenFGAStoreID            string
	OpenFGAModelID            string
}

func New(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool, snapshots: cache.New[versionKey, Snapshot](4, 32<<20)}
}

func (s *Store) Migrate(ctx context.Context) error {
	ddl, err := schema.ReadFile("schema.sql")
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, string(ddl)); err != nil {
		return err
	}
	// Serialize migrations when two instances start against the same catalog.
	if _, err := tx.Exec(ctx, `LOCK TABLE catalog_schema_migrations IN EXCLUSIVE MODE`); err != nil {
		return err
	}
	migrations, err := schema.ReadDir("migrations")
	if err != nil {
		return err
	}
	for _, migration := range migrations {
		if migration.IsDir() {
			continue
		}
		var applied bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM catalog_schema_migrations WHERE name = $1)`, migration.Name()).Scan(&applied); err != nil {
			return err
		}
		if applied {
			continue
		}
		if migration.Name() == "0002_prepared_projection.sql" {
			var versionID string
			var active bool
			err := tx.QueryRow(ctx, `SELECT v.id, a.version_id = v.id
				FROM catalog_versions v CROSS JOIN active_catalog_version a
				WHERE v.state = 'prepared' AND
					(v.openfga_store_id IS NULL OR v.openfga_store_id = '' OR
					 v.openfga_model_id IS NULL OR v.openfga_model_id = '')
				ORDER BY v.id LIMIT 1`).Scan(&versionID, &active)
			if err == nil {
				return fmt.Errorf("%w: version %q (active=%t); repair or retire this row before retrying migration", ErrLegacyPrepared, versionID, active)
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		change, err := schema.ReadFile("migrations/" + migration.Name())
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, string(change)); err != nil {
			return fmt.Errorf("apply catalog migration %s: %w", migration.Name(), err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO catalog_schema_migrations (name) VALUES ($1)`, migration.Name()); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// Freeze saves exact, compact JSON bytes. Versions are append-only: editing a
// draft after this point requires a new version ID and a new OpenFGA store.
func (s *Store) Freeze(ctx context.Context, snapshot FrozenSnapshot) error {
	if snapshot.ID == "" || !validSHA256(snapshot.ExpectedProjectionSHA256) || !validSHA256(snapshot.ExpectedModelSHA256) || snapshot.ExpectedRelationshipCount < 0 || !json.Valid(snapshot.JSON) || jsoncheck.UniqueObjectKeys(snapshot.JSON) != nil {
		return ErrInvalidSnapshot
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, snapshot.JSON); err != nil || len(compact.Bytes()) == 0 || compact.Bytes()[0] != '{' {
		return ErrInvalidSnapshot
	}
	canonical := compact.Bytes()
	hash := sha256.Sum256(canonical)
	if snapshot.Source != nil && (snapshot.Source.DraftID == "" || snapshot.Source.DraftRevision < 1) {
		return ErrInvalidDraft
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	origin := "snapshot"
	if source := snapshot.Source; source != nil {
		origin = "draft"
		var revision int64
		var draftHash string
		err := tx.QueryRow(ctx, `SELECT revision,graph_sha256 FROM catalog_drafts WHERE id=$1 FOR SHARE`, source.DraftID).Scan(&revision, &draftHash)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnknownDraft
		}
		if err != nil {
			return err
		}
		if revision != source.DraftRevision || draftHash != hex.EncodeToString(hash[:]) {
			return ErrDraftChanged
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO catalog_versions
		(id, snapshot_json, snapshot_sha256, expected_projection_sha256, expected_model_sha256, expected_relationship_count, source_kind)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		snapshot.ID, canonical, hex.EncodeToString(hash[:]), snapshot.ExpectedProjectionSHA256, snapshot.ExpectedModelSHA256, snapshot.ExpectedRelationshipCount, origin)
	if uniqueViolation(err) {
		return ErrDuplicateVersion
	}
	if err != nil {
		return err
	}
	if source := snapshot.Source; source != nil {
		if _, err := tx.Exec(ctx, `INSERT INTO prepared_draft_sources(version_id,draft_id,draft_revision) VALUES($1,$2,$3)`, snapshot.ID, source.DraftID, source.DraftRevision); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// MarkPrepared only succeeds when the specified OpenFGA store and model
// match the relationship and model digests recorded with the snapshot.
func (s *Store) MarkPrepared(ctx context.Context, versionID, storeID, modelID string, verifier ProjectionVerifier) error {
	if versionID == "" || storeID == "" || modelID == "" || verifier == nil {
		return ErrProjectionMismatch
	}
	actualHash, actualCount, actualModelHash, err := verifier.Verify(ctx, storeID, modelID)
	if err != nil {
		return fmt.Errorf("verify OpenFGA projection: %w", err)
	}
	if !validSHA256(actualHash) || !validSHA256(actualModelHash) || actualCount < 0 {
		return ErrProjectionMismatch
	}
	result, err := s.pool.Exec(ctx, `UPDATE catalog_versions
		SET state = 'prepared', openfga_store_id = $2, openfga_model_id = $3
		WHERE id = $1 AND state = 'frozen'
		AND (source_kind = 'snapshot' OR (source_kind = 'draft' AND EXISTS
			(SELECT 1 FROM prepared_draft_sources s WHERE s.version_id = catalog_versions.id)))
		AND expected_projection_sha256 = $4 AND expected_relationship_count = $5
		AND expected_model_sha256 = $6`,
		versionID, storeID, modelID, actualHash, actualCount, actualModelHash)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 1 {
		return nil
	}
	var state, expectedHash string
	var expectedCount int
	err = s.pool.QueryRow(ctx, `SELECT state, expected_projection_sha256, expected_relationship_count
		FROM catalog_versions WHERE id = $1`, versionID).Scan(&state, &expectedHash, &expectedCount)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrUnknownVersion
	}
	if err != nil {
		return err
	}
	if state != "frozen" {
		return ErrNotFrozen
	}
	return ErrProjectionMismatch
}

// Activate uses a row lock and compare-and-swap so two operators cannot both
// publish drafts based on the same previously active version.
func (s *Store) Activate(ctx context.Context, expectedActiveID, nextID string) error {
	if nextID == "" {
		return ErrUnknownVersion
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var activeID string
	if err := tx.QueryRow(ctx, `SELECT COALESCE(version_id, '') FROM active_catalog_version
		WHERE singleton = true FOR UPDATE`).Scan(&activeID); err != nil {
		return err
	}
	if activeID != expectedActiveID {
		return ErrActiveChanged
	}
	var state string
	var hasModelDigest bool
	err = tx.QueryRow(ctx, `SELECT state, expected_model_sha256 IS NOT NULL FROM catalog_versions WHERE id = $1`, nextID).Scan(&state, &hasModelDigest)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrUnknownVersion
	}
	if err != nil {
		return err
	}
	if state != "prepared" || !hasModelDigest {
		return ErrVersionNotPrepared
	}
	if err := checkSnapshotSource(ctx, tx, nextID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE active_catalog_version SET version_id = $1 WHERE singleton = true`, nextID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Pin reads only active metadata on a warm calculation. The SQL trigger
// protects snapshot bytes and projection identity from mutation after freezing.
// The pointer is selected once; a publication during loading cannot mix versions.
func (s *Store) Pin(ctx context.Context) (Version, error) {
	snapshot, err := s.PinSnapshot(ctx)
	if err != nil {
		return Version{}, err
	}
	return snapshot.Version(), nil
}

// PinSnapshot reads the current pointer once and returns an opaque immutable
// handle. Only verified Prepared bytes can populate this bounded cache.
func (s *Store) PinSnapshot(ctx context.Context) (Snapshot, error) {
	var v Version
	err := s.pool.QueryRow(ctx, `SELECT v.id,v.snapshot_sha256,
 v.expected_projection_sha256,COALESCE(v.expected_model_sha256,''),v.expected_relationship_count,
 v.openfga_store_id,v.openfga_model_id FROM active_catalog_version a
 JOIN catalog_versions v ON v.id=a.version_id WHERE a.singleton=true AND v.state='prepared'`).Scan(
		&v.ID, &v.SnapshotSHA256, &v.ExpectedProjectionSHA256, &v.ExpectedModelSHA256, &v.ExpectedRelationshipCount, &v.OpenFGAStoreID, &v.OpenFGAModelID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Snapshot{}, ErrNoActiveVersion
	}
	if err != nil {
		return Snapshot{}, err
	}
	key := versionKey{v.ID, v.SnapshotSHA256, v.ExpectedProjectionSHA256, v.ExpectedModelSHA256, v.OpenFGAStoreID, v.OpenFGAModelID, v.ExpectedRelationshipCount}
	snapshot, err := s.snapshots.Get(ctx, key, func(ctx context.Context) (Snapshot, int64, error) {
		loaded, err := s.Prepared(ctx, v.ID)
		if err != nil {
			return Snapshot{}, 0, err
		}
		actual := versionKey{loaded.ID, loaded.SnapshotSHA256, loaded.ExpectedProjectionSHA256, loaded.ExpectedModelSHA256, loaded.OpenFGAStoreID, loaded.OpenFGAModelID, loaded.ExpectedRelationshipCount}
		if actual != key {
			return Snapshot{}, 0, ErrInvalidSnapshot
		}
		return Snapshot{version: &loaded}, int64(len(loaded.SnapshotJSON)) + 1024, nil
	})
	if err != nil {
		return Snapshot{}, err
	}
	return snapshot, nil
}

type versionKey struct {
	id, snapshot, tuples, model, storeID, modelID string
	count                                         int
}

// Prepared returns the frozen bytes and engine identifiers for validation of
// one candidate version. It does not change the active pointer.
func (s *Store) Prepared(ctx context.Context, id string) (Version, error) {
	var version Version
	err := s.pool.QueryRow(ctx, `SELECT id, snapshot_json, snapshot_sha256,
		expected_projection_sha256, COALESCE(expected_model_sha256, ''), expected_relationship_count,
		openfga_store_id, openfga_model_id
		FROM catalog_versions WHERE id = $1 AND state = 'prepared'`, id).Scan(
		&version.ID, &version.SnapshotJSON, &version.SnapshotSHA256,
		&version.ExpectedProjectionSHA256, &version.ExpectedModelSHA256, &version.ExpectedRelationshipCount,
		&version.OpenFGAStoreID, &version.OpenFGAModelID,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Version{}, ErrVersionNotPrepared
	}
	if err != nil {
		return Version{}, err
	}
	hash := sha256.Sum256(version.SnapshotJSON)
	if hex.EncodeToString(hash[:]) != version.SnapshotSHA256 {
		return Version{}, fmt.Errorf("%w: catalog snapshot %q failed integrity check", ErrInvalidSnapshot, version.ID)
	}
	return version, nil
}

func validSHA256(value string) bool {
	if len(value) != 64 {
		return false
	}
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size
}

func uniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
