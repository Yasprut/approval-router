package catalog

import "sort"

// AssignedPeople returns the unique original people of a resource's role.
// Availability and replacement chains are evaluated later by the route engine.
func (catalog *Catalog) AssignedPeople(resourceID, roleID string) []string {
	people := map[string]bool{}
	for _, assignment := range catalog.assignments[[2]string{resourceID, roleID}] {
		if assignment.SubjectKind == "person" {
			people[assignment.SubjectID] = true
		} else {
			for _, membership := range catalog.groupMemberships[assignment.SubjectID] {
				people[membership.PersonID] = true
			}
		}
	}
	result := make([]string, 0, len(people))
	for id := range people {
		result = append(result, id)
	}
	sort.Strings(result)
	return result
}
