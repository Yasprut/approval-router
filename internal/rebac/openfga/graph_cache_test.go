package openfga

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"testing"

	"approvalrouter/internal/catalog"
	"approvalrouter/internal/catalogpg"
)

func TestGraphCacheUsesWholeIdentityAndVerifiesBytes(t *testing.T) {
	g := catalog.Graph{FormatVersion: 1, People: []catalog.Named{{ID: "a", Name: "A"}}}
	data, _ := json.Marshal(g)
	hash := sha256.Sum256(data)
	v := catalogpg.Version{ID: "v1", SnapshotJSON: data, SnapshotSHA256: hex.EncodeToString(hash[:]), OpenFGAStoreID: "store", OpenFGAModelID: "model"}
	c := NewGraphCache()
	first, err := c.Pin(context.Background(), v)
	if err != nil {
		t.Fatal(err)
	}
	warm, err := c.Pin(context.Background(), v)
	if err != nil || first != warm {
		t.Fatal("cache miss", err)
	}
	v.OpenFGAStoreID = "other"
	other, err := c.Pin(context.Background(), v)
	if err != nil || other == first {
		t.Fatal("store identity mixed", err)
	}
	v.SnapshotJSON[0] = 'x'
	if _, err := c.Pin(context.Background(), v); !errors.Is(err, ErrInvalidPinnedGraph) {
		t.Fatal("warm cache hid corrupt input", err)
	}
	if !first.Catalog().HasPerson("a") {
		t.Fatal("caller changed cached graph")
	}
}
