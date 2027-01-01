package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ErrHarnessSessionConflict reports a session identity that does not match
// the dispatch or the issue it owns.
var ErrHarnessSessionConflict = errors.New("harness session does not match the active session")

// RecordHarnessSession records the harness-assigned identifier as soon as the
// agent announces it. A tend owns only its own dispatch. An issue dispatch
// owns both its dispatch and the current issue session.
func (s *Store) RecordHarnessSession(dispatchID int64, sessionID, harness, nativeID string) error {
	if sessionID == "" || harness == "" || nativeID == "" {
		return ErrHarnessSessionConflict
	}
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin record harness session: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	d, err := s.runningSessionDispatch(tx, dispatchID, sessionID)
	if err != nil {
		return err
	}
	if known := d.RunHarness(); known != "" && known != harness {
		return ErrHarnessSessionConflict
	}
	if d.HarnessSessionID != "" && d.HarnessSessionID != nativeID {
		return ErrHarnessSessionConflict
	}
	if d.Kind != KindTend {
		res, err := tx.Exec(`
			UPDATE issues
			SET session_started = 1, session_harness = ?, harness_session_id = ?,
			    updated_at = CASE
					WHEN session_started = 1 AND session_harness = ? AND harness_session_id = ?
					THEN updated_at ELSE ? END
			WHERE project_id = ? AND loop = ? AND repo = ? AND number = ? AND session_id = ?
			  AND (session_harness = '' OR session_harness = ?)
			  AND (harness_session_id = '' OR harness_session_id = ?)
			  AND (dispatch_harness = '' OR dispatch_harness = ?)`,
			harness, nativeID, harness, nativeID, time.Now().UTC(),
			s.projectID, d.Loop, d.Repo, d.Number, sessionID, harness, nativeID, harness)
		if err := checkSessionUpdate(res, err); err != nil {
			return fmt.Errorf("record issue harness session: %w", err)
		}
	}
	if _, err := tx.Exec(`UPDATE dispatches SET harness_session_id = ?
		WHERE id = ? AND project_id = ?`, nativeID, dispatchID, s.projectID); err != nil {
		return fmt.Errorf("record dispatch harness session: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit harness session: %w", err)
	}
	return nil
}

// InvalidateHarnessSession drops the current issue session after its owning
// dispatch confirms the native session is missing. The dispatch stays
// running so its runner can record the failure and schedule the usual retry.
func (s *Store) InvalidateHarnessSession(dispatchID int64, sessionID, nativeID string) error {
	if sessionID == "" || nativeID == "" {
		return ErrHarnessSessionConflict
	}
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin invalidate harness session: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	d, err := s.runningSessionDispatch(tx, dispatchID, sessionID)
	if err != nil {
		return err
	}
	// A rejected resume can exit before announcing its native identifier.
	if d.Kind == KindTend || (d.HarnessSessionID != "" && d.HarnessSessionID != nativeID) {
		return ErrHarnessSessionConflict
	}
	res, err := tx.Exec(`
		UPDATE issues
		SET session_id = '', session_started = 0, session_harness = '',
		    harness_session_id = '', updated_at = ?
		WHERE project_id = ? AND loop = ? AND repo = ? AND number = ?
		  AND session_id = ? AND harness_session_id = ?`,
		time.Now().UTC(), s.projectID, d.Loop, d.Repo, d.Number, sessionID, nativeID)
	if err := checkSessionUpdate(res, err); err != nil {
		return fmt.Errorf("invalidate issue harness session: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit invalidated harness session: %w", err)
	}
	return nil
}

// runningSessionDispatch checks ownership while the immediate transaction
// holds the write lock. A later dispatch can resume the same logical session,
// so matching the issue's session alone would allow a stale runner to write.
func (s *Store) runningSessionDispatch(tx *sql.Tx, id int64, sessionID string) (Dispatch, error) {
	var d Dispatch
	err := tx.QueryRow(`
		SELECT loop, repo, number, kind, session_id, harness_session_id, harness, effective_harness
		FROM dispatches AS active
		WHERE active.id = ? AND active.project_id = ? AND active.status = ?
		  AND NOT EXISTS (
		    SELECT 1 FROM dispatches AS newer
		    WHERE newer.project_id = active.project_id AND newer.loop = active.loop
		      AND newer.repo = active.repo AND newer.number = active.number AND newer.id > active.id
		      AND newer.kind <> ? AND (newer.kind = ?) = (active.kind = ?)
		  )`,
		id, s.projectID, StatusRunning, KindRebase, KindTend, KindTend,
	).Scan(&d.Loop, &d.Repo, &d.Number, &d.Kind, &d.SessionID, &d.HarnessSessionID, &d.Harness, &d.EffectiveHarness)
	if errors.Is(err, sql.ErrNoRows) {
		return Dispatch{}, ErrDispatchNotRunning
	}
	if err != nil {
		return Dispatch{}, fmt.Errorf("read running session dispatch: %w", err)
	}
	if d.SessionID != sessionID {
		return Dispatch{}, ErrHarnessSessionConflict
	}
	return d, nil
}

func checkSessionUpdate(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrHarnessSessionConflict
	}
	return nil
}
