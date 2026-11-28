// Package availability holds confirmed absence periods separately from
// published catalog versions. It uses calendar dates supplied by the caller;
// the route service converts the request instant using its business timezone.
package availability

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

var (
	ErrInvalidPeriod    = errors.New("absence period is invalid")
	ErrDuplicatePeriod  = errors.New("absence period ID already exists")
	ErrUnknownPeriod    = errors.New("absence period does not exist")
	ErrAlreadyCancelled = errors.New("remaining absence was already cancelled")
)

// Date is a canonical YYYY-MM-DD calendar date. Date boundaries are inclusive.
type Date string

func ParseDate(value string) (Date, error) {
	parsed, err := time.Parse(time.DateOnly, value)
	if err != nil || parsed.Format(time.DateOnly) != value {
		return "", fmt.Errorf("invalid calendar date %q", value)
	}
	return Date(value), nil
}

func (d Date) valid() bool {
	_, err := ParseDate(string(d))
	return err == nil
}

// Period is an administrator-confirmed absence. ReturnedOn, when set, is the
// first date on which the person is available again. The original end date is
// retained so an older revision can still explain the original confirmation.
type Period struct {
	ID         string
	PersonID   string
	StartsOn   Date
	EndsOn     Date
	ReturnedOn Date
}

func (p Period) validForConfirmation() bool {
	return p.ID != "" && p.PersonID != "" && p.StartsOn.valid() &&
		p.EndsOn.valid() && p.StartsOn <= p.EndsOn && p.ReturnedOn == ""
}

// Snapshot is an immutable view of confirmed absences at one revision.
// Its internal map is never changed after the snapshot is created.
type Snapshot struct {
	revision uint64
	periods  map[string]Period
	byPerson map[string][]Period
}

func (s Snapshot) Revision() uint64 {
	return s.revision
}

func (s Snapshot) IsAbsent(personID string, on Date) (bool, error) {
	if !on.valid() {
		return false, fmt.Errorf("invalid evaluation date %q", on)
	}
	periods := s.byPerson[personID]
	if s.byPerson == nil { // Compatibility for a zero or manually built snapshot.
		for _, p := range s.periods {
			if p.PersonID == personID {
				periods = append(periods, p)
			}
		}
	}
	for _, period := range periods {
		if period.PersonID != personID || on < period.StartsOn || on > period.EndsOn {
			continue
		}
		if period.ReturnedOn == "" || on < period.ReturnedOn {
			return true, nil
		}
	}
	return false, nil
}

// Store is an in-memory test/prototype source. PGStore is the durable source
// used by the route service in a deployed process.
type Store struct {
	mu      sync.RWMutex
	current Snapshot
}

func NewStore() *Store {
	return &Store{current: Snapshot{periods: make(map[string]Period)}}
}

// Pin returns one availability revision for the whole route calculation.
func (s *Store) Pin() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.current
}

// Confirm activates a period in a new revision. Editing an unconfirmed draft
// is outside this store and cannot change any pinned snapshot.
func (s *Store) Confirm(period Period) (uint64, error) {
	if !period.validForConfirmation() {
		return 0, ErrInvalidPeriod
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.current.periods[period.ID]; exists {
		return 0, ErrDuplicatePeriod
	}
	next := s.copyCurrent()
	next.periods[period.ID] = period
	next.byPerson = indexPeriods(next.periods)
	s.current = next
	return next.revision, nil
}

// CancelRemaining makes a person available from returnedOn onward, without
// changing what an earlier pinned revision would have returned.
func (s *Store) CancelRemaining(periodID string, returnedOn Date) (uint64, error) {
	if !returnedOn.valid() {
		return 0, ErrInvalidPeriod
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	period, exists := s.current.periods[periodID]
	if !exists {
		return 0, ErrUnknownPeriod
	}
	if period.ReturnedOn != "" {
		return 0, ErrAlreadyCancelled
	}
	if returnedOn < period.StartsOn || returnedOn > period.EndsOn {
		return 0, ErrInvalidPeriod
	}
	next := s.copyCurrent()
	period.ReturnedOn = returnedOn
	next.periods[periodID] = period
	next.byPerson = indexPeriods(next.periods)
	s.current = next
	return next.revision, nil
}

func (s *Store) copyCurrent() Snapshot {
	periods := make(map[string]Period, len(s.current.periods)+1)
	for id, period := range s.current.periods {
		periods[id] = period
	}
	return Snapshot{revision: s.current.revision + 1, periods: periods}
}

// WithVirtualAbsences returns a private research view at the same real revision.
// No Store or PostgreSQL state is changed. All requested users are absent on
// the pinned business date; the caller records this scenario separately.
func (s Snapshot) WithVirtualAbsences(users []string, on Date) (Snapshot, error) {
	if !on.valid() {
		return Snapshot{}, ErrInvalidPeriod
	}
	periods := make(map[string]Period, len(s.periods)+len(users))
	for id, p := range s.periods {
		periods[id] = p
	}
	for i, user := range users {
		if user == "" {
			return Snapshot{}, ErrInvalidPeriod
		}
		id := fmt.Sprintf("virtual-impact-%d", i)
		for {
			if _, exists := periods[id]; !exists {
				break
			}
			id += "_"
		}
		periods[id] = Period{ID: id, PersonID: user, StartsOn: on, EndsOn: on}
	}
	return Snapshot{revision: s.revision, periods: periods, byPerson: indexPeriods(periods)}, nil
}
