package integration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"approvalrouter/internal/catalog"
	"approvalrouter/internal/catalogpg"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Store struct {
	Pool    *pgxpool.Pool
	Catalog *catalogpg.Store
}

// Graph, registry and authority are read by one SQL statement, hence from one
// MVCC snapshot. An ETag cannot accidentally combine two publications.
func (s Store) State(ctx context.Context) (State, error) {
	return readState(s.Pool.QueryRow(ctx, stateQuery))
}

const stateQuery = `SELECT COALESCE(v.id,''),v.snapshot_json,
 COALESCE((SELECT jsonb_agg(to_jsonb(e) ORDER BY kind,id) FROM integration_entities e),'[]'),
 r.revision,r.config_json FROM active_catalog_version a
 LEFT JOIN catalog_versions v ON v.id=a.version_id
 CROSS JOIN cabinet_responsibility r WHERE a.singleton=true AND r.singleton=true`

func readState(row pgx.Row) (State, error) {
	var state State
	var graph, entities, authority []byte
	err := row.Scan(&state.VersionID, &graph, &entities, &state.Authority.Revision, &authority)
	if err != nil {
		return state, err
	}
	if graph == nil {
		graph = []byte(catalogpg.EmptyBranchGraph)
	}
	if err = json.Unmarshal(graph, &state.Graph); err != nil {
		return state, err
	}
	if state.VersionID == "" {
		state.Graph.PolicySemanticsVersion = catalog.AssignedLayoutPolicySemanticsVersion
	}
	if err = json.Unmarshal(entities, &state.Entities); err != nil {
		return state, err
	}
	err = json.Unmarshal(authority, &state.Authority.Config)
	return state, err
}

const operationColumns = `id,source_id,status,status_revision,created_at,updated_at,result_json,error_json,request_json`

func scanOperation(row pgx.Row) (Operation, error) {
	var op Operation
	var result, failure, request []byte
	err := row.Scan(&op.ID, &op.SourceID, &op.Status, &op.StatusRevision, &op.CreatedAt, &op.UpdatedAt, &result, &failure, &request)
	if errors.Is(err, pgx.ErrNoRows) {
		return op, problem(404, "NOT_FOUND", "Операция не найдена")
	}
	if err != nil {
		return op, err
	}
	if result != nil {
		if err = json.Unmarshal(result, &op.Result); err != nil {
			return op, err
		}
	}
	if failure != nil {
		if err = json.Unmarshal(failure, &op.Error); err != nil {
			return op, err
		}
	}
	err = json.Unmarshal(request, &op.Request)
	return op, err
}
func (s Store) Operation(ctx context.Context, source, id string) (Operation, error) {
	return scanOperation(s.Pool.QueryRow(ctx, `SELECT `+operationColumns+` FROM integration_operations WHERE source_id=$1 AND id=$2`, source, id))
}

func (s Store) Accept(ctx context.Context, source Source, path, key string, batch Batch) (Operation, bool, error) {
	encoded, err := json.Marshal(batch)
	if err != nil {
		return Operation{}, false, err
	}
	// Normalize data object keys as well as envelope keys; whitespace is irrelevant.
	var semantic any
	if err = json.Unmarshal(encoded, &semantic); err != nil {
		return Operation{}, false, err
	}
	encoded, _ = json.Marshal(semantic)
	digest := sha256.Sum256(encoded)
	hash := hex.EncodeToString(digest[:])
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return Operation{}, false, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema()),19761120)`); err != nil {
		return Operation{}, false, err
	}
	var previousID, previousHash string
	err = tx.QueryRow(ctx, `SELECT id,request_sha256 FROM integration_operations WHERE source_id=$1 AND request_path=$2 AND idempotency_key=$3`, source.ID, path, key).Scan(&previousID, &previousHash)
	if err == nil {
		if previousHash != hash {
			return Operation{}, false, problem(409, "IDEMPOTENCY_CONFLICT", "Ключ уже использован с другим запросом")
		}
		if err = tx.Commit(ctx); err != nil {
			return Operation{}, false, err
		}
		op, err := s.Operation(ctx, source.ID, previousID)
		return op, true, err
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Operation{}, false, err
	}
	var count int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM integration_operations WHERE status IN ('received','processing')`).Scan(&count); err != nil {
		return Operation{}, false, err
	}
	if count >= 1000 {
		return Operation{}, false, problem(429, "RATE_LIMITED", "Очередь заполнена, повторите запрос позже")
	}
	state, err := readState(tx.QueryRow(ctx, stateQuery))
	if err != nil {
		return Operation{}, false, err
	}
	if _, err = Build(state, source, batch); err != nil {
		return Operation{}, false, err
	}
	id := newID("op_")
	_, err = tx.Exec(ctx, `INSERT INTO integration_operations(id,source_id,request_path,idempotency_key,request_sha256,request_json) VALUES($1,$2,$3,$4,$5,$6)`, id, source.ID, path, key, hash, encoded)
	if err != nil {
		return Operation{}, false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Operation{}, false, err
	}
	op, err := s.Operation(ctx, source.ID, id)
	return op, false, err
}

