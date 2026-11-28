package jsoncheck

import (
	"strings"
	"testing"
)

func TestUniqueObjectKeys(t *testing.T) {
	for _, test := range []struct {
		name      string
		data      string
		duplicate bool
	}{
		{"valid nested", `{"a":[{"x":1},{"x":2}],"b":null}`, false},
		{"top level", `{"a":1,"a":2}`, true},
		{"nested", `{"a":{"x":1,"x":2}}`, true},
		{"escaped equivalent", `{"a":1,"\u0061":2}`, true},
		{"trailing", `{"a":1} {"b":2}`, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := UniqueObjectKeys([]byte(test.data))
			if test.name == "trailing" {
				if err == nil {
					t.Fatal("trailing value accepted")
				}
				return
			}
			if test.duplicate != strings.Contains(errorString(err), "duplicate JSON key") {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func errorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
