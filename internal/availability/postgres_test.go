package availability

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"github.com/jackc/pgx/v5"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresAvailabilitySurvivesNewStoreAndKeepsPinnedRevision(t *testing.T) {
	dsn := os.Getenv("CATALOG_TEST_DSN")
	if dsn == "" {
		t.Skip("set CATALOG_TEST_DSN for PostgreSQL integration test")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	random := make([]byte, 8)
	if _, err := rand.Read(random); err != nil {
		t.Fatal(err)
	}
	schema := "test_availability_" + hex.EncodeToString(random)
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	queries := &periodQueryCounter{}
	config.ConnConfig.Tracer = queries
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store := NewPGStore(pool)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	before, err := store.Pin(ctx)
	if err != nil || before.Revision() != 0 {
		t.Fatalf("initial = %d, %v", before.Revision(), err)
	}
	period := Period{ID: "leave-1", PersonID: "anna", StartsOn: date(t, "2026-10-10"), EndsOn: date(t, "2026-10-20")}
	if revision, err := store.Confirm(ctx, period); err != nil || revision != 1 {
		t.Fatalf("confirm = %d, %v", revision, err)
	}
	if _, err := store.Confirm(ctx, period); !errors.Is(err, ErrDuplicatePeriod) {
		t.Fatalf("duplicate = %v", err)
	}
	// A new store instance reads the same durable revision and period.
	restarted := NewPGStore(pool)
	confirmed, err := restarted.Pin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	absent, err := confirmed.IsAbsent("anna", date(t, "2026-10-15"))
	if err != nil || !absent || confirmed.Revision() != 1 {
		t.Fatalf("confirmed = %t, %d, %v", absent, confirmed.Revision(), err)
	}
	if revision, err := restarted.CancelRemaining(ctx, "leave-1", date(t, "2026-10-15")); err != nil || revision != 2 {
		t.Fatalf("cancel = %d, %v", revision, err)
	}
	after, err := store.Pin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	oldAbsent, _ := confirmed.IsAbsent("anna", date(t, "2026-10-15"))
	newAbsent, _ := after.IsAbsent("anna", date(t, "2026-10-15"))
	if !oldAbsent || newAbsent || after.Revision() != 2 {
		t.Fatalf("old/new = %t/%t, revision %d", oldAbsent, newAbsent, after.Revision())
	}
	reads := queries.reads.Load()
	for i := 0; i < 10; i++ {
		warm, err := store.Pin(ctx)
		if err != nil || warm.Revision() != 2 {
			t.Fatal(warm, err)
		}
	}
	if queries.reads.Load() != reads {
		t.Fatal("warm pins reloaded all absence periods")
	}

}

type periodQueryCounter struct{ reads atomic.Int64 }

func (q *periodQueryCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if strings.Contains(data.SQL, "SELECT id, person_id,") {
		q.reads.Add(1)
	}
	return ctx
}
func (*periodQueryCounter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}
