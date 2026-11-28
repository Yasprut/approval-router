package integration

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"os"
)

type Source struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	TokenSHA256       string   `json:"token_sha256"`
	AccountID         string   `json:"account_id"`
	OwnerAreaID       string   `json:"owner_area_id"`
	AllowedRootIDs    []string `json:"allowed_root_ids"`
	AllowRootCreation bool     `json:"allow_root_creation"`
}
type Config struct {
	Sources []Source `json:"sources"`
	// Explicit initial-population mode: only a graph without routing configuration.
	// Existing route-check suites and the cabinet's publication path stay intact.
	CatalogOnly bool `json:"catalog_only"`
}

func LoadConfig(path string) (Config, error) {
	var c Config
	if path == "" {
		return c, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	if err = decode(data, &c); err != nil {
		return c, err
	}
	if len(c.Sources) == 0 || len(c.Sources) > 32 {
		return c, fmt.Errorf("integration: expected 1..32 sources")
	}
	ids := map[string]bool{}
	tokens := map[string]bool{}
	for _, s := range c.Sources {
		hash, e := hex.DecodeString(s.TokenSHA256)
		canonicalHash := hex.EncodeToString(hash)
		if !externalPattern.MatchString(s.ID) || s.Name == "" || s.AccountID == "" || s.OwnerAreaID == "" || e != nil || len(hash) != 32 || ids[s.ID] || tokens[canonicalHash] {
			return c, fmt.Errorf("integration: invalid or duplicate source %q", s.ID)
		}
		if len(s.AllowedRootIDs) == 0 && !s.AllowRootCreation {
			return c, fmt.Errorf("integration: source %q has no roots", s.ID)
		}
		ids[s.ID] = true
		tokens[canonicalHash] = true
	}
	return c, nil
}
func (c Config) Authenticate(token string) (Source, bool) {
	if token == "" {
		return Source{}, false
	}
	hash := sha256.Sum256([]byte(token))
	for _, s := range c.Sources {
		expected, _ := hex.DecodeString(s.TokenSHA256)
		if len(expected) == 32 && subtle.ConstantTimeCompare(hash[:], expected) == 1 {
			return s, true
		}
	}
	return Source{}, false
}
func (c Config) Source(id string) (Source, bool) {
	for _, s := range c.Sources {
		if s.ID == id {
			return s, true
		}
	}
	return Source{}, false
}
