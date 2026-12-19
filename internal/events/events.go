// Package events implements zuru's JSON Lines event stream.
package events

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"
)

const SchemaVersion = 1

type ErrorObject struct {
	Kind      string `json:"kind"`
	Message   string `json:"message"`
	Operation string `json:"operation,omitempty"`
	Cause     string `json:"cause,omitempty"`
	TrapCode  string `json:"trap_code,omitempty"`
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
	mu     sync.Mutex
	w      io.Writer
	runID  string
	seq    atomic.Uint64
	span   atomic.Uint64
	closed bool
}

func NewEmitter(w io.Writer) *Emitter {
	return &Emitter{w: w, runID: newRunID()}
}

func (e *Emitter) RunID() string { return e.runID }

func (e *Emitter) NewSpanID() string {
	return fmt.Sprintf("s%d", e.span.Add(1))
}

func (e *Emitter) Emit(typ string, data any) {
	e.EmitContext(typ, "", "", "", data)
}

func (e *Emitter) EmitContext(typ, spanID, parentSpanID, task string, data any) {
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
	_ = json.NewEncoder(e.w).Encode(ev)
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

// Writer converts a byte stream into events. It intentionally has no task
// attribution: minigo's output boundary does not carry caller context.
type Writer struct {
	Emitter *Emitter
	Stream  string
}

func (w Writer) Write(p []byte) (int, error) {
	text := string(p)
	if text != "" {
		w.Emitter.Emit("script.output", map[string]any{"stream": w.Stream, "text": text})
	}
	return len(p), nil
}
