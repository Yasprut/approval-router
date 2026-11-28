package catalogpg

import (
	"approvalrouter/internal/responsibility"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

var (
	ErrInvalidReview   = errors.New("invalid route review")
	ErrUnknownReview   = errors.New("route review does not exist")
	ErrReviewNotPassed = errors.New("mandatory route checks did not pass")
	ErrReviewChanged   = errors.New("route review is stale or differs from approved result")
	ErrReviewPublished = errors.New("route review was already published")
)

type Review struct {
	ID                      string
	CandidateVersionID      string
	CandidateSnapshotSHA256 string
	BaseActiveID            string
	SuiteSHA256             string
	AvailabilityRevision    uint64
	AvailabilityDate        string
	EvaluatedAt             time.Time
	ResultJSON              []byte
	ResultSHA256            string
	Passed                  bool
	PublishedAt             *time.Time
}

type ReviewSummary struct {
	ID                 string     `json:"id"`
	CandidateVersionID string     `json:"candidate_version_id"`
	Passed             bool       `json:"passed"`
	PublishedAt        *time.Time `json:"published_at,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
}

func (s *Store) ListReviews(ctx context.Context) ([]ReviewSummary, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,candidate_version_id,passed,published_at,created_at FROM route_reviews ORDER BY created_at DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []ReviewSummary{}
	for rows.Next() {
		var item ReviewSummary
		if err := rows.Scan(&item.ID, &item.CandidateVersionID, &item.Passed, &item.PublishedAt, &item.CreatedAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) SaveReview(ctx context.Context, review Review) error {
	if review.ID == "" || review.CandidateVersionID == "" || !json.Valid(review.ResultJSON) || !validSHA256(review.CandidateSnapshotSHA256) ||
		!validSHA256(review.SuiteSHA256) || !validSHA256(review.ResultSHA256) || review.EvaluatedAt.IsZero() ||
		review.AvailabilityRevision > uint64(^uint64(0)>>1) {
		return ErrInvalidReview
	}
	if date, err := time.Parse(time.DateOnly, review.AvailabilityDate); err != nil || date.Format(time.DateOnly) != review.AvailabilityDate {
		return ErrInvalidReview
	}
	hash := sha256.Sum256(review.ResultJSON)
	if hex.EncodeToString(hash[:]) != review.ResultSHA256 {
		return ErrInvalidReview
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO route_reviews
		(id,candidate_version_id,candidate_snapshot_sha256,base_active_id,suite_sha256,
		 availability_revision,availability_date,evaluated_at,result_json,result_sha256,passed)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		review.ID, review.CandidateVersionID, review.CandidateSnapshotSHA256, review.BaseActiveID, review.SuiteSHA256,
		int64(review.AvailabilityRevision), review.AvailabilityDate, review.EvaluatedAt, review.ResultJSON, review.ResultSHA256, review.Passed)
	if uniqueViolation(err) {
		return ErrInvalidReview
	}
	return err
}

func (s *Store) ReadReview(ctx context.Context, id string) (Review, error) {
	var review Review
	var revision int64
	var published *time.Time
	err := s.pool.QueryRow(ctx, `SELECT id,candidate_version_id,candidate_snapshot_sha256,base_active_id,
		suite_sha256,availability_revision,to_char(availability_date,'YYYY-MM-DD'),evaluated_at,
		result_json,result_sha256,passed,published_at FROM route_reviews WHERE id=$1`, id).Scan(
		&review.ID, &review.CandidateVersionID, &review.CandidateSnapshotSHA256, &review.BaseActiveID,
		&review.SuiteSHA256, &revision, &review.AvailabilityDate, &review.EvaluatedAt,
		&review.ResultJSON, &review.ResultSHA256, &review.Passed, &published)
	if errors.Is(err, pgx.ErrNoRows) {
		return Review{}, ErrUnknownReview
	}
	if err != nil {
		return Review{}, err
	}
	review.AvailabilityRevision = uint64(revision)
	review.PublishedAt = published
	return review, nil
}

// ActivateReviewed checks the preview, active pointer, and availability
// revision under PostgreSQL row locks before switching the pointer.
func (s *Store) ActivateReviewed(ctx context.Context, reviewID, approvedResultSHA256, currentSuiteSHA256, currentDate string) error {
	return s.activateReviewed(ctx, reviewID, approvedResultSHA256, currentSuiteSHA256, currentDate, nil, nil)
}

func (s *Store) ActivateReviewedPullRequest(ctx context.Context, reviewID, approvedResultSHA256, currentSuiteSHA256, currentDate string, approval PullRequestApproval) error {
	if approval.ID == "" || approval.Revision < 1 || approval.ActorID == "" {
		return ErrInvalidPullRequest
	}
	return s.activateReviewed(ctx, reviewID, approvedResultSHA256, currentSuiteSHA256, currentDate, &approval, nil)
}

// ActivateIntegrationReviewed keeps the mandatory review gate and atomically
// commits the machine operation alongside the catalog pointer. Human PR approval
// is deliberately not part of this separately authorized integration path.
func (s *Store) ActivateIntegrationReviewed(ctx context.Context, reviewID, resultHash, suiteHash, date string, saveOperation func(pgx.Tx) error) error {
	if saveOperation == nil {
		return ErrInvalidReview
	}
	return s.activateReviewed(ctx, reviewID, resultHash, suiteHash, date, nil, saveOperation)
}

func (s *Store) activateReviewed(ctx context.Context, reviewID, approvedResultSHA256, currentSuiteSHA256, currentDate string, approval *PullRequestApproval, saveOperation func(pgx.Tx) error) error {
	if reviewID == "" || !validSHA256(approvedResultSHA256) || !validSHA256(currentSuiteSHA256) || currentDate == "" {
		return ErrInvalidReview
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var activeID string
	if err := tx.QueryRow(ctx, `SELECT COALESCE(version_id,'') FROM active_catalog_version WHERE singleton=true FOR UPDATE`).Scan(&activeID); err != nil {
		return err
	}
	var availabilityRevision int64
	if err := tx.QueryRow(ctx, `SELECT revision FROM availability_revision WHERE singleton=true FOR UPDATE`).Scan(&availabilityRevision); err != nil {
		return err
	}
	var candidateID, candidateHash, baseID, suiteHash, reviewDate, resultHash string
	var resultJSON []byte
	var expectedRevision int64
	var passed bool
	var published *time.Time
	err = tx.QueryRow(ctx, `SELECT candidate_version_id,candidate_snapshot_sha256,base_active_id,suite_sha256,
		availability_revision,to_char(availability_date,'YYYY-MM-DD'),result_json,result_sha256,passed,published_at
		FROM route_reviews WHERE id=$1 FOR UPDATE`, reviewID).Scan(
		&candidateID, &candidateHash, &baseID, &suiteHash, &expectedRevision, &reviewDate, &resultJSON, &resultHash, &passed, &published)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrUnknownReview
	}
	if err != nil {
		return err
	}
	if published != nil {
		return ErrReviewPublished
	}
	if !passed {
		return ErrReviewNotPassed
	}
	hash := sha256.Sum256(resultJSON)
	if activeID != baseID || availabilityRevision != expectedRevision || reviewDate != currentDate ||
		suiteHash != currentSuiteSHA256 || resultHash != approvedResultSHA256 || hex.EncodeToString(hash[:]) != resultHash {
		return ErrReviewChanged
	}
	var state, actualHash string
	var hasModelDigest bool
	err = tx.QueryRow(ctx, `SELECT state,snapshot_sha256,expected_model_sha256 IS NOT NULL
		FROM catalog_versions WHERE id=$1`, candidateID).Scan(&state, &actualHash, &hasModelDigest)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrUnknownVersion
	}
	if err != nil {
		return err
	}
	if state != "prepared" || !hasModelDigest {
		return ErrVersionNotPrepared
	}
	if actualHash != candidateHash {
		return ErrReviewChanged
	}
	if err := checkSnapshotSource(ctx, tx, candidateID); err != nil {
		return err
	}
	if approval != nil {
		proposal, err := openPR(ctx, tx, approval.ID, approval.Revision)
		if err != nil {
			return err
		}
		var graph []byte
		if err := tx.QueryRow(ctx, `SELECT snapshot_json FROM catalog_versions WHERE id=$1`, candidateID).Scan(&graph); err != nil {
			return err
		}
		if proposal.ReviewID != reviewID || proposal.CandidateVersionID != candidateID || proposal.BaseVersionID != activeID || string(proposal.GraphJSON) != string(graph) {
			return ErrPullRequestChanged
		}
		// Hold the authority row through publication: a concurrent revocation
		// cannot race the final gate. Recompute affected areas from exact graphs.
		var authorityRevision int64
		var authorityJSON []byte
		if err := tx.QueryRow(ctx, `SELECT revision,config_json FROM cabinet_responsibility WHERE singleton=true FOR SHARE`).Scan(&authorityRevision, &authorityJSON); err != nil {
			return err
		}
		var config responsibility.Config
		if err := json.Unmarshal(authorityJSON, &config); err != nil {
			return err
		}
		if config.Enabled {
			if authorityRevision != approval.AuthorityRevision {
				return ErrAuthorityChanged
			}
			if proposal.AuthorID == approval.ActorID {
				return responsibility.ErrDenied
			}
			before, e := responsibility.Parse(proposal.BaseGraphJSON)
			if e != nil {
				return e
			}
			after, e := responsibility.Parse(proposal.GraphJSON)
			if e != nil {
				return e
			}
			areas := config.Affected(before, after)
			canPublish := false
			for _, area := range areas {
				canPublish = canPublish || config.Can(approval.ActorID, area, "publish")
				rows, e := tx.Query(ctx, `SELECT actor_id FROM cabinet_area_approvals WHERE pr_id=$1 AND pr_revision=$2 AND candidate_id=$3 AND authority_revision=$4 AND area_id=$5`, proposal.ID, proposal.Revision, candidateID, authorityRevision, area)
				if e != nil {
					return e
				}
				approved := false
				for rows.Next() {
					var reviewer string
					if e = rows.Scan(&reviewer); e != nil {
						rows.Close()
						return e
					}
					approved = approved || (reviewer != proposal.AuthorID && config.Can(reviewer, area, "review"))
				}
				e = rows.Err()
				rows.Close()
				if e != nil {
					return e
				}
				if !approved {
					return responsibility.ErrDenied
				}
			}
			if !canPublish {
				return responsibility.ErrDenied
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE catalog_pull_requests SET status='published',published_by=$2,published_at=now(),revision=revision+1,updated_at=now() WHERE id=$1`, approval.ID, approval.ActorID); err != nil {
			return err
		}
		message := "Принято и опубликовано для новых расчётов."
		if approval.CommonChangesAcknowledged {
			message += " Подтверждено рассмотрение общих требований, исключений и их охвата."
		}
		if err := prEvent(ctx, tx, approval.ID, approval.ActorID, "published", message); err != nil {
			return err
		}
	}
	if saveOperation != nil {
		if err := saveOperation(tx); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE active_catalog_version SET version_id=$1 WHERE singleton=true`, candidateID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE route_reviews SET published_at=now() WHERE id=$1`, reviewID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) RecordPreparationFailure(ctx context.Context, versionID string, cause error) error {
	if versionID == "" || cause == nil {
		return fmt.Errorf("record preparation failure: invalid version or cause")
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO preparation_failures (version_id,message) VALUES ($1,$2)`, versionID, cause.Error())
	return err
}
