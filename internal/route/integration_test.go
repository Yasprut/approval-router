package route

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"reflect"
	"testing"
	"time"

	"approvalrouter/internal/availability"
	"approvalrouter/internal/catalogpg"
	"approvalrouter/internal/pbac"
	"approvalrouter/internal/publication"
	"approvalrouter/internal/rebac/openfga"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPreparedVersionBuildsRouteWithPostgresAndOpenFGA(t *testing.T) {
	dsn, baseURL := os.Getenv("CATALOG_TEST_DSN"), os.Getenv("OPENFGA_TEST_URL")
	if dsn == "" || baseURL == "" {
		t.Skip("set CATALOG_TEST_DSN and OPENFGA_TEST_URL")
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
	schema := "test_route_" + hex.EncodeToString(random)
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	catalogStore := catalogpg.New(pool)
	if err := catalogStore.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	availabilityStore := availability.NewPGStore(pool)
	if err := availabilityStore.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	fga := openfga.Client{BaseURL: baseURL}
	prepared, err := (publication.Service{Catalog: catalogStore, OpenFGA: fga, Projector: publication.GraphProjector}).Prepare(ctx, "route-v1", routeVersion(t).SnapshotJSON)
	if err != nil {
		t.Fatal(err)
	}
	start, _ := availability.ParseDate("2026-10-10")
	end, _ := availability.ParseDate("2026-10-20")
	if _, err := availabilityStore.Confirm(ctx, availability.Period{ID: "leave-a", PersonID: "a", StartsOn: start, EndsOn: end}); err != nil {
		t.Fatal(err)
	}
	absences, err := availabilityStore.Pin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	evaluator, err := pbac.NewEvaluator(ctx)
	if err != nil {
		t.Fatal(err)
	}
	duration := uint32(40)
	result, err := (Calculator{PBAC: evaluator, Relations: openfga.NewVerifiedRelations(fga), Graphs: openfga.NewGraphCache()}).CalculatePinned(ctx, prepared, absences,
		Request{RequesterID: "requester", ResourceID: "payments", AccessTypeID: "export", Purpose: "audit", DurationDays: &duration},
		time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC), time.UTC)
	if err != nil || !result.IsReady() || len(result.Ready) != 2 || len(result.Ready[1].Tasks) != 2 ||
		result.Context.ConfigurationVersionID != "route-v1" || result.Context.AvailabilityVersionID != "1" {
		t.Fatalf("prepared route = %+v, %v", result, err)
	}
	if result.Ready[1].Tasks[1].CandidateUserIDs[0] != "x" || result.Ready[1].Tasks[1].CandidateUserIDs[1] != "y" {
		t.Fatalf("substitutes = %+v", result.Ready[1].Tasks[1])
	}
	// The active service now uses the opaque snapshot path; a mutable Version
	// copy cannot poison that path, even while the graph cache is already warm.
	trustedGraphs := openfga.NewGraphCache()

	// Test the active-version read path independently of the still-unfinished
	// business publication validator.
	if err := catalogStore.Activate(ctx, "", "route-v1"); err != nil {
		t.Fatal(err)
	}
	service := Service{Catalog: catalogStore, Availability: availabilityStore,
		Calculator: Calculator{PBAC: evaluator, Relations: openfga.NewVersionedRelations(fga), Graphs: trustedGraphs}, BusinessZone: time.UTC,
		Now: func() time.Time { return time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC) }}
	active, err := service.Calculate(ctx, Request{RequesterID: "requester", ResourceID: "payments", AccessTypeID: "export", Purpose: "audit", DurationDays: &duration})
	if err != nil || !active.IsReady() || active.Context.ConfigurationVersionID != "route-v1" || active.Context.AvailabilityVersionID != "1" || len(active.Ready[1].Tasks) != 2 {
		t.Fatalf("active route = %+v, %v", active, err)
	}
	opaque, err := catalogStore.PinSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	exported := opaque.Version()
	original, err := trustedGraphs.PinSnapshot(ctx, opaque)
	if err != nil {
		t.Fatal(err)
	}
	exported.SnapshotJSON[0] = 'x'
	if _, err := trustedGraphs.Pin(ctx, exported); !errors.Is(err, openfga.ErrInvalidPinnedGraph) {
		t.Fatal("raw input bypassed integrity check", err)
	}
	after, err := trustedGraphs.PinSnapshot(ctx, opaque)
	if err != nil || after != original {
		t.Fatal("immutable graph changed", err)
	}
	expected, err := service.Calculator.CalculatePinned(ctx, opaque.Version(), absences, Request{RequesterID: "requester", ResourceID: "payments", AccessTypeID: "export", Purpose: "audit", DurationDays: &duration}, active.Context.EvaluatedAt, time.UTC)
	if err != nil || !reflect.DeepEqual(expected, active) {
		t.Fatal("trusted/raw routes differ", expected, active, err)
	}

}
