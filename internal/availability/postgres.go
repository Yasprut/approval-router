package availability

import (
	"context"
	"errors"
	"fmt"

	"approvalrouter/internal/cache"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PGStore keeps availability independent of catalog publication. Every
// confirmation or early return advances one durable global revision.
type PGStore struct {
	pool      *pgxpool.Pool
	snapshots *cache.Cache[uint64, Snapshot]
}

func NewPGStore(pool *pgxpool.Pool) *PGStore {
	return &PGStore{pool: pool, snapshots: cache.New[uint64, Snapshot](2, 16<<20)}
}

func (s *PGStore) Migrate(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS availability_revision (
			singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
			revision bigint NOT NULL CHECK (revision >= 0)
		);
		INSERT INTO availability_revision (singleton, revision) VALUES (true, 0)
			ON CONFLICT (singleton) DO NOTHING;
		CREATE TABLE IF NOT EXISTS confirmed_absences (
			id text PRIMARY KEY CHECK (id <> ''),
			person_id text NOT NULL CHECK (person_id <> ''),
			starts_on date NOT NULL,
			ends_on date NOT NULL,
			returned_on date,
			CHECK (starts_on <= ends_on),
			CHECK (returned_on IS NULL OR returned_on BETWEEN starts_on AND ends_on)
		);
		CREATE TABLE IF NOT EXISTS absence_drafts (
			id text PRIMARY KEY CHECK (id <> ''),
			person_id text NOT NULL CHECK (person_id <> ''),
			starts_on date NOT NULL,
			ends_on date NOT NULL,
			revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
			updated_at timestamptz NOT NULL DEFAULT now(),
			CHECK (starts_on <= ends_on)
		)`)
	return err
}

// Pin reads only the current revision on a warm calculation. A cold revision
// and its periods are loaded together in a repeatable-read transaction. The
// initial revision is only a cache hint on a miss; the transaction pins anew.
func (s *PGStore) Pin(ctx context.Context) (Snapshot, error) {
	var hint int64
	if err := s.pool.QueryRow(ctx, `SELECT revision FROM availability_revision WHERE singleton=true`).Scan(&hint); err != nil {
		return Snapshot{}, err
	}
	if value, ok, err := s.snapshots.Lookup(ctx, uint64(hint)); err != nil || ok {
		return value, err
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return Snapshot{}, err
	}
	defer tx.Rollback(ctx)
	var revision int64
	if err := tx.QueryRow(ctx, `SELECT revision FROM availability_revision WHERE singleton = true`).Scan(&revision); err != nil {
		return Snapshot{}, err
	}
	snapshot, err := s.snapshots.Get(ctx, uint64(revision), func(ctx context.Context) (Snapshot, int64, error) {
		rows, err := tx.Query(ctx, `SELECT id, person_id,
		to_char(starts_on, 'YYYY-MM-DD'), to_char(ends_on, 'YYYY-MM-DD'),
		to_char(returned_on, 'YYYY-MM-DD') FROM confirmed_absences`)
		if err != nil {
			return Snapshot{}, 0, err
		}
		periods := map[string]Period{}
		for rows.Next() {
			var p Period
			var returned *string
			if err := rows.Scan(&p.ID, &p.PersonID, &p.StartsOn, &p.EndsOn, &returned); err != nil {
				rows.Close()
				return Snapshot{}, 0, err
			}
			if returned != nil {
				p.ReturnedOn = Date(*returned)
			}
			periods[p.ID] = p
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return Snapshot{}, 0, err
		}
		weight := int64(128)
		for _, p := range periods {
			weight += 512 + int64(len(p.ID)+len(p.PersonID)+len(p.StartsOn)+len(p.EndsOn)+len(p.ReturnedOn))
		}
		return Snapshot{revision: uint64(revision), periods: periods, byPerson: indexPeriods(periods)}, weight, nil
	})
	if err != nil {
		return Snapshot{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Snapshot{}, err
	}
	return snapshot, nil
}

func (s *PGStore) Confirm(ctx context.Context, period Period) (uint64, error) {
	if !period.validForConfirmation() {
		return 0, ErrInvalidPeriod
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	var revision int64
	if err := tx.QueryRow(ctx, `SELECT revision FROM availability_revision WHERE singleton = true FOR UPDATE`).Scan(&revision); err != nil {
		return 0, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO confirmed_absences (id, person_id, starts_on, ends_on) VALUES ($1,$2,$3,$4)`,
		period.ID, period.PersonID, string(period.StartsOn), string(period.EndsOn))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return 0, ErrDuplicatePeriod
		}
		return 0, err
	}
	if _, err := tx.Exec(ctx, `UPDATE availability_revision SET revision = revision + 1 WHERE singleton = true`); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return uint64(revision + 1), nil
}

func (s *PGStore) CancelRemaining(ctx context.Context, periodID string, returnedOn Date) (uint64, error) {
	if periodID == "" || !returnedOn.valid() {
		return 0, ErrInvalidPeriod
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	var revision int64
	if err := tx.QueryRow(ctx, `SELECT revision FROM availability_revision WHERE singleton = true FOR UPDATE`).Scan(&revision); err != nil {
		return 0, err
	}
	var start, end string
	var existing *string
	err = tx.QueryRow(ctx, `SELECT to_char(starts_on, 'YYYY-MM-DD'), to_char(ends_on, 'YYYY-MM-DD'),
		to_char(returned_on, 'YYYY-MM-DD') FROM confirmed_absences WHERE id = $1`, periodID).Scan(&start, &end, &existing)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrUnknownPeriod
	}
	if err != nil {
		return 0, err
	}
	if existing != nil {
		return 0, ErrAlreadyCancelled
	}
	if returnedOn < Date(start) || returnedOn > Date(end) {
		return 0, ErrInvalidPeriod
	}
	result, err := tx.Exec(ctx, `UPDATE confirmed_absences SET returned_on = $2 WHERE id = $1 AND returned_on IS NULL`, periodID, string(returnedOn))
	if err != nil {
		return 0, err
	}
	if result.RowsAffected() != 1 {
		return 0, fmt.Errorf("absence %q changed during cancellation", periodID)
	}
	if _, err := tx.Exec(ctx, `UPDATE availability_revision SET revision = revision + 1 WHERE singleton = true`); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return uint64(revision + 1), nil
}
