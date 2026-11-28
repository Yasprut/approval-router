package availability

import (
	"errors"
	"sync"
	"testing"
)

func date(t *testing.T, value string) Date {
	t.Helper()
	d, err := ParseDate(value)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestConfirmedPeriodAndEarlyReturn(t *testing.T) {
	store := NewStore()
	period := Period{
		ID: "leave-1", PersonID: "anna",
		StartsOn: date(t, "2026-10-10"), EndsOn: date(t, "2026-10-20"),
	}
	beforeConfirmation := store.Pin()
	if revision, err := store.Confirm(period); err != nil || revision != 1 {
		t.Fatalf("confirm revision = %d, error = %v", revision, err)
	}
	duringLeave := store.Pin()
	if duringLeave.Revision() != 1 {
		t.Fatalf("availability revision = %d, want 1", duringLeave.Revision())
	}

	for _, check := range []struct {
		snapshot Snapshot
		person   string
		on       Date
		want     bool
	}{
		{beforeConfirmation, "anna", date(t, "2026-10-10"), false},
		{duringLeave, "anna", date(t, "2026-10-09"), false},
		{duringLeave, "anna", date(t, "2026-10-10"), true},
		{duringLeave, "anna", date(t, "2026-10-20"), true},
		{duringLeave, "anna", date(t, "2026-10-21"), false},
		{duringLeave, "boris", date(t, "2026-10-15"), false},
	} {
		got, err := check.snapshot.IsAbsent(check.person, check.on)
		if err != nil || got != check.want {
			t.Fatalf("IsAbsent(%q, %q) = %t, %v; want %t", check.person, check.on, got, err, check.want)
		}
	}

	if revision, err := store.CancelRemaining(period.ID, date(t, "2026-10-15")); err != nil || revision != 2 {
		t.Fatalf("cancel revision = %d, error = %v", revision, err)
	}
	afterReturn := store.Pin()
	for _, check := range []struct {
		snapshot Snapshot
		on       Date
		want     bool
	}{
		{duringLeave, date(t, "2026-10-16"), true},
		{afterReturn, date(t, "2026-10-14"), true},
		{afterReturn, date(t, "2026-10-15"), false},
		{afterReturn, date(t, "2026-10-20"), false},
	} {
		got, err := check.snapshot.IsAbsent("anna", check.on)
		if err != nil || got != check.want {
			t.Fatalf("IsAbsent at %q = %t, %v; want %t", check.on, got, err, check.want)
		}
	}
}

func TestInvalidChangesLeaveRevisionUnchanged(t *testing.T) {
	store := NewStore()
	period := Period{ID: "leave-1", PersonID: "anna", StartsOn: date(t, "2026-10-10"), EndsOn: date(t, "2026-10-20")}
	if _, err := store.Confirm(period); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Confirm(period); !errors.Is(err, ErrDuplicatePeriod) {
		t.Fatalf("duplicate confirmation error = %v", err)
	}
	if _, err := store.CancelRemaining("missing", date(t, "2026-10-15")); !errors.Is(err, ErrUnknownPeriod) {
		t.Fatalf("unknown period error = %v", err)
	}
	if _, err := store.CancelRemaining(period.ID, date(t, "2026-10-21")); !errors.Is(err, ErrInvalidPeriod) {
		t.Fatalf("out-of-range cancellation error = %v", err)
	}
	if store.Pin().Revision() != 1 {
		t.Fatalf("invalid changes advanced availability revision to %d", store.Pin().Revision())
	}
	if _, err := ParseDate("2026-02-30"); err == nil {
		t.Fatal("invalid calendar date was accepted")
	}
}

func TestConcurrentPinAndCancellationDoNotMixRevisions(t *testing.T) {
	store := NewStore()
	period := Period{ID: "leave-1", PersonID: "anna", StartsOn: date(t, "2026-10-10"), EndsOn: date(t, "2026-10-20")}
	if _, err := store.Confirm(period); err != nil {
		t.Fatal(err)
	}
	on := date(t, "2026-10-16")
	problems := make(chan string, 1)
	var readers sync.WaitGroup
	for i := 0; i < 8; i++ {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for j := 0; j < 100; j++ {
				snapshot := store.Pin()
				absent, err := snapshot.IsAbsent("anna", on)
				if err != nil || (snapshot.Revision() == 1 && !absent) || (snapshot.Revision() == 2 && absent) {
					select {
					case problems <- "snapshot contained inconsistent availability":
					default:
					}
					return
				}
			}
		}()
	}
	if _, err := store.CancelRemaining(period.ID, date(t, "2026-10-15")); err != nil {
		t.Fatal(err)
	}
	readers.Wait()
	select {
	case problem := <-problems:
		t.Fatal(problem)
	default:
	}
}
