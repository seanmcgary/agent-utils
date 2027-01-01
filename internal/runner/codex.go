package runner

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/google/uuid"
	"github.com/seanmcgary/agent-utils/internal/config"
	"github.com/seanmcgary/agent-utils/internal/store"
)

// CodexBuildArgs builds a single non-interactive Codex turn. The final "-" is
// Codex's stdin prompt marker.
func CodexBuildArgs(cfg *config.Config, inv Invocation) ([]string, error) {
	if inv.Resume && !validCodexThreadID(inv.HarnessSessionID) {
		return nil, fmt.Errorf("resume codex: invalid thread ID %q", inv.HarnessSessionID)
	}

	args := []string{"exec"}
	// Sandbox is an exec flag, including when running its resume subcommand.
	if cfg.Agent.PermissionMode == "bypassPermissions" && cfg.AcknowledgeBypassPermissions {
		args = append(args, "--dangerously-bypass-approvals-and-sandbox")
	} else {
		args = append(args, "--sandbox", "workspace-write", "-c", `approval_policy="never"`)
	}
	if inv.Resume {
		args = append(args, "resume")
	}
	args = append(args, "--json")
	s := Effective(cfg, inv.Overrides)
	if s.Model != "" {
		args = append(args, "--model", s.Model)
	}
	if s.Effort != "" {
		args = append(args, "-c", "model_reasoning_effort="+s.Effort)
	}
	if inv.Resume {
		args = append(args, inv.HarnessSessionID)
	}
	return append(args, "-"), nil
}

func validCodexThreadID(id string) bool {
	parsed, err := uuid.Parse(id)
	return err == nil && parsed != uuid.Nil && id == parsed.String()
}

type codexEvent struct {
	Type     string `json:"type"`
	ThreadID string `json:"thread_id"`
	Message  string `json:"message"`
	Error    struct {
		Message string `json:"message"`
	} `json:"error"`
}

// parseCodexStream calls recordThread as soon as Codex announces its thread.
// Future runs can resume it even if this turn never finishes.
func parseCodexStream(r io.Reader, expectedThread string, recordThread func(string) error) (Result, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	var result Result
	var completed, failed bool
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var e codexEvent
		if err := json.Unmarshal(line, &e); err != nil {
			return result, fmt.Errorf("decode codex event: %w", err)
		}
		switch e.Type {
		case "":
			return result, errors.New("codex stream event is missing its type")
		case "thread.started":
			if !validCodexThreadID(e.ThreadID) {
				return result, fmt.Errorf("codex announced an invalid thread ID %q", e.ThreadID)
			}
			if expectedThread != "" && e.ThreadID != expectedThread {
				return result, fmt.Errorf("codex announced thread %s while resuming %s", e.ThreadID, expectedThread)
			}
			if result.SessionID != "" {
				if e.ThreadID != result.SessionID {
					return result, fmt.Errorf("codex changed thread ID from %s to %s", result.SessionID, e.ThreadID)
				}
				continue
			}
			if err := recordThread(e.ThreadID); err != nil {
				return result, fmt.Errorf("record codex thread %s: %w", e.ThreadID, err)
			}
			result.SessionID = e.ThreadID
		case "turn.started":
			completed = false
		case "turn.completed":
			completed = result.SessionID != ""
			// A reconnect can emit an error before the turn recovers.
			if !failed {
				result.IsError = false
				result.APIError = ""
			}
		case "turn.failed":
			failed = true
			result.IsError = true
			result.APIError = e.Error.Message
			if result.APIError == "" {
				result.APIError = "codex turn failed"
			}
		case "error":
			result.IsError = true
			if !failed {
				result.APIError = e.Message
				if result.APIError == "" {
					result.APIError = "codex reported an error"
				}
			}
		}
	}
	if err := sc.Err(); err != nil {
		return result, fmt.Errorf("read codex stream: %w", err)
	}
	if result.IsError {
		return result, nil
	}
	if result.SessionID == "" {
		return result, fmt.Errorf("codex stream contains no thread.started event: %w", ErrNoResult)
	}
	if !completed {
		return result, fmt.Errorf("codex stream contains no turn.completed event: %w", ErrNoResult)
	}
	return result, nil
}

func codexMissingThreadMessage(threadID string) string {
	return "Error: thread/resume: thread/resume failed: no rollout found for thread id " +
		threadID + " (code -32600)"
}

func codexDispatchResult(result Result, parseErr, waitErr, contextErr error, stderr string, duration time.Duration) store.DispatchResult {
	res := store.DispatchResult{
		Status:     store.StatusFailed,
		ExitCode:   -1,
		CostSource: CostSourceNone,
		DurationMS: duration.Milliseconds(),
	}
	if waitErr != nil {
		res.ExitCode = exitCodeOf(waitErr)
	}
	switch {
	case parseErr != nil && !errors.Is(parseErr, ErrNoResult):
		res.APIError = parseErr.Error()
	case contextErr != nil:
		res.APIError = contextErr.Error()
	case result.IsError:
		res.APIError = result.APIError
	case waitErr != nil && stderr != "":
		res.APIError = stderr
	case waitErr != nil:
		res.APIError = waitErr.Error()
	case parseErr != nil:
		res.APIError = parseErr.Error()
	default:
		res.Status = store.StatusSucceeded
		res.ExitCode = 0
	}
	return res
}
