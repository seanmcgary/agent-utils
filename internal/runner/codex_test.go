package runner

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/seanmcgary/agent-utils/internal/config"
	"github.com/seanmcgary/agent-utils/internal/store"
)

const (
	codexTestThread     = "0199a213-81c0-7800-8aa1-bbab2a035a53"
	codexOtherThread    = "0199a213-81c0-7800-8aa1-bbab2a035a54"
	codexLogicalSession = "11111111-1111-4111-8111-111111111111"
	codexTestStarted    = `{"type":"thread.started","thread_id":"` + codexTestThread + `"}`
	codexTestCompleted  = `{"type":"turn.completed","usage":{"input_tokens":100,"output_tokens":50}}`
)

func stubCodex(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return t.TempDir()
}

func codexDispatch(t *testing.T, st *store.Store, kind, nativeID string) store.Dispatch {
	t.Helper()
	d := store.Dispatch{
		Loop: "planning", Repo: "o/r", Number: 7, Kind: kind,
		SessionID: codexLogicalSession, HarnessSessionID: nativeID,
		EffectiveHarness: config.HarnessCodex,
	}
	if kind != store.KindTend {
		if err := st.BeginDispatch(d.Loop, d.Repo, d.Number, d.SessionID, config.HarnessCodex, "", false, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	id, err := st.CreateDispatch(d)
	if err != nil {
		t.Fatal(err)
	}
	d.ID = id
	if nativeID != "" {
		if err := st.RecordHarnessSession(d.ID, d.SessionID, config.HarnessCodex, nativeID); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func TestSuperviseCodexStartUsesStdinAndRecordsThread(t *testing.T) {
	dir := stubCodex(t, `printf '%s\n' "$@" > argv
cat > prompt
printf '%s\n' '`+codexTestStarted+`' '`+codexTestCompleted+`'`)
	st := newStore(t)
	d := codexDispatch(t, st, store.KindStart, "")
	cfg := &config.Config{Agent: config.Agent{Harness: config.HarnessClaude, Model: "opus", MaxBudgetUSD: 10}}
	inv := Invocation{
		SessionID: d.SessionID, Prompt: "--a prompt\nsecond line\n",
		Overrides: config.Overrides{Harness: config.HarnessCodex, Model: "gpt-5.4", Effort: "high"},
	}
	if err := Supervise(context.Background(), cfg, st, d, inv, dir, filepath.Join(dir, "run.jsonl")); err != nil {
		t.Fatal(err)
	}
	argv, err := os.ReadFile(filepath.Join(dir, "argv"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"exec", "--sandbox", "workspace-write", "-c", `approval_policy="never"`, "--json",
		"--model", "gpt-5.4", "-c", "model_reasoning_effort=high", "-"}
	if got := strings.Split(strings.TrimSuffix(string(argv), "\n"), "\n"); !slices.Equal(got, want) {
		t.Errorf("argv = %q, want %q", got, want)
	}
	prompt, err := os.ReadFile(filepath.Join(dir, "prompt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(prompt) != inv.Prompt {
		t.Errorf("stdin = %q, want %q", prompt, inv.Prompt)
	}
	got, err := st.GetDispatch(d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != store.StatusSucceeded || got.SessionID != d.SessionID || got.HarnessSessionID != codexTestThread ||
		got.CostUSD != 0 || got.CostSource != CostSourceNone || got.AgentPID != 0 {
		t.Errorf("unexpected dispatch: %+v", got)
	}
	state, err := st.IssueState(d.Loop, d.Repo, d.Number)
	if err != nil {
		t.Fatal(err)
	}
	if !state.SessionStarted || state.SessionHarness != config.HarnessCodex || state.HarnessSessionID != codexTestThread {
		t.Errorf("unexpected issue state: %+v", state)
	}
}

func TestSuperviseCodexRecordsThreadBeforeTurnEnds(t *testing.T) {
	dir := stubCodex(t, `printf '%s\n' '`+codexTestStarted+`'
while [ ! -f finish ]; do sleep 0.05; done
printf '%s\n' '{"type":"turn.failed","error":{"message":"model failure"}}'`)
	st := newStore(t)
	d := codexDispatch(t, st, store.KindStart, "")
	cfg := &config.Config{Agent: config.Agent{Harness: config.HarnessCodex}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		defer close(done)
		done <- Supervise(ctx, cfg, st, d, Invocation{SessionID: d.SessionID, Prompt: "go"}, dir, filepath.Join(dir, "run.jsonl"))
	}()
	defer func() {
		cancel()
		<-done
	}()
	for {
		got, err := st.GetDispatch(d.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.HarnessSessionID == codexTestThread {
			if got.Status != store.StatusRunning {
				t.Fatalf("thread recorded on dispatch with status %q, want running", got.Status)
			}
			break
		}
		if ctx.Err() != nil {
			t.Fatal("codex thread was not persisted while the child was running")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := os.WriteFile(filepath.Join(dir, "finish"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err == nil || !strings.Contains(err.Error(), "model failure") {
		t.Errorf("Supervise error = %v, want model failure", err)
	}
	got, err := st.GetDispatch(d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != store.StatusFailed || got.DurationMS <= 0 || got.CostSource != CostSourceNone {
		t.Errorf("unexpected dispatch after failed turn: %+v", got)
	}
	state, err := st.IssueState(d.Loop, d.Repo, d.Number)
	if err != nil {
		t.Fatal(err)
	}
	if !state.NeedsRetry || !state.SessionStarted || state.HarnessSessionID != codexTestThread {
		t.Errorf("unexpected issue state after failure: %+v", state)
	}
}

func TestSuperviseCodexResume(t *testing.T) {
	for _, tc := range []struct {
		name, stream, stderr, wantError string
		exitCode                        int
		invalidate                      bool
	}{
		{name: "success", stream: codexTestStarted + "\n" + codexTestCompleted},
		{name: "reconnected", stream: codexTestStarted + "\n" + `{"type":"error","message":"Reconnecting..."}` + "\n" + codexTestCompleted},
		{name: "missing", stderr: codexMissingThreadMessage(codexTestThread), exitCode: 1, invalidate: true, wantError: "no rollout found"},
		{name: "other thread missing", stderr: codexMissingThreadMessage(codexOtherThread), exitCode: 1, wantError: "no rollout found"},
		{name: "ambiguous", stderr: "connection refused", exitCode: 1, wantError: "connection refused"},
		{name: "missing after header", stream: codexTestStarted, stderr: codexMissingThreadMessage(codexTestThread), exitCode: 1, wantError: "no rollout found"},
		{name: "mismatch", stream: `{"type":"thread.started","thread_id":"` + codexOtherThread + `"}`, wantError: "while resuming"},
		{name: "no completion", stream: codexTestStarted, wantError: "no turn.completed"},
		{name: "no thread", stream: codexTestCompleted, wantError: "no thread.started"},
		{name: "truncated", stream: codexTestStarted + "\n" + `{"type":"turn.comple`, wantError: "decode codex event"},
		{name: "nonzero after completion", stream: codexTestStarted + "\n" + codexTestCompleted, exitCode: 1, wantError: "exit status 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := stubCodex(t, fmt.Sprintf(`printf '%%s\n' "$@" > argv
printf '%%s\n' '%s'
printf '%%s\n' '%s' >&2
exit %d`, tc.stream, tc.stderr, tc.exitCode))
			st := newStore(t)
			d := codexDispatch(t, st, store.KindResume, codexTestThread)
			cfg := &config.Config{Agent: config.Agent{Harness: config.HarnessCodex, Model: "gpt-5.4"}}
			inv := Invocation{Resume: true, SessionID: d.SessionID, HarnessSessionID: d.HarnessSessionID, Prompt: "go"}
			err := Supervise(context.Background(), cfg, st, d, inv, dir, filepath.Join(dir, "run.jsonl"))
			if tc.wantError == "" && err != nil || tc.wantError != "" && (err == nil || !strings.Contains(err.Error(), tc.wantError)) {
				t.Errorf("Supervise = %v, want error containing %q", err, tc.wantError)
			}
			b, err := os.ReadFile(filepath.Join(dir, "argv"))
			if err != nil {
				t.Fatal(err)
			}
			want := "resume\n--json\n--model\ngpt-5.4\n" + codexTestThread + "\n-\n"
			if !strings.HasSuffix(string(b), want) || strings.Contains(string(b), codexLogicalSession) {
				t.Errorf("resume argv = %q, want suffix %q", b, want)
			}
			state, err := st.IssueState(d.Loop, d.Repo, d.Number)
			if err != nil {
				t.Fatal(err)
			}
			if tc.invalidate {
				if state.SessionStarted || state.HarnessSessionID != "" || state.SessionID != "" || !state.NeedsRetry {
					t.Errorf("missing thread was not reset for retry: %+v", state)
				}
			} else if state.HarnessSessionID != codexTestThread || !state.SessionStarted || state.SessionID != d.SessionID {
				t.Errorf("existing session was changed: %+v", state)
			}
		})
	}
}

func TestSuperviseCodexAbortsWhenThreadWriteFails(t *testing.T) {
	dir := stubCodex(t, `printf '%s\n' '`+codexTestStarted+`'
sleep 60`)
	st := newStore(t)
	d := codexDispatch(t, st, store.KindStart, "")
	if err := st.BeginDispatch(d.Loop, d.Repo, d.Number, "different-session", config.HarnessCodex, "", false, time.Now()); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Agent: config.Agent{Harness: config.HarnessCodex}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := Supervise(ctx, cfg, st, d, Invocation{SessionID: d.SessionID}, dir, filepath.Join(dir, "run.jsonl"))
	if err == nil || !strings.Contains(err.Error(), "record codex thread") || ctx.Err() != nil {
		t.Fatalf("Supervise = %v, context = %v, want early persistence failure", err, ctx.Err())
	}
	got, err := st.GetDispatch(d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != store.StatusFailed || got.HarnessSessionID != "" || got.AgentPID != 0 {
		t.Errorf("unexpected dispatch after persistence failed: %+v", got)
	}
}

func TestSuperviseCodexRecordsTendThread(t *testing.T) {
	dir := stubCodex(t, `printf '%s\n' '`+codexTestStarted+`' '`+codexTestCompleted+`'`)
	st := newStore(t)
	d := codexDispatch(t, st, store.KindTend, "")
	cfg := &config.Config{Agent: config.Agent{Harness: config.HarnessCodex}}
	if err := Supervise(context.Background(), cfg, st, d, Invocation{SessionID: d.SessionID}, dir, filepath.Join(dir, "run.jsonl")); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetDispatch(d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != store.StatusSucceeded || got.HarnessSessionID != codexTestThread {
		t.Errorf("unexpected tend dispatch: %+v", got)
	}
}

func TestCodexBuildArgsGuardsBypassAndResume(t *testing.T) {
	cfg := &config.Config{Agent: config.Agent{PermissionMode: "bypassPermissions"}}
	const bypass = "--dangerously-bypass-approvals-and-sandbox"
	args, err := CodexBuildArgs(cfg, Invocation{})
	if err != nil || slices.Contains(args, bypass) || !slices.Contains(args, "--sandbox") {
		t.Fatalf("unacknowledged bypass args = %q, error = %v", args, err)
	}
	cfg.AcknowledgeBypassPermissions = true
	args, err = CodexBuildArgs(cfg, Invocation{})
	if err != nil || !slices.Contains(args, bypass) || slices.Contains(args, "--sandbox") {
		t.Fatalf("acknowledged bypass args = %q, error = %v", args, err)
	}
	for _, id := range []string{"", "--last", "missing"} {
		if args, err := CodexBuildArgs(cfg, Invocation{Resume: true, HarnessSessionID: id}); err == nil {
			t.Errorf("resume with native ID %q unexpectedly built %q", id, args)
		}
	}
}