// A session advisory lock elects one worker across routerd instances. No SQL
// transaction or active-version row lock is held while contacting OpenFGA.
func (s Store) WorkerLock(ctx context.Context) (*pgxpool.Conn, bool, error) {
	conn, err := s.Pool.Acquire(ctx)
	if err != nil {
		return nil, false, err
	}
	var ok bool
	if err = conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtext(current_schema()),19761119)`).Scan(&ok); err != nil || !ok {
		conn.Release()
		return nil, false, err
	}
	return conn, true, nil
}
func releaseWorker(conn *pgxpool.Conn) {
	// Closing the dedicated connection also releases the lock if shutdown cancelled SQL.
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_unlock(hashtext(current_schema()),19761119)`); err != nil {
		_ = conn.Conn().Close(ctx)
	}
	conn.Release()
}
func (s Store) Next(ctx context.Context) (Operation, error) {
	return scanOperation(s.Pool.QueryRow(ctx, `UPDATE integration_operations SET
 status='processing',status_revision=CASE WHEN status='received' THEN status_revision+1 ELSE status_revision END,updated_at=now()
 WHERE id=(SELECT id FROM integration_operations WHERE status IN ('received','processing') ORDER BY created_at,id LIMIT 1)
 RETURNING `+operationColumns))
}

// This callback runs inside the same transaction as the active pointer switch.
// A crash cannot leave an applied graph with a pending operation or missing IDs.
func (s Store) SaveApplied(ctx context.Context, op Operation, state State, plan Plan, result Result) func(pgx.Tx) error {
	return func(tx pgx.Tx) error {
		var status, source string
		if err := tx.QueryRow(ctx, `SELECT status,source_id FROM integration_operations WHERE id=$1 FOR UPDATE`, op.ID).Scan(&status, &source); err != nil {
			return err
		}
		if status != "processing" || source != op.SourceID {
			return problem(409, "OPERATION_CHANGED", "Операция уже обработана")
		}
		var revision int64
		if err := tx.QueryRow(ctx, `SELECT revision FROM cabinet_responsibility WHERE singleton=true FOR SHARE`).Scan(&revision); err != nil {
			return err
		}
		if revision != state.Authority.Revision {
			return catalogpg.ErrAuthorityChanged
		}
		for _, e := range plan.Creates {
			if _, err := tx.Exec(ctx, `INSERT INTO integration_entities(kind,id,source_id,external_id) VALUES($1,$2,$3,$4)`, e.Kind, e.ID, e.SourceID, e.ExternalID); err != nil {
				return err
			}
		}
		encoded, err := json.Marshal(result)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE integration_operations SET status='applied',status_revision=status_revision+1,result_json=$2,error_json=NULL,updated_at=now() WHERE id=$1`, op.ID, encoded)
		return err
	}
}
func (s Store) Fail(ctx context.Context, id string, p *Problem) error {
	encoded, err := json.Marshal(p)
	if err != nil {
		return err
	}
	_, err = s.Pool.Exec(ctx, `UPDATE integration_operations SET status='failed',status_revision=status_revision+1,error_json=$2,updated_at=now() WHERE id=$1 AND status IN ('received','processing')`, id, encoded)
	return err
}
