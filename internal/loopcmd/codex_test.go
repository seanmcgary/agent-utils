package loopcmd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/seanmcgary/agent-utils/internal/config"
	"github.com/seanmcgary/agent-utils/internal/ghub"
	"github.com/seanmcgary/agent-utils/internal/store"
)

// Exercise both sides of the detached runner boundary using the same database.
// The first turn fails after creating a thread. Its retry must name that thread
// while the prompt, history and session commands keep the logical identifier.
func TestCodexRetryContinuity(t *testing.T) {
	const thread = "0199a213-81c0-7800-8aa1-bbab2a035a53"
	cfg := tickConfig(t)
	cfg.Agent.Harness = config.HarnessCodex
	cfg.Agent.Model = "gpt-5.4"
	cfg.ResumePrompt = "resume {{.SessionID}}"
	gh := &fakeGH{issues: []ghub.Issue{{Number: 1, Labels: []string{"trigger"}}}}
	deps := newDeps(t, cfg, gh, new(int))
	dir := t.TempDir()
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	script := `#!/bin/sh
set -eu
cat > prompt
echo '{"type":"thread.started","thread_id":"` + thread + `"}'
echo '{"type":"turn.started"}'
case " $* " in
  *" resume "*" ` + thread + ` "*) echo '{"type":"turn.completed"}' ;;
  *) echo '{"type":"turn.failed","error":{"message":"interrupted"}}'; exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	next := func() store.Dispatch {
		t.Helper()
		if _, err := Tick(ctx, cfg, deps); err != nil {
			t.Fatal(err)
		}
		ds, err := deps.Store.RunningDispatches(cfg.Name, cfg.Repo)
		if err != nil || len(ds) != 1 {
			t.Fatalf("running dispatches: %+v, %v", ds, err)
		}
		return ds[0]
	}
	first := next()
	if err := RunAgent(ctx, cfg, deps, first.ID); err == nil || !strings.Contains(err.Error(), "interrupted") {
		t.Fatalf("first turn: %v", err)
	}
	second := next()
	if second.Kind != store.KindResume || second.SessionID != first.SessionID || second.HarnessSessionID != thread || second.SessionID == thread {
		t.Fatalf("unexpected retry: %+v", second)
	}
	if err := RunAgent(ctx, cfg, deps, second.ID); err != nil {
		t.Fatal(err)
	}
	prompt, err := os.ReadFile(filepath.Join(cfg.CheckoutBaseDir, "prompt"))
	if err != nil || strings.TrimSpace(string(prompt)) != "resume "+first.SessionID {
		t.Fatalf("prompt: %q, %v", prompt, err)
	}
	ds, err := deps.Store.DispatchesBySession(first.SessionID)
	if err != nil || len(ds) != 2 || ds[1].HarnessSessionID != thread || ds[0].Status != store.StatusSucceeded {
		t.Fatalf("history: %+v, %v", ds, err)
	}
	sessions := sessionsFrom(ds, "")
	if len(sessions) != 1 || sessions[0].Harness != "codex" {
		t.Fatalf("sessions: %+v", sessions)
	}
	detail := RenderSessionDetail(SessionDetail{Session: sessions[0], Runs: []SessionRun{{Dispatch: ds[0]}, {Dispatch: ds[1]}}})
	if !strings.Contains(detail, thread) || !strings.Contains(detail, first.SessionID) {
		t.Fatalf("detail: %s", detail)
	}
}

func TestCodexStopResumePreservesThread(t *testing.T) {
	cfg := tickConfig(t)
	cfg.Agent.Harness = config.HarnessCodex
	gh := &fakeGH{issues: []ghub.Issue{{Number: 1, Labels: []string{"trigger"}}}}
	deps := newDeps(t, cfg, gh, new(int))
	ctx := context.Background()
	if _, err := Tick(ctx, cfg, deps); err != nil {
		t.Fatal(err)
	}
	ds, err := deps.Store.RunningDispatches(cfg.Name, cfg.Repo)
	if err != nil || len(ds) != 1 {
		t.Fatalf("running: %+v, %v", ds, err)
	}
	d := ds[0]
	const thread = "0199a213-81c0-7800-8aa1-bbab2a035a53"
	if err := deps.Store.RecordHarnessSession(d.ID, d.SessionID, "codex", thread); err != nil {
		t.Fatal(err)
	}
	if err := deps.Store.MarkStopped(cfg.Name, cfg.Repo, 1, killedByOperatorReason, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := deps.Store.FinishDispatch(d.ID, killedResult); err != nil {
		t.Fatal(err)
	}
	target := Target{Loop: cfg.Name, Issue: 1, Session: d.SessionID}
	if res := resumeTarget(cfg, deps.Store, target); res.Action != ActionResumed {
		t.Fatalf("resume: %+v", res)
	}
	if _, err := Tick(ctx, cfg, deps); err != nil {
		t.Fatal(err)
	}
	ds, err = deps.Store.RunningDispatches(cfg.Name, cfg.Repo)
	if err != nil || len(ds) != 1 || ds[0].Kind != store.KindResume || ds[0].SessionID != d.SessionID || ds[0].HarnessSessionID != thread {
		t.Fatalf("resume lost thread: %+v, %v", ds, err)
	}
}
