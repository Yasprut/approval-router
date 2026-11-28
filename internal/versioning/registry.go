// Package versioning keeps the catalog and relationship projection used by one
// route calculation together. Durable storage and projection preparation are
// separate concerns; this registry only makes the active-version switch atomic.
package versioning

import (
	"errors"
	"sync"
)

var (
	ErrInvalidVersion = errors.New("version must have an ID, catalog snapshot, and relationship snapshot")
	ErrDuplicateID    = errors.New("version ID already registered")
	ErrUnknownVersion = errors.New("version is not registered")
	ErrActiveChanged  = errors.New("active version changed before publication")
)

// Version names an immutable catalog snapshot and its matching, isolated
// relationship projection. Policies belong to the catalog snapshot.
type Version struct {
	ID                     string
	CatalogSnapshotID      string
	RelationshipSnapshotID string
}

// Registry holds prepared versions and the active pointer. A caller must
// prepare and verify both snapshots before registering a version here.
type Registry struct {
	mu       sync.RWMutex
	versions map[string]Version
	activeID string
}

func NewRegistry() *Registry {
	return &Registry{versions: make(map[string]Version)}
}

// AddPrepared registers a complete, already verified version. An ID cannot
// be reused, so an active or previously pinned version cannot change in place.
func (r *Registry) AddPrepared(version Version) error {
	if version.ID == "" || version.CatalogSnapshotID == "" || version.RelationshipSnapshotID == "" {
		return ErrInvalidVersion
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.versions[version.ID]; exists {
		return ErrDuplicateID
	}
	r.versions[version.ID] = version
	return nil
}

// Activate switches the whole version, using expectedActiveID to reject a
// publication based on an outdated view. The empty expected ID is used only
// for the first publication.
func (r *Registry) Activate(expectedActiveID, nextID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.activeID != expectedActiveID {
		return ErrActiveChanged
	}
	if _, exists := r.versions[nextID]; !exists {
		return ErrUnknownVersion
	}
	r.activeID = nextID
	return nil
}

// Pin reads the active version once. The returned value remains valid after
// another version becomes active, provided its backing snapshots are retained.
func (r *Registry) Pin() (Version, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	version, exists := r.versions[r.activeID]
	return version, exists
}
