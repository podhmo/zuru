// Package events implements zuru's JSON Lines event stream.
package events

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/podhmo/minigo/runtime"
)

const SchemaVersion = 3

type ErrorObject struct {
	Kind              string `json:"kind"`
	Message           string `json:"message"`
	Operation         string `json:"operation,omitempty"`
	Cause             string `json:"cause,omitempty"`
	TrapCode          string `json:"trap_code,omitempty"`
	RequestedExitCode *int   `json:"requested_exit_code,omitempty"`
}

type Event struct {
	V            int    `json:"v"`
	Seq          uint64 `json:"seq"`
	TS           string `json:"ts"`
	RunID        string `json:"run_id"`
	Type         string `json:"type"`
	SpanID       string `json:"span_id,omitempty"`
	ParentSpanID string `json:"parent_span_id,omitempty"`
	Task         string `json:"task,omitempty"`
	Data         any    `json:"data"`
}

type Emitter struct {
	mu           sync.Mutex
	w            io.Writer
	runID        string
	seq          atomic.Uint64
	span         atomic.Uint64
	closed       bool
	filter       func(typ string, data any) bool
	mirror       io.Writer
	mirrorErr    error
	format       Format
	textRenderer *textRenderer
}

func NewEmitter(w io.Writer) *Emitter {
	return &Emitter{w: w, runID: newRunID()}
}

// SetFormat selects the stdout representation. Mirrored diagnostic logs stay JSONL.
func (e *Emitter) SetFormat(format Format) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.format = format
	if format == FormatText && e.textRenderer == nil {
		e.textRenderer = &textRenderer{}
	}
}

// SetFilter installs an event filter. Returning false drops the event.
func (e *Emitter) SetFilter(filter func(typ string, data any) bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.filter = filter
}

// SetMirror installs a writer that receives every event before filtering.
func (e *Emitter) SetMirror(w io.Writer) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.mirror = w
	e.mirrorErr = nil
}

// MirrorError returns the first mirror write error, if any.
func (e *Emitter) MirrorError() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.mirrorErr
}

func (e *Emitter) RunID() string { return e.runID }

func (e *Emitter) NewSpanID() string {
	return fmt.Sprintf("s%d", e.span.Add(1))
}

func (e *Emitter) Emit(typ string, data any) {
	e.EmitContext(typ, "", "", "", data)
}

func (e *Emitter) EmitContext(typ, spanID, parentSpanID, task string, data any) {
	e.emitContext(typ, spanID, parentSpanID, task, data, nil)
}

// EmitContextWithMirrorErrorHandler emits an event like EmitContext. If the
// mirror write for this event fails, handle can update mutable event data
// before the event is rendered to stdout.
func (e *Emitter) EmitContextWithMirrorErrorHandler(typ, spanID, parentSpanID, task string, data any, handle func(error)) {
	e.emitContext(typ, spanID, parentSpanID, task, data, handle)
}

func (e *Emitter) emitContext(typ, spanID, parentSpanID, task string, data any, handleMirrorError func(error)) {
	if data == nil {
		data = map[string]any{}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	ev := Event{
		V:            SchemaVersion,
		Seq:          e.seq.Add(1),
		TS:           time.Now().UTC().Format(time.RFC3339Nano),
		RunID:        e.runID,
		Type:         typ,
		SpanID:       spanID,
		ParentSpanID: parentSpanID,
		Task:         task,
		Data:         data,
	}
	// The stream contract favors a completed line over failing the task:
	// JSONL consumers cannot act on an event that never reached stdout.
	var buf bytes.Buffer
	_ = json.NewEncoder(&buf).Encode(ev)
	if e.mirror != nil {
		n, err := e.mirror.Write(buf.Bytes())
		if err == nil && n != len(buf.Bytes()) {
			err = io.ErrShortWrite
		}
		if err != nil {
			if e.mirrorErr == nil {
				e.mirrorErr = err
			}
			if handleMirrorError != nil {
				handleMirrorError(err)
				buf.Reset()
				_ = json.NewEncoder(&buf).Encode(ev)
			}
		}
	}
	if e.filter != nil && !e.filter(typ, data) {
		return
	}
	if e.format == FormatText {
		if e.textRenderer == nil {
			e.textRenderer = &textRenderer{}
		}
		if rendered := e.textRenderer.renderJSON(buf.Bytes()); len(rendered) != 0 {
			_, _ = e.w.Write(rendered)
		}
		return
	}
	_, _ = e.w.Write(buf.Bytes())
}

func (e *Emitter) Error(kind string, err error) {
	if err == nil {
		return
	}
	e.Emit("error", map[string]any{"error": ErrorObject{Kind: kind, Message: err.Error()}})
}

func ErrorData(kind, operation string, err error) map[string]any {
	return ErrorDataWithTrap(kind, operation, err, "")
}

func ErrorDataWithTrap(kind, operation string, err error, trapCode string) map[string]any {
	obj := ErrorObject{Kind: kind, Message: errString(err), TrapCode: trapCode}
	if exitReq, ok := errors.AsType[*runtime.ExitRequest](err); ok {
		code := exitReq.Code
		obj.RequestedExitCode = &code
	}
	if operation != "" {
		obj.Operation = operation
	}
	if err != nil {
		obj.Cause = err.Error()
	}
	return map[string]any{"error": obj}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func DurationMS(start time.Time) int64 {
	return time.Since(start).Milliseconds()
}

func newRunID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("run-%d", time.Now().UnixNano())
	}
	return "run-" + hex.EncodeToString(b[:])
}

// Writer converts a byte stream into events. When minigo can supply the
// calling script task, TaskContext resolves it to zuru's invocation context.
type Writer struct {
	Emitter     *Emitter
	Stream      string
	TaskContext func(*runtime.Task) (spanID, parentSpanID, task string)
}

func (w Writer) Write(p []byte) (int, error) {
	return w.write(p, nil, false)
}

// WriteTask implements minigo's optional task-aware output writer surface.
func (w Writer) WriteTask(task *runtime.Task, p []byte) (int, error) {
	return w.write(p, task, true)
}

func (w Writer) write(p []byte, task *runtime.Task, useTask bool) (int, error) {
	text := string(p)
	if text != "" {
		data := map[string]any{"stream": w.Stream, "text": text}
		if useTask && w.TaskContext != nil {
			spanID, parentSpanID, taskName := w.TaskContext(task)
			w.Emitter.EmitContext("script.output", spanID, parentSpanID, taskName, data)
		} else {
			w.Emitter.Emit("script.output", data)
		}
	}
	return len(p), nil
}
