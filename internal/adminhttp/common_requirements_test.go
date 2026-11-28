package adminhttp

import (
	"encoding/json"
	"errors"
	"os"
	"testing"

	"approvalrouter/internal/catalog"
)

func commonHTTPGraph(t *testing.T) catalog.Graph {
	t.Helper()
	raw, err := os.ReadFile("../../examples/common-requirements/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var g catalog.Graph
	if err = json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	return g
}
func TestEditorCannotStripOrDowngradeCommonRequirements(t *testing.T) {
	base, _ := json.Marshal(commonHTTPGraph(t))
	for _, tc := range []struct {
		name   string
		change func(*catalog.Graph)
	}{
		{"strip policy", func(g *catalog.Graph) { g.Policies = g.Policies[1:] }},
		{"downgrade", func(g *catalog.Graph) { g.Policies[0].Protected = false }},
		{"change conditions", func(g *catalog.Graph) { g.Policies[0].Conditions[0].Value = json.RawMessage(`"other"`) }},
		{"move common stage", func(g *catalog.Graph) { g.CommonStages[0].Phase = "after_local" }},
		{"remove stages", func(g *catalog.Graph) { g.CommonStages = nil }},
		{"add protected policy", func(g *catalog.Graph) { p := g.Policies[0]; p.ID = "new-common"; g.Policies = append(g.Policies, p) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := commonHTTPGraph(t)
			tc.change(&g)
			next, _ := json.Marshal(g)
			if err := commonConfigurationUnchanged(base, next); !errors.Is(err, ErrForbidden) {
				t.Fatal(err)
			}
		})
	}
	g := commonHTTPGraph(t)
	g.Layouts[0].Name = "Independent Redis"
	g.Policies[3].ExceptionReason = "Уточнённая причина в отдельном PR"
	next, _ := json.Marshal(g)
	if err := commonConfigurationUnchanged(base, next); err != nil {
		t.Fatal(err)
	}
}
func TestCommonReviewHighlightsExceptionsAndAncestorCoverageChanges(t *testing.T) {
	g := commonHTTPGraph(t)
	base, _ := json.Marshal(g)
	g.Resources[0].CategoryID = "db"
	g.Policies[3].ExceptionReason = "Новая причина"
	next, _ := json.Marshal(g)
	warnings, err := commonChangeWarnings(base, next)
	if err != nil {
		t.Fatal(err)
	}
	codes := map[string]bool{}
	for _, w := range warnings {
		codes[w.Code] = true
	}
	if !codes["protected_exception_changed"] || !codes["resource_coverage_changed"] {
		t.Fatal(warnings)
	}
	g = commonHTTPGraph(t)
	g.CommonStages[0].Phase = "after_local"
	next, _ = json.Marshal(g)
	warnings, err = commonChangeWarnings(base, next)
	if err != nil || len(warnings) != 1 || warnings[0].Code != "common_stages_changed" {
		t.Fatal(warnings, err)
	}
}

func TestEditorCanProposeMixedParallelTaskWithoutChangingProtection(t *testing.T) {
	g := commonHTTPGraph(t)
	base, _ := json.Marshal(g)
	g.PolicySemanticsVersion = catalog.MixedParallelPolicySemanticsVersion
	g.Policies[2].Tasks[0].Position = "common-security"
	next, _ := json.Marshal(g)
	if err := commonConfigurationUnchanged(base, next); err != nil {
		t.Fatal(err)
	}
	if err := g.Validate(); err != nil {
		t.Fatal(err)
	}
	g.Policies[0].Tasks[0].Position = "common-security"
	next, _ = json.Marshal(g)
	if err := commonConfigurationUnchanged(base, next); !errors.Is(err, ErrForbidden) {
		t.Fatal("mixed placement must not allow protected moves", err)
	}
}
