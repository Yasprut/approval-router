package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"runtime/pprof"
	"strconv"
	"testing"
	"time"

	"approvalrouter/internal/availability"
	"approvalrouter/internal/catalogpg"
	"approvalrouter/internal/operation"
	"approvalrouter/internal/pbac"
	"approvalrouter/internal/rebac/openfga"
	"approvalrouter/internal/review"
	"approvalrouter/internal/route"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Profile the actual service calculation with real dependencies, separately
// from the gRPC load measurements. Warm-up is excluded from the CPU profile.
// Run only while other harness runs have finished; reads the active test version.
func TestProfileCalculation(t *testing.T) {
	prefix := os.Getenv("LOAD_PROFILE_OUTPUT")
	if prefix == "" {
		t.Skip("opt-in isolated profile")
	}
	if os.Getenv("SMOKE_ISOLATED") != "1" {
		t.Fatal("isolated project required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	pool, err := pgxpool.New(ctx, os.Getenv("CATALOG_TEST_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	evaluator, err := pbac.NewEvaluator(ctx)
	if err != nil {
		t.Fatal(err)
	}
	zone, err := time.LoadLocation("Europe/Moscow")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../../examples/enterprise/checks.json")
	if err != nil {
		t.Fatal(err)
	}
	suite, err := review.ParseSuite(data)
	if err != nil {
		t.Fatal(err)
	}
	client := openfga.Client{BaseURL: os.Getenv("OPENFGA_TEST_URL"), HTTP: &http.Client{Timeout: 5 * time.Second}, Limit: operation.NewLimit(8)}
	service := route.Service{Catalog: catalogpg.New(pool), Availability: availability.NewPGStore(pool), BusinessZone: zone, Calculator: route.Calculator{PBAC: evaluator, Relations: openfga.NewVersionedRelations(client), Graphs: openfga.NewGraphCache()}}
	for _, c := range suite.Checks {
		if _, err := service.Calculate(ctx, c.Request); err != nil {
			t.Fatal(err)
		}
	}
	snapshot, err := service.Catalog.(*catalogpg.Store).PinSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pinned, err := service.Calculator.Graphs.PinSnapshot(ctx, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	candidates := make(map[string]map[string]int)
	for _, check := range suite.Checks {
		full, err := pinned.Catalog().PolicyView(check.Request.ResourceID)
		if err != nil {
			t.Fatal(err)
		}
		brief, err := pinned.Catalog().CandidatePolicyView(check.Request.ResourceID, check.Request.AccessTypeID)
		if err != nil {
			t.Fatal(err)
		}
		candidates[check.ID] = map[string]int{"full": len(full.Policies), "indexed": len(brief.Policies)}
	}
	runtime.GC()
	writeAllocs := func(suffix string) {
		f, err := os.Create(prefix + suffix)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err = pprof.Lookup("allocs").WriteTo(f, 0); err != nil {
			t.Fatal(err)
		}
	}
	writeAllocs("-before-allocs.pprof")
	f, err := os.Create(prefix + "-cpu.pprof")
	if err != nil {
		t.Fatal(err)
	}
	if err := pprof.StartCPUProfile(f); err != nil {
		f.Close()
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	calls := 110
	if configured := os.Getenv("LOAD_PROFILE_CALLS"); configured != "" {
		calls, err = strconv.Atoi(configured)
		if err != nil || calls < 110 || calls > 22000 {
			t.Fatal("invalid profile call count")
		}
	}
	for i := 0; i < calls; i++ {
		c := suite.Checks[i%len(suite.Checks)]
		r, err := service.Calculate(ctx, c.Request)
		if err != nil {
			pprof.StopCPUProfile()
			f.Close()
			t.Fatal(err)
		}
		if r.IsReady() != (c.Expect == "ready") {
			pprof.StopCPUProfile()
			f.Close()
			t.Fatal("unexpected result")
		}
	}
	elapsed := time.Since(start)
	runtime.ReadMemStats(&after)
	pprof.StopCPUProfile()
	f.Close()
	runtime.GC()
	writeAllocs("-after-allocs.pprof")
	if err = save(prefix+"-summary.json", map[string]any{"policy_candidates": candidates, "calls": calls, "seconds": elapsed.Seconds(), "bytes_per_call": (after.TotalAlloc - before.TotalAlloc) / uint64(calls), "allocs_per_call": (after.Mallocs - before.Mallocs) / uint64(calls), "note": "serial warm domain service with real PostgreSQL/OpenFGA; no gRPC"}); err != nil {
		t.Fatal(err)
	}
	fmt.Printf("profile: %d warm calculations in %s\n", calls, elapsed)
}
