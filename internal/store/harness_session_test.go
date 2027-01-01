package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

const (
	sessionTestLoop  = "execution"
	sessionTestRepo  = "o/r"
	sessionTestIssue = 7
)

func beginHarnessDispatch(t *testing.T, s *Store, kind, sessionID string, retry bool) int64 {
	t.Helper()
	id, err := s.CreateDispatch(Dispatch{
		Loop: sessionTestLoop, Repo: sessionTestRepo, Number: sessionTestIssue,
		Kind: kind, SessionID: sessionID, EffectiveHarness: "codex",
	})
	if err != nil {
		t.Fatal(err)
	}
	if kind != KindTend {
		if err := s.BeginDispatch(sessionTestLoop, sessionTestRepo, sessionTestIssue,
			sessionID, "codex", "", retry, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func readHarnessIssue(t *testing.T, s *Store) IssueState {
	t.Helper()
	st, err := s.IssueState(sessionTestLoop, sessionTestRepo, sessionTestIssue)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func requireDispatchSession(t *testing.T, s *Store, id int64, logicalID, nativeID string) {
	t.Helper()
	d, err := s.GetDispatch(id)
	if err != nil {
		t.Fatal(err)
	}
	if d.SessionID != logicalID || d.HarnessSessionID != nativeID {
		t.Fatalf("dispatch %d session = (%q, %q), want (%q, %q)", id,
			d.SessionID, d.HarnessSessionID, logicalID, nativeID)
	}
}

func TestHarnessSessionLifecycle(t *testing.T) {
	s := openTemp(t)
	start := beginHarnessDispatch(t, s, KindStart, "logical", false)
	if err := s.RecordHarnessSession(start, "logical", "codex", "thread"); err != nil {
		t.Fatal(err)
	}
	requireDispatchSession(t, s, start, "logical", "thread")
	dispatch, err := s.GetDispatch(start)
	if err != nil {
		t.Fatal(err)
	}
	if dispatch.EffectiveHarness != "codex" || dispatch.RunHarness() != "codex" || dispatch.Harness != "" {
		t.Fatalf("dispatch did not keep the resolved harness: %+v", dispatch)
	}
	first := readHarnessIssue(t, s)
	if first.SessionID != "logical" || !first.SessionStarted ||
		first.SessionHarness != "codex" || first.HarnessSessionID != "thread" {
		t.Fatalf("recorded issue session = %+v", first)
	}
	if err := s.RecordHarnessSession(start, "logical", "codex", "thread"); err != nil {
		t.Fatalf("record repeated thread: %v", err)
	}
	if got := readHarnessIssue(t, s); got != first {
		t.Fatalf("repeated thread changed issue: %+v, want %+v", got, first)
	}
	if err := s.FinishDispatch(start, DispatchResult{Status: StatusFailed}); err != nil {
		t.Fatal(err)
	}

	resume := beginHarnessDispatch(t, s, KindResume, "logical", true)
	st := readHarnessIssue(t, s)
	if !st.SessionStarted || st.SessionHarness != "codex" || st.HarnessSessionID != "thread" {
		t.Fatalf("resume lost issue session: %+v", st)
	}
	retryAfter := time.Now().UTC().Truncate(time.Second)
	if err := s.MarkNeedsRetry(sessionTestLoop, sessionTestRepo, sessionTestIssue,
		retryAfter, []time.Duration{time.Minute}); err != nil {
		t.Fatal(err)
	}
	before := readHarnessIssue(t, s)

	// This resume failed before it announced a thread of its own.
	if err := s.InvalidateHarnessSession(resume, "logical", "thread"); err != nil {
		t.Fatal(err)
	}
	got := readHarnessIssue(t, s)
	if got.SessionID != "" || got.HarnessSessionID != "" || got.SessionStarted || got.SessionHarness != "" {
		t.Fatalf("missing session still active: %+v", got)
	}
	if !got.NeedsRetry || got.RetryCount != before.RetryCount || !got.RetryAfter.Equal(before.RetryAfter) {
		t.Fatalf("invalidation changed retry state: %+v, want %+v", got, before)
	}
	requireDispatchSession(t, s, start, "logical", "thread")
	requireDispatchSession(t, s, resume, "logical", "")
	if err := s.FinishDispatch(resume, DispatchResult{Status: StatusFailed}); err != nil {
		t.Fatal(err)
	}
	next := beginHarnessDispatch(t, s, KindStart, "replacement", true)
	if err := s.RecordHarnessSession(next, "replacement", "codex", "replacement-thread"); err != nil {
		t.Fatal(err)
	}
	requireDispatchSession(t, s, next, "replacement", "replacement-thread")
}

func TestHarnessSessionOwnership(t *testing.T) {
	s := openTemp(t)
	old := beginHarnessDispatch(t, s, KindStart, "logical", false)
	if err := s.RecordHarnessSession(old, "logical", "codex", "thread"); err != nil {
		t.Fatal(err)
	}
	current := beginHarnessDispatch(t, s, KindResume, "logical", true)
	foreign := &Store{db: s.db, projectID: "foreign-project"}
	for _, tc := range []struct {
		name string
		err  error
		want error
	}{
		{"stale recording", s.RecordHarnessSession(old, "logical", "codex", "thread"), ErrDispatchNotRunning},
		{"stale invalidation", s.InvalidateHarnessSession(old, "logical", "thread"), ErrDispatchNotRunning},
		{"foreign recording", foreign.RecordHarnessSession(current, "logical", "codex", "thread"), ErrDispatchNotRunning},
		{"foreign invalidation", foreign.InvalidateHarnessSession(current, "logical", "thread"), ErrDispatchNotRunning},
		{"different logical session", s.RecordHarnessSession(current, "other", "codex", "thread"), ErrHarnessSessionConflict},
		{"different logical session invalidation", s.InvalidateHarnessSession(current, "other", "thread"), ErrHarnessSessionConflict},
		{"different issue native session", s.RecordHarnessSession(current, "logical", "codex", "other"), ErrHarnessSessionConflict},
		{"different invalidated native session", s.InvalidateHarnessSession(current, "logical", "other"), ErrHarnessSessionConflict},
		{"different harness", s.RecordHarnessSession(current, "logical", "pi", "thread"), ErrHarnessSessionConflict},
	} {
		if !errors.Is(tc.err, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, tc.err, tc.want)
		}
	}
	requireDispatchSession(t, s, current, "logical", "")
	if got := readHarnessIssue(t, s); got.HarnessSessionID != "thread" {
		t.Fatalf("rejected requests changed issue session: %+v", got)
	}
	if err := s.FinishDispatch(current, DispatchResult{Status: StatusFailed}); err != nil {
		t.Fatal(err)
	}
	if err := s.InvalidateHarnessSession(current, "logical", "thread"); !errors.Is(err, ErrDispatchNotRunning) {
		t.Fatalf("invalidate finished dispatch: %v", err)
	}

	next := beginHarnessDispatch(t, s, KindStart, "replacement", false)
	if got := readHarnessIssue(t, s); got.SessionID != "replacement" || got.SessionStarted ||
		got.SessionHarness != "" || got.HarnessSessionID != "" {
		t.Fatalf("replacement inherited previous issue session: %+v", got)
	}
	requireDispatchSession(t, s, next, "replacement", "")
	if err := s.BeginDispatch(sessionTestLoop, sessionTestRepo, sessionTestIssue,
		"newer-session", "codex", "", false, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordHarnessSession(next, "replacement", "codex", "other"); !errors.Is(err, ErrHarnessSessionConflict) {
		t.Fatalf("record against replaced issue session: %v", err)
	}
	requireDispatchSession(t, s, next, "replacement", "")
}

func TestTendHarnessSessionOnlyUpdatesDispatch(t *testing.T) {
	s := openTemp(t)
	if err := s.PutIssueState(IssueState{
		Loop: sessionTestLoop, Repo: sessionTestRepo, Number: sessionTestIssue,
		SessionID: "issue", SessionHarness: "codex", HarnessSessionID: "issue-thread", SessionStarted: true,
	}); err != nil {
		t.Fatal(err)
	}
	issue := readHarnessIssue(t, s)
	id := beginHarnessDispatch(t, s, KindTend, "tend", false)
	if err := s.RecordHarnessSession(id, "tend", "codex", "tend-thread"); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordHarnessSession(id, "tend", "codex", "other"); !errors.Is(err, ErrHarnessSessionConflict) {
		t.Fatalf("record second tend thread: %v", err)
	}
	requireDispatchSession(t, s, id, "tend", "tend-thread")
	if got := readHarnessIssue(t, s); got != issue {
		t.Fatalf("tend changed the issue session: %+v, want %+v", got, issue)
	}
}

func TestHarnessSessionColumnsMigrateAnExistingProject(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	s := openTempAt(t, path)
	id := beginHarnessDispatch(t, s, KindStart, "logical", false)
	if _, err := s.db.Exec(`
		ALTER TABLE issues DROP COLUMN harness_session_id;
		ALTER TABLE dispatches DROP COLUMN harness_session_id;
		ALTER TABLE dispatches DROP COLUMN effective_harness;
	`); err != nil {
		t.Fatal(err)
	}

	reopened := openTempAt(t, path)
	requireDispatchSession(t, reopened, id, "logical", "")
	if got := readHarnessIssue(t, reopened); got.SessionID != "logical" || got.HarnessSessionID != "" {
		t.Fatalf("migration changed the old issue session: %+v", got)
	}
	if err := reopened.RecordHarnessSession(id, "logical", "codex", "thread"); err != nil {
		t.Fatal(err)
	}
	requireDispatchSession(t, reopened, id, "logical", "thread")
}
