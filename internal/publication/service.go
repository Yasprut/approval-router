// Package publication coordinates the catalog and its isolated OpenFGA
// projection. Domain projection and route validation are supplied by callers.
package publication

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"approvalrouter/internal/catalog"
	"approvalrouter/internal/catalogpg"
	"approvalrouter/internal/rebac/openfga"
)

var (
	ErrProjectorRequired = errors.New("catalog projection builder is required")
	ErrValidatorRequired = errors.New("draft route validator is required")
)

// Projector derives the OpenFGA view from the exact snapshot bytes that are
// persisted in PostgreSQL. The caller cannot supply an unrelated digest.
type Projector func(snapshot []byte) (openfga.Projection, error)

// Validator runs route checks against a prepared candidate without changing
// the active pointer. An error prevents publication.
type Validator func(ctx context.Context, candidate catalogpg.Version) error

type Service struct {
	Catalog   *catalogpg.Store
	OpenFGA   openfga.Client
	Projector Projector
	Validator Validator
}

// GraphProjector derives the relationship view from typed catalog data,
// including the explicit replacement links.
func GraphProjector(snapshot []byte) (openfga.Projection, error) {
	graph, err := catalog.ParseGraph(snapshot)
	if err != nil {
		return openfga.Projection{}, err
	}
	hash := sha256.Sum256(snapshot)
	return openfga.BuildGraphProjection("catalog-"+hex.EncodeToString(hash[:8]), graph)
}

// PrepareDraft freezes the exact graph bytes at the supplied revision.
// Later draft edits cannot alter the prepared version. Publishing
// still requires the separate route validator and explicit Publish call.
func (service Service) PrepareDraft(ctx context.Context, versionID, draftID string, expectedRevision int64) (catalogpg.Version, error) {
	if service.Catalog == nil {
		return catalogpg.Version{}, errors.New("catalog store is required")
	}
	draft, err := service.Catalog.ReadDraft(ctx, draftID)
	if err != nil {
		return catalogpg.Version{}, err
	}
	if draft.Revision != expectedRevision {
		return catalogpg.Version{}, catalogpg.ErrDraftChanged
	}
	return service.prepare(ctx,versionID,draft.GraphJSON,&catalogpg.PreparedSource{DraftID:draftID,DraftRevision:expectedRevision})
}

func (service Service) Prepare(ctx context.Context, id string, snapshot []byte) (version catalogpg.Version, err error) {
	return service.prepare(ctx,id,snapshot,nil)
}

func (service Service) prepare(ctx context.Context, id string, snapshot []byte, source *catalogpg.PreparedSource) (version catalogpg.Version, err error) {
	defer func() {
		if err != nil && service.Catalog != nil && id != "" {
			recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if recordErr := service.Catalog.RecordPreparationFailure(recordCtx, id, err); recordErr != nil {
				err = errors.Join(err, fmt.Errorf("record preparation failure: %w", recordErr))
			}
		}
	}()
	if service.Projector == nil {
		return catalogpg.Version{}, ErrProjectorRequired
	}
	var canonical bytes.Buffer
	if err := json.Compact(&canonical, snapshot); err != nil {
		return catalogpg.Version{}, fmt.Errorf("compact catalog snapshot: %w", err)
	}
	projection, err := service.Projector(canonical.Bytes())
	if err != nil {
		return catalogpg.Version{}, fmt.Errorf("derive relationships from catalog: %w", err)
	}
	hash, count, err := openfga.DigestTuples(projection.Tuples)
	if err != nil {
		return catalogpg.Version{}, err
	}
	modelHash, err := openfga.DigestModel(projection.Model)
	if err != nil {
		return catalogpg.Version{}, err
	}
	if err := service.Catalog.Freeze(ctx, catalogpg.FrozenSnapshot{
		ID: id, JSON: canonical.Bytes(), ExpectedProjectionSHA256: hash,
		ExpectedModelSHA256: modelHash, ExpectedRelationshipCount: count,
		Source:source,
	}); err != nil {
		return catalogpg.Version{}, err
	}
	prepared, err := service.OpenFGA.Prepare(ctx, projection)
	if err != nil {
		return catalogpg.Version{}, fmt.Errorf("prepare OpenFGA projection: %w", err)
	}
	if err := service.Catalog.MarkPrepared(ctx, id, prepared.StoreID, prepared.ModelID, service.OpenFGA); err != nil {
		return catalogpg.Version{}, err
	}
	return service.Catalog.Prepared(ctx, id)
}

// Publish validates the prepared version, then changes only the PostgreSQL
// pointer with compare-and-swap. Concurrent publications cannot both win.
func (service Service) Publish(ctx context.Context, expectedActiveID, nextID string) error {
	if service.Validator == nil {
		return ErrValidatorRequired
	}
	candidate, err := service.Catalog.Prepared(ctx, nextID)
	if err != nil {
		return err
	}
	if err := service.Validator(ctx, candidate); err != nil {
		return fmt.Errorf("validate draft routes: %w", err)
	}
	return service.Catalog.Activate(ctx, expectedActiveID, nextID)
}
