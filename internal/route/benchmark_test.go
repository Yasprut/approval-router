package route

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"approvalrouter/internal/availability"
	"approvalrouter/internal/catalog"
	"approvalrouter/internal/catalogpg"
	"approvalrouter/internal/pbac"
	"approvalrouter/internal/rebac/openfga"
)

// Measures local calculation costs separately from dependency latency.
func BenchmarkCalculation(b *testing.B) {
	for _, people := range []int{293, 3000} {
		b.Run(fmt.Sprintf("people_%d", people), func(b *testing.B) {
			data, err := os.ReadFile("../pbac/testdata/catalog.json")
			if err != nil {
				b.Fatal(err)
			}
			var g catalog.Graph
			if err := json.Unmarshal(data, &g); err != nil {
				b.Fatal(err)
			}
			for i := 0; i < people; i++ {
				g.People = append(g.People, catalog.Named{ID: fmt.Sprintf("p%d", i), Name: "Person"})
			}
			g.Assignments = []catalog.Assignment{{ID: "owner", ResourceID: "pg143", RoleID: "technical_owner", SubjectKind: "person", SubjectID: "p0"}, {ID: "security", ResourceID: "pg143", RoleID: "security", SubjectKind: "person", SubjectID: "p1"}}
			g.Uses = nil
			for i := range g.Resources {
				if g.Resources[i].ID == "pg143" {
					g.Resources[i].Attributes["criticality"] = json.RawMessage(`"low"`)
				}
			}
			data, err = json.Marshal(g)
			if err != nil {
				b.Fatal(err)
			}
			hash := sha256.Sum256(data)
			v := catalogpg.Version{ID: "bench", SnapshotJSON: data, SnapshotSHA256: hex.EncodeToString(hash[:]), OpenFGAStoreID: "store", OpenFGAModelID: "model"}
			e, err := pbac.NewEvaluator(context.Background())
			if err != nil {
				b.Fatal(err)
			}
			c := Calculator{PBAC: e, Relations: catalogRelations{}, Graphs: openfga.NewGraphCache()}
			s := availability.NewStore().Pin()
			request := Request{RequesterID: "p0", ResourceID: "pg143", AccessTypeID: "modify_data"}
			at := time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				result, err := c.CalculatePinned(context.Background(), v, s, request, at, time.UTC)
				if err != nil || !result.IsReady() {
					b.Fatal(result, err)
				}
			}
		})
	}
}
