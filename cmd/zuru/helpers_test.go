package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	zuruevents "github.com/podhmo/zuru/internal/events"
	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"
)

type testEvent struct {
	Type         string         `json:"type"`
	Task         string         `json:"task"`
	SpanID       string         `json:"span_id"`
	ParentSpanID string         `json:"parent_span_id"`
	Data         map[string]any `json:"data"`
	V            int            `json:"v"`
	Seq          int            `json:"seq"`
	RunID        string         `json:"run_id"`
}

var compiledEventSchema struct {
	once   sync.Once
	schema *jsonschema.Schema
	err    error
}

func validateEventsAgainstSchema(t *testing.T, output []byte) {
	t.Helper()
	compiledEventSchema.once.Do(func() {
		compiler := jsonschema.NewCompiler()
		compiler.AssertFormat()
		id := zuruevents.SchemaDocument()["$id"].(string)
		if err := compiler.AddResource(id, zuruevents.SchemaDocument()); err != nil {
			compiledEventSchema.err = err
			return
		}
		compiledEventSchema.schema, compiledEventSchema.err = compiler.Compile(id)
	})
	if compiledEventSchema.err != nil {
		t.Fatal(compiledEventSchema.err)
	}
	for line := range bytes.SplitSeq(bytes.TrimSpace(output), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		value, err := jsonschema.UnmarshalJSON(bytes.NewReader(line))
		if err != nil {
			t.Fatalf("decode event: %v: %s", err, line)
		}
		if err := compiledEventSchema.schema.Validate(value); err != nil {
			t.Fatalf("event does not match schema: %v\nevent: %s", err, line)
		}
	}
}

func decodeEvents(t *testing.T, b []byte) []testEvent {
	t.Helper()
	validateEventsAgainstSchema(t, b)
	var out []testEvent
	for line := range bytes.SplitSeq(bytes.TrimSpace(b), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var ev testEvent
		if err := json.Unmarshal(line, &ev); err != nil {
			t.Fatalf("output line is not JSONL: %q: %v", line, err)
		}
		if ev.Type == "" || ev.V != zuruevents.SchemaVersion || ev.Seq == 0 || ev.RunID == "" {
			t.Fatalf("event lacks common fields: %s", line)
		}
		if len(out) != 0 && ev.Seq <= out[len(out)-1].Seq {
			t.Fatalf("event sequence is not increasing: previous=%d current=%d", out[len(out)-1].Seq, ev.Seq)
		}
		out = append(out, ev)
	}
	return out
}

func eventsOfType(events []testEvent, typ string) []testEvent {
	var out []testEvent
	for _, ev := range events {
		if ev.Type == typ {
			out = append(out, ev)
		}
	}
	return out
}

type observedWriter struct {
	mu     sync.Mutex
	buf    bytes.Buffer
	ch     chan struct{}
	once   sync.Once
	signal []byte
}

func (w *observedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, err := w.buf.Write(p)
	signal := w.signal
	if len(signal) == 0 {
		signal = []byte(`"type":"cmd.start"`)
	}
	if bytes.Contains(w.buf.Bytes(), signal) {
		w.once.Do(func() { close(w.ch) })
	}
	return n, err
}

func (w *observedWriter) bytes() []byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]byte(nil), w.buf.Bytes()...)
}

func writeFixture(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	files["go.mod"] = "module fixture.test/zuru-cli\n\ngo 1.27.0\n"
	for name, src := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

type failingEventLog struct {
	name string
}

var errEventLogWrite = errors.New("event log write failed")

func (f *failingEventLog) Write([]byte) (int, error) { return 0, errEventLogWrite }

func (f *failingEventLog) Close() error { return nil }

func (f *failingEventLog) Name() string { return f.name }

type failOnRunEndEventLog struct {
	name string
}

func (f *failOnRunEndEventLog) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte(`"type":"run.end"`)) {
		return 0, errEventLogWrite
	}
	return len(p), nil
}

func (f *failOnRunEndEventLog) Close() error { return nil }

func (f *failOnRunEndEventLog) Name() string { return f.name }

func runCLI(t *testing.T, args ...string) (int, []testEvent) {
	t.Helper()
	var buf bytes.Buffer
	code := runMain(context.Background(), args, &buf)
	return code, decodeEvents(t, buf.Bytes())
}

func runCLIOutput(t *testing.T, args ...string) (int, string) {
	t.Helper()
	var buf bytes.Buffer
	code := runMain(context.Background(), args, &buf)
	return code, buf.String()
}

func runRecordPathFromTextOutput(t *testing.T, output string) string {
	t.Helper()
	const prefix = "run record: "
	_, after, ok := strings.Cut(output, prefix)
	if !ok {
		t.Fatalf("text output lacks run record path:\n%s", output)
	}
	path, _, _ := strings.Cut(after, "\n")
	return strings.TrimSpace(path)
}
