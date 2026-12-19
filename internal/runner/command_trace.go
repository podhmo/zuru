package runner

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
)

type recordedCommand struct {
	V        int      `json:"v"`
	Type     string   `json:"type"`
	Argv     []string `json:"argv"`
	Dir      string   `json:"dir"`
	Stdout   string   `json:"stdout"`
	Stderr   string   `json:"stderr"`
	Combined string   `json:"combined,omitempty"`
	Capture  string   `json:"capture,omitempty"`
	ExitCode int      `json:"exit_code"`
}

type commandRecorder struct {
	mu  sync.Mutex
	c   io.Closer
	enc *json.Encoder
}

func newCommandRecorder(path string) (*commandRecorder, error) {
	f, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	return &commandRecorder{c: f, enc: json.NewEncoder(f)}, nil
}

func (r *commandRecorder) Record(cmd *observedCmd, stdout, stderr, combined string, exitCode int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.enc.Encode(recordedCommand{
		V:        1,
		Type:     "command",
		Argv:     append([]string(nil), cmd.Args...),
		Dir:      cmd.ctrl.resolveDir(cmd.Dir),
		Stdout:   stdout,
		Stderr:   stderr,
		Combined: combined,
		Capture:  cmd.capture,
		ExitCode: exitCode,
	})
}

func (r *commandRecorder) Close() error {
	if r == nil || r.c == nil {
		return nil
	}
	return r.c.Close()
}

type commandReplayer struct {
	mu      sync.Mutex
	entries map[string][]recordedCommand
	used    map[string]int
}

type replayError struct{ message string }

func (e *replayError) Error() string { return e.message }

type exitStatusError int

func (e exitStatusError) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

func newCommandReplayer(path string) (*commandReplayer, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := &commandReplayer{entries: map[string][]recordedCommand{}, used: map[string]int{}}
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 1024), 16*1024*1024)
	line := 0
	for scanner.Scan() {
		line++
		if len(bytes.TrimSpace(scanner.Bytes())) == 0 {
			continue
		}
		var rec recordedCommand
		if err := json.Unmarshal(scanner.Bytes(), &rec); err != nil {
			return nil, fmt.Errorf("%s:%d: invalid command trace: %w", path, line, err)
		}
		if rec.V != 1 || rec.Type != "command" {
			return nil, fmt.Errorf("%s:%d: unsupported command trace entry", path, line)
		}
		key := commandTraceKey(rec.Argv, rec.Dir)
		r.entries[key] = append(r.entries[key], rec)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *commandReplayer) Lookup(argv []string, dir string) (recordedCommand, error) {
	key := commandTraceKey(argv, dir)
	r.mu.Lock()
	defer r.mu.Unlock()
	n := r.used[key]
	entries := r.entries[key]
	if n >= len(entries) {
		return recordedCommand{}, &replayError{message: fmt.Sprintf("command replay unmatched: argv=%q dir=%q occurrence=%d", argv, dir, n+1)}
	}
	r.used[key] = n + 1
	return entries[n], nil
}

func commandTraceKey(argv []string, dir string) string {
	b, _ := json.Marshal(struct {
		Argv []string `json:"argv"`
		Dir  string   `json:"dir"`
	}{Argv: argv, Dir: dir})
	return string(b)
}

func exitCodeOf(err error) (int, bool) {
	if err == nil {
		return 0, true
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), true
	}
	return -1, false
}

func replayCommandError(rec recordedCommand) error {
	if rec.ExitCode == 0 {
		return nil
	}
	return exitStatusError(rec.ExitCode)
}

type syncBuffer struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	bytes int64
	keep  bool
}

func newSyncBuffer(keep bool) *syncBuffer {
	return &syncBuffer{keep: keep}
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.bytes += int64(len(p))
	if b.keep {
		return b.buf.Write(p)
	}
	return len(p), nil
}

func (b *syncBuffer) Len() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.bytes
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type lockedMultiWriter struct {
	mu      *sync.Mutex
	writers []io.Writer
}

func (w *lockedMultiWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, dst := range w.writers {
		if _, err := dst.Write(p); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

func captureWriter(w io.Writer, capture *syncBuffer) io.Writer {
	if w == nil {
		return capture
	}
	return io.MultiWriter(capture, w)
}
