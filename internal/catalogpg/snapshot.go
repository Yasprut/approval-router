package catalogpg

import (
	"bytes"
	"context"
)

// Snapshot is an immutable handle minted only by Store.PinSnapshot after
// verifying database bytes. A zero handle is invalid. Metadata and exported
// Version values are copies; callers cannot alter the retained bytes or identity.
type Snapshot struct{ version *Version }

func (s Snapshot) Metadata() Version {
	if s.version == nil {
		return Version{}
	}
	metadata := *s.version
	metadata.SnapshotJSON = nil
	return metadata
}

func (s Snapshot) Version() Version {
	v := s.Metadata()
	if s.version != nil {
		v.SnapshotJSON = bytes.Clone(s.version.SnapshotJSON)
	}
	return v
}

func (s Snapshot) Size() int {
	if s.version == nil {
		return 0
	}
	return len(s.version.SnapshotJSON)
}

// PreparedSnapshot verifies a named immutable candidate once for an
// administrative batch, then provides the same trusted boundary as PinSnapshot.
func (s *Store) PreparedSnapshot(ctx context.Context, id string) (Snapshot, error) {
	version, err := s.Prepared(ctx, id)
	if err != nil {
		return Snapshot{}, err
	}
	return Snapshot{version: &version}, nil
}
