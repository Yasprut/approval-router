package openfga

import "testing"

func TestRoleBindingIDKeepsUIDPairsDistinct(t *testing.T) {
	pairs := [][2]string{
		{"a__b", "c"}, {"a", "b__c"},
		{"a:b", "c"}, {"a", "b:c"},
		{"склад-1", "владелец"}, {"склад", "1-владелец"},
	}
	seen := make(map[string][2]string)
	for _, pair := range pairs {
		id := RoleBindingID(pair[0], pair[1])
		if earlier, ok := seen[id]; ok {
			t.Fatalf("%q and %q share binding ID %q", earlier, pair, id)
		}
		seen[id] = pair
	}
	if got := RoleBindingID("pg143", "technical_owner"); got != "7_cGcxNDMdGVjaG5pY2FsX293bmVy" {
		t.Fatalf("fixture binding ID changed unexpectedly: %q", got)
	}
}
