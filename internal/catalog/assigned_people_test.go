package catalog

import (
	"reflect"
	"testing"
)

func TestAssignedPeoplePreservesExplicitOriginsAndDeduplicates(t *testing.T) {
	g := sampleGraph()
	g.Assignments = append(g.Assignments, Assignment{ID: "duplicate-path", ResourceID: "pg143", RoleID: "technical_owner", SubjectKind: "person", SubjectID: "boris"})
	parsed := parseSample(t, g)
	if got := parsed.AssignedPeople("pg143", "technical_owner"); !reflect.DeepEqual(got, []string{"anna", "boris"}) {
		t.Fatal(got)
	}
	got := parsed.AssignedPeople("pg143", "technical_owner")
	got[0] = "changed"
	if parsed.AssignedPeople("pg143", "technical_owner")[0] != "anna" {
		t.Fatal("caller changed catalog")
	}
	if len(parsed.AssignedPeople("finance", "technical_owner")) != 0 {
		t.Fatal("assignment leaked to a using resource")
	}
	g.Memberships = nil
	parsed = parseSample(t, g)
	if got := parsed.AssignedPeople("pg143", "technical_owner"); !reflect.DeepEqual(got, []string{"anna", "boris"}) {
		t.Fatal(got)
	}
	g.Assignments = g.Assignments[1:2]
	parsed = parseSample(t, g)
	if len(parsed.AssignedPeople("pg143", "technical_owner")) != 0 {
		t.Fatal("empty group produced people")
	}
}
