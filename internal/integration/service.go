package integration

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	"approvalrouter/internal/catalogpg"
	"approvalrouter/internal/publication"
	"approvalrouter/internal/review"
)

type Service struct {
	Config      Config
	Store       Store
	Preparation publication.Service
	Review      review.Service
	Wake        chan struct{}
}

func (s *Service) Notify() {
	select {
	case s.Wake <- struct{}{}:
	default:
	}
}

// Run resumes persisted received/processing jobs after a process restart.
// A cancelled in-flight job stays pending; it is never reported as applied.
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		worked, err := s.step(ctx)
		if err != nil && ctx.Err() == nil {
			log.Printf("integration worker: %v", err)
		}
		if worked && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-s.Wake:
		case <-ticker.C:
		}
	}
}
func (s *Service) step(ctx context.Context) (bool, error) {
	workCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	conn, ok, err := s.Store.WorkerLock(workCtx)
	if err != nil || !ok {
		return false, err
	}
	defer releaseWorker(conn)
	op, err := s.Store.Next(workCtx)
	if p, ok := err.(*Problem); ok && p.Status == 404 {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	source, ok := s.Config.Source(op.SourceID)
	if !ok {
		err = problem(403, "FORBIDDEN", "Источник отключён")
	} else {
		for attempt := 0; attempt < 3; attempt++ {
			err = s.process(workCtx, source, op)
			if !errors.Is(err, catalogpg.ErrActiveChanged) && !errors.Is(err, catalogpg.ErrAuthorityChanged) && !errors.Is(err, catalogpg.ErrReviewChanged) {
				break
			}
		}
	}
	if ctx.Err() != nil {
		return true, ctx.Err()
	}
	if err != nil {
		failureCtx, failureCancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer failureCancel()
		if failureErr := s.Store.Fail(failureCtx, op.ID, asProblem(err)); failureErr != nil {
			return true, failureErr
		}
	}
	return true, nil
}
func (s *Service) process(ctx context.Context, source Source, op Operation) error {
	state, err := s.Store.State(ctx)
	if err != nil {
		return err
	}
	plan, err := Build(state, source, op.Request)
	if err != nil {
		return err
	}
	if s.Config.CatalogOnly && (!catalogOnlyGraph(state.Graph) || !catalogOnlyGraph(plan.Graph)) {
		return problem(409, "ROUTING_CONFIGURATION_PRESENT", "Режим начального каталога запрещён при наличии политик или схем")
	}
	encoded, err := json.Marshal(plan.Graph)
	if err != nil {
		return err
	}
	candidate, err := s.Preparation.Prepare(ctx, newID("integration_version_"), encoded)
	if err != nil {
		return err
	}
	result := Result{CatalogVersion: candidate.ID, Entities: plan.Results}
	if s.Config.CatalogOnly {
		// Preparation already verifies the complete OpenFGA projection. Warm and
		// verify once more immediately before the atomic pointer switch.
		if err = s.Review.VerifyPrepared(ctx, candidate); err != nil {
			return err
		}
		if s.Review.WarmVersion != nil {
			if err = s.Review.WarmVersion(ctx, candidate); err != nil {
				return err
			}
		}
		if err = s.Review.VerifyPrepared(ctx, candidate); err != nil {
			return err
		}
		result.CheckMode = "catalog_only"
		return s.Store.Catalog.ActivateIntegrationCatalogOnly(ctx, state.VersionID, candidate.ID, s.Store.SaveApplied(ctx, op, state, plan, result))
	}
	preview, err := s.Review.Preview(ctx, candidate.ID)
	if err != nil {
		return problem(409, "MANDATORY_CHECKS_FAILED", "Обязательные проверки не выполнены: "+err.Error())
	}
	if !preview.Passed {
		return problem(409, "MANDATORY_CHECKS_FAILED", "Обязательные проверочные заявки не прошли")
	}
	if preview.BaseActiveID != state.VersionID {
		return catalogpg.ErrActiveChanged
	}
	if err = s.Review.VerifyPrepared(ctx, candidate); err != nil {
		return err
	}
	suiteHash, err := s.Review.Suite.Hash()
	if err != nil {
		return err
	}
	now := time.Now()
	if s.Review.Now != nil {
		now = s.Review.Now()
	}
	result.CheckMode = "mandatory_suite"
	return s.Store.Catalog.ActivateIntegrationReviewed(ctx, preview.ID, preview.ResultSHA256, suiteHash, now.In(s.Review.BusinessZone).Format(time.DateOnly), s.Store.SaveApplied(ctx, op, state, plan, result))
}
func asProblem(err error) *Problem {
	var p *Problem
	if errors.As(err, &p) {
		return p
	}
	switch {
	case errors.Is(err, catalogpg.ErrActiveChanged), errors.Is(err, catalogpg.ErrReviewChanged), errors.Is(err, catalogpg.ErrAuthorityChanged):
		return problem(409, "CATALOG_CHANGED", "Каталог или полномочия изменились, перечитайте состояние")
	case errors.Is(err, context.DeadlineExceeded):
		return problem(503, "PROCESSING_TIMEOUT", "Не удалось завершить обработку за отведённое время")
	default:
		log.Printf("integration internal error: %v", err)
		return problem(503, "TEMPORARILY_UNAVAILABLE", "Временная ошибка обработки; состояние операции сохранено")
	}
}
