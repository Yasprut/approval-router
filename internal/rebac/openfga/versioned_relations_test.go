package openfga

import (
	"context"
	"errors"
	"sync"
	"testing"

	"approvalrouter/internal/cache"
)

func TestVersionedRelationsConcurrentColdLoadAndWarmOutage(t *testing.T) {
	p, server, strict := verifiedFixture(t)
	r := NewVersionedRelations(strict.client)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ids, err := r.Candidates(context.Background(), p, "pg143", "owner")
			if err != nil || len(ids) != 1 || ids[0] != "p000" {
				t.Errorf("%v %v", ids, err)
			}
		}()
	}
	wg.Wait()
	server.mu.Lock()
	if server.reads != 1 || server.checks != 1 {
		t.Fatalf("reads=%d checks=%d", server.reads, server.checks)
	}
	server.outage = true
	server.mu.Unlock()
	ids, err := r.Candidates(context.Background(), p, "pg143", "owner")
	if err != nil || len(ids) != 1 {
		t.Fatal(ids, err)
	}
	ids[0] = "changed"
	ids, err = r.Candidates(context.Background(), p, "pg143", "owner")
	if err != nil || ids[0] != "p000" {
		t.Fatal("cache ownership lost", ids, err)
	}
	// Evict only the answer: a warm proof must not fabricate a cold engine answer.
	r.values = cache.New[relationKey, []string](4096, 16<<20)
	if _, err := r.Candidates(context.Background(), p, "pg143", "owner"); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	// A different version/store cannot borrow the warm proof or answer.
	other := *p
	other.storeID = "new-store"
	other.key.store = other.storeID
	if _, err := r.Candidates(context.Background(), &other, "pg143", "owner"); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	server.mu.Lock()
	server.outage = false
	server.mu.Unlock()
	if _, err := r.Candidates(context.Background(), &other, "pg143", "owner"); err != nil {
		t.Fatal(err)
	}
}

func TestVersionedRelationsRejectsColdCorruptionAndRechecksEvictedProof(t *testing.T) {
	p, server, strict := verifiedFixture(t)
	r := NewVersionedRelations(strict.client)
	server.tuples = append(server.tuples, Tuple{User: "user:outside", Relation: "assignee", Object: "role_binding:" + RoleBindingID("pg143", "owner")})
	if _, err := r.Candidates(context.Background(), p, "pg143", "owner"); !errors.Is(err, ErrProjectionMismatch) {
		t.Fatal(err)
	}
	server.tuples = server.tuples[:1]
	if _, err := r.Candidates(context.Background(), p, "pg143", "owner"); err != nil {
		t.Fatal("failed proof retained", err)
	}
	r.versions = cache.New[graphKey, bool](1, 64<<10)
	if _, err := r.Candidates(context.Background(), p, "pg143", "owner"); err != nil {
		t.Fatal(err)
	}
	other := *p
	other.storeID = "other"
	other.key.store = other.storeID
	if _, err := r.Candidates(context.Background(), &other, "pg143", "owner"); err != nil {
		t.Fatal(err)
	}
	server.tuples = nil
	if _, err := r.Candidates(context.Background(), p, "pg143", "owner"); !errors.Is(err, ErrProjectionMismatch) {
		t.Fatal("evicted proof reused", err)
	}
}
