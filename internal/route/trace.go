package route

import (
	"approvalrouter/internal/availability"
	"approvalrouter/internal/catalogpg"
	"approvalrouter/internal/pbac"
	"approvalrouter/internal/rebac/openfga"
	"context"
	"time"
)

const MaxTraceEvents = 512

// Trace contains only branches actually executed in an administrative pass.
// Truncating this diagnostic never changes or truncates route obligations.
type TraceEvent struct {
	Kind         string `json:"kind"`
	PolicyTaskID string `json:"policy_task_id,omitempty"`
	PolicyID     string `json:"policy_id,omitempty"`
	ResourceID   string `json:"resource_id,omitempty"`
	PersonID     string `json:"person_id,omitempty"`
	NeighborID   string `json:"neighbor_id,omitempty"`
	RelationKind string `json:"relation_kind,omitempty"`
}
type SearchTrace struct {
	Events          []TraceEvent `json:"events"`
	Truncated       bool         `json:"truncated"`
	TotalMicros     int64        `json:"total_micros"`
	PBACMicros      int64        `json:"pbac_micros"`
	RelationsMicros int64        `json:"relations_micros"`
	RelationCalls   int          `json:"relation_calls"`
}

func (c Calculator) record(kind, person, neighbor, relation string) {
	if c.trace == nil {
		return
	}
	if len(c.trace.Events) == MaxTraceEvents {
		c.trace.Truncated = true
		return
	}
	event := c.traceTask
	event.Kind = kind
	event.PersonID = person
	event.NeighborID = neighbor
	event.RelationKind = relation
	c.trace.Events = append(c.trace.Events, event)
}
func (c Calculator) CalculatePinnedTraced(ctx context.Context, version catalogpg.Version, absences availability.Snapshot, request Request, at time.Time, zone *time.Location) (Result, pbac.Decision, SearchTrace, error) {
	started := time.Now()
	trace := SearchTrace{Events: []TraceEvent{}}
	c.trace = &trace
	result, decision, err := c.CalculatePinnedExplained(ctx, version, absences, request, at, zone)
	trace.TotalMicros = time.Since(started).Microseconds()
	return result, decision, trace, err
}

type tracedRelations struct {
	openfga.Relations
	trace *SearchTrace
}

func (r tracedRelations) Candidates(ctx context.Context, p *openfga.PinnedGraph, resource, role string) ([]string, error) {
	start := time.Now()
	defer func() { r.trace.RelationsMicros += time.Since(start).Microseconds(); r.trace.RelationCalls++ }()
	return r.Relations.Candidates(ctx, p, resource, role)
}
func (r tracedRelations) UsingResources(ctx context.Context, p *openfga.PinnedGraph, resource string) ([]string, error) {
	start := time.Now()
	defer func() { r.trace.RelationsMicros += time.Since(start).Microseconds(); r.trace.RelationCalls++ }()
	return r.Relations.UsingResources(ctx, p, resource)
}
func (r tracedRelations) Replacements(ctx context.Context, p *openfga.PinnedGraph, person, kind string) ([]string, error) {
	start := time.Now()
	defer func() { r.trace.RelationsMicros += time.Since(start).Microseconds(); r.trace.RelationCalls++ }()
	return r.Relations.Replacements(ctx, p, person, kind)
}
