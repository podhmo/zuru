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
	if classified, ok := errors.AsType[*classifiedError](err); ok {
		return classified.kind, classified.trapCode
	}
	if _, ok := errors.AsType[*UsageError](err); ok {
		return "usage", ""
	}
	if _, ok := errors.AsType[*dependencyError](err); ok {
		return "dependency", ""
	}
	if _, ok := errors.AsType[*exitError](err); ok {
		return "exit", ""
	}
	if _, ok := errors.AsType[*runtime.ExitRequest](err); ok {
		return "exit", ""
	}
	if _, ok := errors.AsType[*replayError](err); ok {
		return "replay", ""
	}
	if _, ok := errors.AsType[*effectError](err); ok {
		return "effect", ""
	}
	if _, ok := errors.AsType[*commandError](err); ok {
		return "command", ""
	}
	if _, ok := errors.AsType[exitStatusError](err); ok {
		return "command", ""
	}
	if _, ok := errors.AsType[*exec.ExitError](err); ok {
		return "command", ""
	}
	if trap, ok := errors.AsType[*runtime.Trap](err); ok {
		return "trap", string(trap.StableCode())
	}
	if _, ok := errors.AsType[*runtime.Panic](err); ok {
		return "panic", ""
	}
	return defaultKind, ""
}

func errorEventData(ctx context.Context, defaultKind, operation string, err error) map[string]any {
	kind, trapCode := ClassifyError(ctx, err, defaultKind)
	return events.ErrorDataWithTrap(kind, operation, err, trapCode)
}
