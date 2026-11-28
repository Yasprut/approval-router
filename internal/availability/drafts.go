package availability

import (
	"context"
	"errors"
	"sort"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var ErrUnknownDraft = errors.New("absence draft does not exist")
var ErrDraftChanged = errors.New("absence draft revision changed")
var ErrDuplicateDraft = errors.New("absence draft already exists")

func uniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

type Draft struct {
	ID       string `json:"id"`
	PersonID string `json:"person_id"`
	StartsOn Date   `json:"starts_on"`
	EndsOn   Date   `json:"ends_on"`
	Revision int64  `json:"revision"`
}

func draftFromPeriod(p Period, revision int64) Draft {
	return Draft{ID: p.ID, PersonID: p.PersonID, StartsOn: p.StartsOn, EndsOn: p.EndsOn, Revision: revision}
}

func (s *PGStore) CreateDraft(ctx context.Context, p Period) (Draft, error) {
	if !p.validForConfirmation() {
		return Draft{}, ErrInvalidPeriod
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO absence_drafts(id,person_id,starts_on,ends_on) VALUES($1,$2,$3,$4)`, p.ID, p.PersonID, p.StartsOn, p.EndsOn)
	if uniqueViolation(err) {
		return Draft{}, ErrDuplicateDraft
	}
	if err != nil {
		return Draft{}, err
	}
	return draftFromPeriod(p, 1), nil
}

func (s *PGStore) UpdateDraft(ctx context.Context, p Period, expected int64) (Draft, error) {
	if !p.validForConfirmation() || expected < 1 {
		return Draft{}, ErrInvalidPeriod
	}
	var next int64
	err := s.pool.QueryRow(ctx, `UPDATE absence_drafts SET person_id=$3,starts_on=$4,ends_on=$5,revision=revision+1,updated_at=now() WHERE id=$1 AND revision=$2 RETURNING revision`, p.ID, expected, p.PersonID, p.StartsOn, p.EndsOn).Scan(&next)
	if err == nil {
		return draftFromPeriod(p, next), nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Draft{}, err
	}
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM absence_drafts WHERE id=$1)`, p.ID).Scan(&exists); err != nil {
		return Draft{}, err
	}
	if !exists {
		return Draft{}, ErrUnknownDraft
	}
	return Draft{}, ErrDraftChanged
}

func (s *PGStore) ReadDraft(ctx context.Context, id string) (Draft, error) {
	var d Draft
	err := s.pool.QueryRow(ctx, `SELECT id,person_id,to_char(starts_on,'YYYY-MM-DD'),to_char(ends_on,'YYYY-MM-DD'),revision FROM absence_drafts WHERE id=$1`, id).Scan(&d.ID, &d.PersonID, &d.StartsOn, &d.EndsOn, &d.Revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return Draft{}, ErrUnknownDraft
	}
	return d, err
}

func (s *PGStore) ListDrafts(ctx context.Context) ([]Draft, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,person_id,to_char(starts_on,'YYYY-MM-DD'),to_char(ends_on,'YYYY-MM-DD'),revision FROM absence_drafts ORDER BY updated_at DESC,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Draft{}
	for rows.Next() {
		var d Draft
		if err := rows.Scan(&d.ID, &d.PersonID, &d.StartsOn, &d.EndsOn, &d.Revision); err != nil {
			return nil, err
		}
		result = append(result, d)
	}
	return result, rows.Err()
}

// ConfirmDraft transfers exactly the saved revision into the active absence
// set and advances availability in the same transaction.
func (s *PGStore) ConfirmDraft(ctx context.Context, id string, expected int64) (uint64, error) {
	if id == "" || expected < 1 {
		return 0, ErrInvalidPeriod
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	var current int64
	if err := tx.QueryRow(ctx, `SELECT revision FROM availability_revision WHERE singleton=true FOR UPDATE`).Scan(&current); err != nil {
		return 0, err
	}
	var p Period
	var rev int64
	err = tx.QueryRow(ctx, `SELECT id,person_id,to_char(starts_on,'YYYY-MM-DD'),to_char(ends_on,'YYYY-MM-DD'),revision FROM absence_drafts WHERE id=$1 FOR UPDATE`, id).Scan(&p.ID, &p.PersonID, &p.StartsOn, &p.EndsOn, &rev)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrUnknownDraft
	}
	if err != nil {
		return 0, err
	}
	if rev != expected {
		return 0, ErrDraftChanged
	}
	_, err = tx.Exec(ctx, `INSERT INTO confirmed_absences(id,person_id,starts_on,ends_on) VALUES($1,$2,$3,$4)`, p.ID, p.PersonID, p.StartsOn, p.EndsOn)
	if uniqueViolation(err) {
		return 0, ErrDuplicatePeriod
	}
	if err != nil {
		return 0, err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM absence_drafts WHERE id=$1`, id); err != nil {
		return 0, err
	}
	if _, err = tx.Exec(ctx, `UPDATE availability_revision SET revision=revision+1 WHERE singleton=true`); err != nil {
		return 0, err
	}
	if err = tx.Commit(ctx); err != nil {
		return 0, err
	}
	return uint64(current + 1), nil
}

func (s *PGStore) ListConfirmed(ctx context.Context) (uint64, []Period, error) {
	snapshot, err := s.Pin(ctx)
	if err != nil {
		return 0, nil, err
	}
	periods := make([]Period, 0, len(snapshot.periods))
	for _, p := range snapshot.periods {
		periods = append(periods, p)
	}
	// Stable order is useful for the operator's list and API tests.
	sort.Slice(periods, func(i, j int) bool { return periods[i].ID < periods[j].ID })
	return snapshot.Revision(), periods, nil
}

func (s *PGStore) ReadConfirmed(ctx context.Context, id string) (Period, error) {
	snapshot, err := s.Pin(ctx)
	if err != nil {
		return Period{}, err
	}
	p, ok := snapshot.periods[id]
	if !ok {
		return Period{}, ErrUnknownPeriod
	}
	return p, nil
}
