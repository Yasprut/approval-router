package integration

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func TestMachineAuthenticationNeverAcceptsEmptyCredentials(t *testing.T) {
	emptyHash := sha256.Sum256(nil)
	config := Config{Sources: []Source{{ID: "misconfigured", TokenSHA256: hex.EncodeToString(emptyHash[:])}}}
	if _, ok := config.Authenticate(""); ok {
		t.Fatal("empty credentials must fail closed even with a misconfigured fingerprint")
	}
	validHash := sha256.Sum256([]byte("valid-token"))
	config.Sources[0] = Source{ID: "source", TokenSHA256: hex.EncodeToString(validHash[:])}
	if source, ok := config.Authenticate("valid-token"); !ok || source.ID != "source" {
		t.Fatal("valid source credential rejected")
	}
	if _, ok := config.Authenticate("wrong-token"); ok {
		t.Fatal("wrong credential accepted")
	}
}
