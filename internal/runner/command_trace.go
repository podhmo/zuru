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
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

type recordedCommand struct {
	V           int      `json:"v"`
	Type        string   `json:"type"`
	Argv        []string `json:"argv"`
	Dir         string   `json:"dir"`
	DirRel      string   `json:"dir_rel,omitempty"`
	StdinDigest string   `json:"stdin_digest,omitempty"`
	EnvDigest   string   `json:"env_digest,omitempty"`
	Occurrence  int      `json:"occurrence"`
	Stdout      string   `json:"stdout"`
	Stderr      string   `json:"stderr"`
	Combined    string   `json:"combined,omitempty"`
	Capture     string   `json:"capture,omitempty"`
	ExitCode    int      `json:"exit_code"`
}

type commandRecorder struct {
	mu      sync.Mutex
	c       io.Closer
	enc     *json.Encoder
	baseDir string
}

func newCommandRecorder(path, baseDir string) (*commandRecorder, error) {
	f, err := os.Create(path)
	if err != nil {
		return nil, &replayError{message: fmt.Sprintf("command trace record: %v", err)}
	}
	return &commandRecorder{c: f, enc: json.NewEncoder(f), baseDir: baseDir}, nil
}

func (r *commandRecorder) Record(cmd *observedCmd, stdout, stderr, combined string, exitCode int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	dir := cmd.ctrl.resolveDir(cmd.Dir)
	return r.enc.Encode(recordedCommand{
		V:           2,
		Type:        "command",
		Argv:        append([]string(nil), cmd.Args...),
		Dir:         dir,
		DirRel:      taskfileRelativeDir(r.baseDir, dir),
		StdinDigest: cmd.stdinDigest,
		EnvDigest:   cmd.envDigest,
		Occurrence:  cmd.occurrence,
		Stdout:      stdout,
		Stderr:      stderr,
		Combined:    combined,
		Capture:     cmd.capture,
		ExitCode:    exitCode,
	})
}

func (r *commandRecorder) Close() error {
	if r == nil || r.c == nil {
		return nil
	}
	return r.c.Close()
}

type commandReplayer struct {
	baseDir  string
	mu       sync.Mutex
	entries  map[string][]recordedCommand
	consumed map[string]bool
	total    int
}

type replayError struct{ message string }

func (e *replayError) Error() string { return e.message }

type exitStatusError int

func (e exitStatusError) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

type commandIdentity struct {
	Argv        []string
	Dir         string
	StdinDigest string
	EnvDigest   string
	Occurrence  int
}

func newCommandReplayer(path, baseDir string) (*commandReplayer, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, &replayError{message: fmt.Sprintf("command trace replay: %v", err)}
	}
	defer f.Close()
	r := &commandReplayer{baseDir: filepath.Clean(baseDir), entries: map[string][]recordedCommand{}, consumed: map[string]bool{}}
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
			return nil, &replayError{message: fmt.Sprintf("%s:%d: invalid command trace: %v", path, line, err)}
		}
		if rec.Type != "command" || (rec.V != 1 && rec.V != 2) {
			return nil, &replayError{message: fmt.Sprintf("%s:%d: unsupported command trace entry", path, line)}
		}
		if err := resolveRecordedDir(r.baseDir, &rec); err != nil {
			return nil, &replayError{message: fmt.Sprintf("%s:%d: invalid command trace dir_rel: %v", path, line, err)}
		}
		key := commandTraceKey(rec.Argv, rec.Dir, rec.StdinDigest, rec.EnvDigest)
		if rec.V == 1 {
			rec.Occurrence = len(r.entries[key]) + 1
		}
		if rec.Occurrence < 1 {
			return nil, &replayError{message: fmt.Sprintf("%s:%d: command trace occurrence must be positive", path, line)}
		}
		identity := commandConsumedKey(commandIdentity{Argv: rec.Argv, Dir: rec.Dir, StdinDigest: rec.StdinDigest, EnvDigest: rec.EnvDigest, Occurrence: rec.Occurrence})
		for _, existing := range r.entries[key] {
			if commandConsumedKey(commandIdentity{Argv: existing.Argv, Dir: existing.Dir, StdinDigest: existing.StdinDigest, EnvDigest: existing.EnvDigest, Occurrence: existing.Occurrence}) == identity {
				return nil, &replayError{message: fmt.Sprintf("%s:%d: duplicate command trace occurrence", path, line)}
			}
		}
		r.entries[key] = append(r.entries[key], rec)
		r.total++
	}
	if err := scanner.Err(); err != nil {
		return nil, &replayError{message: fmt.Sprintf("command trace replay: %v", err)}
	}
	return r, nil
}

