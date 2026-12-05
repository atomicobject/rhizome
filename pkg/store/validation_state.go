package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"strings"
	"time"
)

// SetBrokenLinksJSON stores the broken-links validation JSON on the latest
// ontology schema state row.
func (s *Store) SetBrokenLinksJSON(ctx context.Context, jsonStr string) error {
	ctx = indexingperf.WithOp(ctx, "intel.set_broken_links_json")
	return s.withValidationWriteTx(ctx, func(tx *sql.Tx) error {
		// ontology_schema_state may be empty in vaults with no ontology schema.
		// Seed a placeholder state row so cached validate data still has a home.
		var schemaHash, notesHash string
		row := tx.QueryRowContext(ctx, `
			SELECT schema_hash, notes_hash FROM ontology_schema_state ORDER BY loaded_at DESC LIMIT 1
		`)
		if err := row.Scan(&schemaHash, &notesHash); err != nil {
			if err != sql.ErrNoRows {
				return err
			}
			schemaHash = ""
			notesHash = ""
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO ontology_schema_state (schema_hash, notes_hash, loaded_at, ready, error_json, broken_links_json)
				VALUES (?, ?, ?, 0, '', ?)
			`, schemaHash, notesHash, time.Now().Unix(), jsonStr); err != nil {
				return err
			}
			return nil
		}
		_, err := tx.ExecContext(ctx, `
			UPDATE ontology_schema_state SET broken_links_json = ? WHERE schema_hash = ? AND notes_hash = ?
		`, jsonStr, schemaHash, notesHash)
		return err
	})
}

// ValidationGeneration reads only the validation run counter, without the
// result payload GetValidationState loads.
func (s *Store) ValidationGeneration(ctx context.Context) (int64, error) {
	var generation int64
	err := s.db.QueryRowContext(ctx, `SELECT generation FROM validation_state WHERE id = 1`).Scan(&generation)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return generation, err
}

// ValidationGenerations reads both the validation run counter and published
// generation in one row scan so cross-process PublishValidationSnapshot (which
// updates published_generation without incrementing generation) is witnessed
// alongside run starts and invalidations.
func (s *Store) ValidationGenerations(ctx context.Context) (runGen, publishedGen int64, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT generation, published_generation FROM validation_state WHERE id = 1`).Scan(&runGen, &publishedGen)
	if err == sql.ErrNoRows {
		return 0, 0, nil
	}
	return runGen, publishedGen, err
}

// ValidationStateRevision reads all observable validation_state lifecycle
// fields in one primary-key scan so cross-process transitions (including
// SetValidationError and SetValidationResult, which update status/error/result
// without incrementing generation) produce a distinct persisted revision.
func (s *Store) ValidationStateRevision(ctx context.Context) (string, error) {
	var (
		runGen, publishedGen, finishedAt int64
		status, errText, resultJSON      string
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT generation, published_generation, COALESCE(status, ''), COALESCE(finished_at, 0),
			COALESCE(error, ''), COALESCE(result_json, '')
		FROM validation_state
		WHERE id = 1
	`).Scan(&runGen, &publishedGen, &status, &finishedAt, &errText, &resultJSON)
	if err == sql.ErrNoRows {
		return "0-0-never_ran-0", nil
	}
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(errText + "\x00" + resultJSON))
	return fmt.Sprintf("%d-%d-%s-%d-%x", runGen, publishedGen, status, finishedAt, sum[:8]), nil
}

func (s *Store) GetValidationState(ctx context.Context) (ValidationState, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT status, result_json, error, generation, published_generation,
			COALESCE(started_at, 0), COALESCE(finished_at, 0), duration_ms
		FROM validation_state
		WHERE id = 1
	`)
	var state ValidationState
	if err := row.Scan(&state.Status, &state.ResultJSON, &state.Error, &state.Generation, &state.PublishedGeneration, &state.StartedAt, &state.FinishedAt, &state.DurationMs); err != nil {
		if err == sql.ErrNoRows {
			return ValidationState{Status: ValidationStatusNeverRan}, nil
		}
		return ValidationState{}, err
	}
	if strings.TrimSpace(state.Status) == "" {
		state.Status = ValidationStatusNeverRan
	}
	return state, nil
}

func (s *Store) SetValidationRunning(ctx context.Context) (int64, error) {
	ctx = indexingperf.WithOp(ctx, "intel.validation_running")
	now := time.Now().Unix()
	var generation int64
	err := s.withValidationWriteTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO validation_state (id, status, generation, started_at, duration_ms)
			VALUES (1, ?, 0, ?, 0)
			ON CONFLICT(id) DO NOTHING
		`, ValidationStatusNeverRan, now); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE validation_state
			SET status = ?, result_json = '', error = '', generation = generation + 1,
				started_at = ?, finished_at = NULL, duration_ms = 0
			WHERE id = 1
		`, ValidationStatusRunning, now); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `SELECT generation FROM validation_state WHERE id = 1`).Scan(&generation)
	})
	return generation, err
}

func (s *Store) SetValidationResult(ctx context.Context, generation int64, jsonStr string, durationMs int64) (bool, error) {
	ctx = indexingperf.WithOp(ctx, "intel.validation_result")
	return s.setValidationFinished(ctx, generation, ValidationStatusOK, jsonStr, "", durationMs)
}

func (s *Store) SetValidationError(ctx context.Context, generation int64, message string, durationMs int64) (bool, error) {
	ctx = indexingperf.WithOp(ctx, "intel.validation_error")
	return s.setValidationFinished(ctx, generation, ValidationStatusError, "", message, durationMs)
}

func (s *Store) setValidationFinished(ctx context.Context, generation int64, status, resultJSON, errorMessage string, durationMs int64) (bool, error) {
	if durationMs < 0 {
		durationMs = 0
	}
	now := time.Now().Unix()
	var updated bool
	err := s.withValidationWriteTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `
			UPDATE validation_state
			SET status = ?, result_json = ?, error = ?, finished_at = ?, duration_ms = ?
			WHERE id = 1 AND generation = ?
		`, status, resultJSON, errorMessage, now, durationMs, generation)
		if err != nil {
			return err
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return err
		}
		updated = affected > 0
		return nil
	})
	return updated, err
}
