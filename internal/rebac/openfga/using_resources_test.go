package openfga

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"testing"

	"approvalrouter/internal/catalog"
)

func usingPinnedGraph(t *testing.T) *PinnedGraph {
	t.Helper()
	return pinnedTestGraph(t, catalog.Graph{FormatVersion: catalog.GraphFormatVersion,
		Categories: []catalog.Category{{ID: "system", Name: "Система"}},
		Resources: []catalog.Resource{
			{ID: "pg143", Name: "База", CategoryID: "system"},
			{ID: "finance", Name: "Финансы", CategoryID: "system"},
			{ID: "warehouse", Name: "Склад", CategoryID: "system"},
		},
		Uses: []catalog.Use{
			{ID: "u1", ConsumerID: "finance", ProviderID: "pg143", Order: 2},
			{ID: "u2", ConsumerID: "warehouse", ProviderID: "pg143", Order: 1},
		},
	})
}

func TestUsingResourcesVerifiesEveryOrderedRelation(t *testing.T) {
	var checked []string
	client := Client{BaseURL: "http://openfga.test", HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var query struct {
			ModelID string `json:"authorization_model_id"`
			Tuple   Tuple  `json:"tuple_key"`
		}
		if err := json.NewDecoder(r.Body).Decode(&query); err != nil {
			t.Error(err)
		}
		if query.ModelID != "model-v1" || query.Tuple.Relation != "uses" || query.Tuple.User != "resource:cGcxNDM" {
			t.Errorf("wrong pinned use query: %+v", query)
		}
		checked = append(checked, query.Tuple.Object)
		return checkResponse(`{"allowed":true}`), nil
	})}}
	got, err := client.UsingResources(context.Background(), usingPinnedGraph(t), "pg143")
	if err != nil || !reflect.DeepEqual(got, []string{"warehouse", "finance"}) {
		t.Fatalf("using resources = %v, %v", got, err)
	}
	if !reflect.DeepEqual(checked, []string{"resource:d2FyZWhvdXNl", "resource:ZmluYW5jZQ"}) {
		t.Fatalf("checks did not follow explicit order: %v", checked)
	}
}

func TestUsingResourcesRejectsMissingProjectedRelation(t *testing.T) {
	client := Client{BaseURL: "http://openfga.test", HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return checkResponse(`{"allowed":false}`), nil
	})}}
	got, err := client.UsingResources(context.Background(), usingPinnedGraph(t), "pg143")
	if !errors.Is(err, ErrProjectionMismatch) || got != nil {
		t.Fatalf("missing projected use yielded %v, %v", got, err)
	}
}
