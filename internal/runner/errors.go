package runner

import (
	"context"
	"errors"
	"fmt"
	"os/exec"

	"github.com/podhmo/minigo/runtime"
	"github.com/podhmo/zuru/internal/events"
)

type classifiedError struct {
	kind     string
	trapCode string
	err      error
}

func (e *classifiedError) Error() string { return e.err.Error() }
func (e *classifiedError) Unwrap() error { return e.err }

type dependencyError struct {
	label string
	err   error
}

func (e *dependencyError) Error() string { return fmt.Sprintf("dep %s: %v", e.label, e.err) }
func (e *dependencyError) Unwrap() error { return e.err }

type exitError struct {
	code int
	err  error
}

func newExitError(code int) *exitError {
	return &exitError{code: code, err: &runtime.ExitRequest{Code: code}}
}

func (e *exitError) Error() string {
	return fmt.Sprintf("os.Exit(%d) requested before task completion", e.code)
}
func (e *exitError) Unwrap() error { return e.err }

type commandError struct {
	op  string
	err error
}

func (e *commandError) Error() string {
	if e.op == "" {
		return e.err.Error()
	}
	return fmt.Sprintf("%s: %v", e.op, e.err)
}
func (e *commandError) Unwrap() error { return e.err }

type effectError struct {
	op  string
	err error
}

func (e *effectError) Error() string {
	if e.op == "" {
		return e.err.Error()
	}
	return fmt.Sprintf("%s: %v", e.op, e.err)
}
func (e *effectError) Unwrap() error { return e.err }

func ClassifyError(ctx context.Context, err error, defaultKind string) (kind, trapCode string) {
	if err == nil {
		return defaultKind, ""
	}
	if isCancellation(ctx, err) {
		return "cancelled", ""
	}
	var classified *classifiedError
	if errors.As(err, &classified) {
		return classified.kind, classified.trapCode
	}
	var usage *UsageError
	if errors.As(err, &usage) {
		return "usage", ""
	}
	var dep *dependencyError
	if errors.As(err, &dep) {
		return "dependency", ""
	}
	var taskExit *exitError
	if errors.As(err, &taskExit) {
		return "exit", ""
	}
	var exitReq *runtime.ExitRequest
	if errors.As(err, &exitReq) {
		return "exit", ""
	}
	var replay *replayError
	if errors.As(err, &replay) {
		return "replay", ""
	}
	var effect *effectError
	if errors.As(err, &effect) {
		return "effect", ""
	}
	var command *commandError
	if errors.As(err, &command) {
		return "command", ""
	}
	var replayExit exitStatusError
	if errors.As(err, &replayExit) {
		return "command", ""
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return "command", ""
	}
	var trap *runtime.Trap
	if errors.As(err, &trap) {
		return "trap", string(trap.StableCode())
	}
	var scriptPanic *runtime.Panic
	if errors.As(err, &scriptPanic) {
		return "panic", ""
	}
	return defaultKind, ""
}

func errorEventData(ctx context.Context, defaultKind, operation string, err error) map[string]any {
	kind, trapCode := ClassifyError(ctx, err, defaultKind)
	return events.ErrorDataWithTrap(kind, operation, err, trapCode)
}
