package route

import (
	"context"
	"time"

	"approvalrouter/internal/availability"
	"approvalrouter/internal/catalogpg"
)

type CatalogSource interface {
	Pin(context.Context) (catalogpg.Version, error)
}
type AvailabilitySource interface {
	Pin(context.Context) (availability.Snapshot, error)
}

// Service pins both mutable sources once, then runs exactly the same domain
// calculation that preview and publication checks can call with prepared data.
type Service struct {
	Catalog      CatalogSource
	Availability AvailabilitySource
	Calculator   Calculator
	BusinessZone *time.Location
	Now          func() time.Time
}

func (s Service) Calculate(ctx context.Context, request Request) (Result, error) {
	if s.Catalog == nil || s.Availability == nil || s.BusinessZone == nil {
		return Result{}, ErrInvalidRequest
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	at := now()
	// Catalog adapters without an immutable boundary (including raw fixtures)
	// continue using the validating Version path.
	if source, ok := s.Catalog.(interface {
		PinSnapshot(context.Context) (catalogpg.Snapshot, error)
	}); ok {
		snapshot, err := source.PinSnapshot(ctx)
		if err != nil {
			return Result{}, err
		}
		absences, err := s.Availability.Pin(ctx)
		if err != nil {
			return Result{}, err
		}
		return s.Calculator.CalculateSnapshot(ctx, snapshot, absences, request, at, s.BusinessZone)
	}
	version, err := s.Catalog.Pin(ctx)
	if err != nil {
		return Result{}, err
	}
	absences, err := s.Availability.Pin(ctx)
	if err != nil {
		return Result{}, err
	}
	return s.Calculator.CalculatePinned(ctx, version, absences, request, at, s.BusinessZone)
}