func (r *commandReplayer) Lookup(id commandIdentity) (recordedCommand, error) {
	key := commandTraceKey(id.Argv, id.Dir, id.StdinDigest, id.EnvDigest)
	consumedKey := commandConsumedKey(id)
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, rec := range r.entries[key] {
		if rec.Occurrence == id.Occurrence {
			r.consumed[consumedKey] = true
			return rec, nil
		}
	}
	return recordedCommand{}, &replayError{message: fmt.Sprintf("command replay unmatched: argv=%q dir=%q occurrence=%d", id.Argv, id.Dir, id.Occurrence)}
}

func (r *commandReplayer) ValidateConsumed() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.consumed) == r.total {
		return nil
	}
	keys := make([]string, 0, len(r.entries))
	for key := range r.entries {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		for _, rec := range r.entries[key] {
			id := commandConsumedKey(commandIdentity{Argv: rec.Argv, Dir: rec.Dir, StdinDigest: rec.StdinDigest, EnvDigest: rec.EnvDigest, Occurrence: rec.Occurrence})
			if !r.consumed[id] {
				return &replayError{message: fmt.Sprintf("command replay unconsumed fixture entry: argv=%q dir=%q occurrence=%d", rec.Argv, rec.Dir, rec.Occurrence)}
			}
		}
	}
	return &replayError{message: "command replay fixture consumption mismatch"}
}

func commandTraceKey(argv []string, dir, stdinDigest, envDigest string) string {
	b, _ := json.Marshal(struct {
		Argv        []string `json:"argv"`
		Dir         string   `json:"dir"`
		StdinDigest string   `json:"stdin_digest,omitempty"`
		EnvDigest   string   `json:"env_digest,omitempty"`
	}{Argv: argv, Dir: dir, StdinDigest: stdinDigest, EnvDigest: envDigest})
	return string(b)
}

func commandConsumedKey(id commandIdentity) string {
	b, _ := json.Marshal(struct {
		Argv        []string `json:"argv"`
		Dir         string   `json:"dir"`
		StdinDigest string   `json:"stdin_digest,omitempty"`
		EnvDigest   string   `json:"env_digest,omitempty"`
		Occurrence  int      `json:"occurrence"`
	}{Argv: id.Argv, Dir: id.Dir, StdinDigest: id.StdinDigest, EnvDigest: id.EnvDigest, Occurrence: id.Occurrence})
	return string(b)
}

func exitCodeOf(err error) (int, bool) {
	if err == nil {
		return 0, true
	}
	if ee, ok := errors.AsType[*exec.ExitError](err); ok {
		return ee.ExitCode(), true
	}
	return -1, false
}

func taskfileRelativeDir(baseDir, resolvedDir string) string {
	rel, err := filepath.Rel(filepath.Clean(baseDir), filepath.Clean(resolvedDir))
	if err != nil {
		return ""
	}
	if rel == "." {
		return "."
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	return filepath.ToSlash(rel)
}

func resolveRecordedDir(baseDir string, rec *recordedCommand) error {
	if rec.DirRel == "" {
		return nil
	}
	rel := filepath.Clean(filepath.FromSlash(rec.DirRel))
	if filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("must be a taskfile-relative path, got %q", rec.DirRel)
	}
	resolved := filepath.Clean(filepath.Join(baseDir, rel))
	recorded := filepath.Clean(rec.Dir)
	if relToRecorded, err := filepath.Rel(resolved, recorded); err == nil && relToRecorded == "." {
		rec.Dir = recorded
	} else {
		rec.Dir = resolved
	}
	return nil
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
