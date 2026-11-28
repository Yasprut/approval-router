package impact

import (
	"approvalrouter/internal/catalog"
	"approvalrouter/internal/route"
	"encoding/json"
	"math"
	"sort"
	"strconv"
)

const GeneratorVersion = 2
const MaxScenarios = 2048

type Scenario struct {
	ID      string        `json:"id"`
	Request route.Request `json:"request"`
	Virtual bool          `json:"virtual"`
}
type PairCoverage struct {
	Pair
	Before bool `json:"before"`
	After  bool `json:"after"`
}
type Plan struct {
	GeneratorVersion int            `json:"generator_version"`
	Pairs            []PairCoverage `json:"pairs"`
	TotalScenarios   int            `json:"total_scenarios"`
	Scenarios        []Scenario     `json:"scenarios"`
	Durations        []*uint32      `json:"durations"`
	Purposes         []string       `json:"purposes"`
}

func BuildPlan(before, after catalog.Graph, requester string, limit int, virtual bool) (Plan, error) {
	return buildPlan(before, after, requester, limit, virtual, nil)
}

// BuildPlanForPairs bounds research to explicitly selected resource/access
// pairs. Dynamic boundaries still come from both snapshots, using the same
// generator as the whole-catalog analysis.
func BuildPlanForPairs(before, after catalog.Graph, requester string, limit int, virtual bool, allowed []Pair) (Plan, error) {
	set := map[Pair]bool{}
	for _, pair := range allowed {
		set[pair] = true
	}
	return buildPlan(before, after, requester, limit, virtual, set)
}

func buildPlan(before, after catalog.Graph, requester string, limit int, virtual bool, allowed map[Pair]bool) (Plan, error) {
	if limit < 1 || limit > MaxScenarios || requester == "" {
		return Plan{}, route.ErrInvalidRequest
	}
	pairs := map[Pair]*PairCoverage{}
	durations := map[uint32]bool{1: true}
	purposes := map[string]bool{"": true}
	for side, g := range []catalog.Graph{before, after} {
		for _, r := range g.Resources {
			if !r.Requestable {
				continue
			}
			for _, c := range g.Categories {
				if c.ID != r.CategoryID {
					continue
				}
				for _, a := range c.AccessTypes {
					disabled := false
					for _, id := range r.DisabledAccessTypeIDs {
						disabled = disabled || id == a.ID
					}
					if disabled {
						continue
					}
					pair := Pair{r.ID, a.ID}
					if allowed != nil && !allowed[pair] {
						continue
					}
					if pairs[pair] == nil {
						pairs[pair] = &PairCoverage{Pair: pair}
					}
					if side == 0 {
						pairs[pair].Before = true
					} else {
						pairs[pair].After = true
					}
				}
			}
		}
		conditions := []catalog.Condition{}
		for _, l := range g.Layouts {
			conditions = append(conditions, l.Conditions...)
		}
		for _, p := range g.Policies {
			conditions = append(conditions, p.Conditions...)
		}
		for _, c := range conditions {
			switch c.Kind {
			case "duration_gt", "duration_gte", "duration_lte":
				var n uint32
				_ = json.Unmarshal(c.Value, &n)
				if n > 1 {
					durations[n-1] = true
				}
				if n > 0 {
					durations[n] = true
				}
				if n < math.MaxUint32 {
					durations[n+1] = true
				}
			case "purpose_eq":
				var v string
				_ = json.Unmarshal(c.Value, &v)
				purposes[v] = true
			case "purpose_in":
				var values []string
				_ = json.Unmarshal(c.Value, &values)
				for _, v := range values {
					purposes[v] = true
				}
			}
		}
	}
	other := "__impact_other__"
	for purposes[other] {
		other += "_"
	}
	purposes[other] = true
	plan := Plan{GeneratorVersion: GeneratorVersion, Pairs: []PairCoverage{}, Scenarios: []Scenario{}, Durations: []*uint32{nil}}
	for _, p := range pairs {
		plan.Pairs = append(plan.Pairs, *p)
	}
	sort.Slice(plan.Pairs, func(i, j int) bool {
		a, b := plan.Pairs[i], plan.Pairs[j]
		if a.ResourceID != b.ResourceID {
			return a.ResourceID < b.ResourceID
		}
		return a.AccessID < b.AccessID
	})
	var numbers []uint32
	for n := range durations {
		numbers = append(numbers, n)
	}
	sort.Slice(numbers, func(i, j int) bool { return numbers[i] < numbers[j] })
	for _, n := range numbers {
		n := n
		plan.Durations = append(plan.Durations, &n)
	}
	for v := range purposes {
		plan.Purposes = append(plan.Purposes, v)
	}
	sort.Strings(plan.Purposes)
	variants := 1
	if virtual {
		variants = 2
	}
	plan.TotalScenarios = len(plan.Pairs) * len(plan.Durations) * len(plan.Purposes) * variants
	// Round robin through all pairs before adding boundary variants. A bounded
	// first batch must not silently spend its entire budget on the first resource.
	serial := 0
	for v := 0; v < variants; v++ {
		for _, duration := range plan.Durations {
			for _, purpose := range plan.Purposes {
				for _, p := range plan.Pairs {
					if len(plan.Scenarios) == limit {
						return plan, nil
					}
					serial++
					plan.Scenarios = append(plan.Scenarios, Scenario{ID: strconv.Itoa(serial), Request: route.Request{RequesterID: requester, ResourceID: p.ResourceID, AccessTypeID: p.AccessID, DurationDays: duration, Purpose: purpose}, Virtual: v == 1})
				}
			}
		}
	}
	return plan, nil
}
