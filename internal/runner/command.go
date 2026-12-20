package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/podhmo/minigo/runtime"
	"github.com/podhmo/zuru/internal/events"
)

type commandController struct {
	emitter   *events.Emitter
	ctx       context.Context
	dir       string
	dryRun    bool
	recorder  *commandRecorder
	replayer  *commandReplayer
	recordErr error

	stdout *outputFacade
	stderr *outputFacade

	mu          sync.Mutex
	count       int
	occurrences map[string]int
}

func (c *commandController) Count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.count
}

func (c *commandController) increment() {
	c.mu.Lock()
	c.count++
	c.mu.Unlock()
}

func (c *commandController) resolveDir(dir string) string {
	if dir == "" {
		return filepath.Clean(c.dir)
	}
	if filepath.IsAbs(dir) {
		return filepath.Clean(dir)
	}
	return filepath.Clean(filepath.Join(c.dir, dir))
}

func (c *commandController) displayDir(dir string) string {
	if dir == "" {
		return "."
	}
	return dir
}

type commandStreamWriter struct {
	emitter      *events.Emitter
	spanID       string
	parentSpanID string
	task         string
	stream       string
	forward      io.Writer

	mu      sync.Mutex
	pending string
	bytes   int64
}

func (w *commandStreamWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	w.bytes += int64(len(p))
	w.pending += string(p)
	for {
		i := strings.IndexByte(w.pending, '\n')
		if i < 0 {
			break
		}
		line := w.pending[:i]
		w.pending = w.pending[i+1:]
		w.emitLocked(line)
	}
	w.mu.Unlock()
	if w.forward != nil {
		return w.forward.Write(p)
	}
	return len(p), nil
}

func (w *commandStreamWriter) emitLocked(text string) {
	w.emitter.EmitContext("cmd."+w.stream, w.spanID, w.parentSpanID, w.task, map[string]any{"stream": w.stream, "text": text})
}

func (w *commandStreamWriter) flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.pending != "" {
		w.emitLocked(w.pending)
		w.pending = ""
	}
}

func (w *commandStreamWriter) byteCount() int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.bytes
}

type observedCmd struct {
	Path   string
	Args   []string
	Env    []string
	Dir    string
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer

	ctrl         *commandController
	ctx          context.Context
	finishCtx    context.CancelFunc
	spanID       string
	parentSpanID string
	task         string
	cmd          *exec.Cmd

	mu            sync.Mutex
	started       bool
	ended         bool
	outW          *commandStreamWriter
	errW          *commandStreamWriter
	start         time.Time
	recOut        *syncBuffer
	recErr        *syncBuffer
	recCombined   *syncBuffer
	capture       string
	replay        *recordedCommand
	replayErr     error
	replayWritten bool
	stdinDigest   string
	envDigest     string
	occurrence    int
	keyReady      bool
}

func (c *commandController) newObserved(argv []string, ctx context.Context, inv invocation) *observedCmd {
	if len(argv) == 0 {
		return nil
	}
	spanID := c.emitter.NewSpanID()
	ctx, finishCtx := c.commandContext(ctx)
	return &observedCmd{
		Path:         argv[0],
		Args:         append([]string(nil), argv...),
		ctrl:         c,
		ctx:          ctx,
		finishCtx:    finishCtx,
		spanID:       spanID,
		parentSpanID: inv.spanID,
		task:         inv.task,
	}
}

func (c *commandController) commandContext(scriptCtx context.Context) (context.Context, context.CancelFunc) {
	noop := func() {}
	base := c.ctx
	if base == nil {
		if scriptCtx == nil {
			return context.Background(), noop
		}
		return scriptCtx, noop
	}
	if scriptCtx == nil {
		return base, noop
	}
	ctx, cancel := context.WithCancel(scriptCtx)
	stop := context.AfterFunc(base, cancel)
	return ctx, func() {
		stop()
		cancel()
	}
}

func (c *observedCmd) prepare() *exec.Cmd {
	var cmd *exec.Cmd
	if c.ctx != nil {
		cmd = exec.CommandContext(c.ctx, c.Args[0], c.Args[1:]...)
	} else {
		cmd = exec.Command(c.Args[0], c.Args[1:]...)
	}
	setupProcessGroup(cmd)
	cmd.Cancel = func() error { return killProcessTree(cmd) }
	cmd.Dir = c.ctrl.resolveDir(c.Dir)
	cmd.Env = c.Env
	cmd.Stdin = c.Stdin
	c.recOut = newSyncBuffer(c.ctrl.recorder != nil)
	c.recErr = newSyncBuffer(c.ctrl.recorder != nil)
	cmd.Stdout = captureWriter(c.wrapStream(c.Stdout, "stdout"), c.recOut)
	cmd.Stderr = captureWriter(c.wrapStream(c.Stderr, "stderr"), c.recErr)
	return cmd
}

func (c *observedCmd) wrapStream(w io.Writer, stream string) io.Writer {
	if w == nil {
		return nil
	}
	sw := &commandStreamWriter{emitter: c.ctrl.emitter, spanID: c.spanID, parentSpanID: c.parentSpanID, task: c.task, stream: stream}
	if _, external := w.(*outputFacade); !external {
		sw.forward = w
	}
	if stream == "stdout" {
		c.outW = sw
	} else {
		c.errW = sw
	}
	return sw
}

func (c *observedCmd) emitStart(capture string) error {
	c.capture = capture
	c.ctrl.increment()
	c.start = time.Now()
	c.ctrl.emitter.EmitContext("cmd.start", c.spanID, c.parentSpanID, c.task, map[string]any{
		"argv":         append([]string(nil), c.Args...),
		"dir":          c.ctrl.displayDir(c.Dir),
		"capture":      capture,
		"dry_run":      c.ctrl.dryRun,
		"command_mode": c.ctrl.mode(),
	})
	return c.prepareKey()
}

func (c *commandController) noteRecordError(err error) {
	if err == nil {
		return
	}
	c.mu.Lock()
	if c.recordErr == nil {
		c.recordErr = err
	}
	c.mu.Unlock()
}

func (c *commandController) traceErr() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.recordErr
}

func (c *commandController) mode() string {
	if c.recorder != nil {
		return "record"
	}
	if c.replayer != nil {
		return "replay"
	}
	return "real"
}

func (c *commandController) nextOccurrence(key string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.occurrences == nil {
		c.occurrences = map[string]int{}
	}
	c.occurrences[key]++
	return c.occurrences[key]
}

func (c *observedCmd) prepareKey() error {
	if c.keyReady {
		return nil
	}
	c.keyReady = true
	if c.ctrl.recorder == nil && c.ctrl.replayer == nil {
		return nil
	}
	stdinDigest, err := stdinDigest(c.Stdin)
	if err != nil {
		return &replayError{message: err.Error()}
	}
	c.stdinDigest = stdinDigest
	c.envDigest = explicitEnvDigest(c.Env)
	key := commandTraceKey(c.Args, c.ctrl.resolveDir(c.Dir), c.stdinDigest, c.envDigest)
	c.occurrence = c.ctrl.nextOccurrence(key)
	return nil
}

func (c *observedCmd) identity() commandIdentity {
	return commandIdentity{
		Argv:        append([]string(nil), c.Args...),
		Dir:         c.ctrl.resolveDir(c.Dir),
		StdinDigest: c.stdinDigest,
		EnvDigest:   c.envDigest,
		Occurrence:  c.occurrence,
	}
}

func (c *observedCmd) emitEnd(err error, stdoutBytes int64) {
	if c.finishCtx != nil {
		c.finishCtx()
	}
	c.mu.Lock()
	if c.ended {
		c.mu.Unlock()
		return
	}
	c.ended = true
	c.mu.Unlock()
	if c.ctrl.recorder != nil && !c.ctrl.dryRun {
		if code, completed := exitCodeOf(err); completed {
			var out, errout, combined string
			if c.recOut != nil {
				out = c.recOut.String()
			}
			if c.recErr != nil {
				errout = c.recErr.String()
			}
			if c.recCombined != nil {
				combined = c.recCombined.String()
			}
			c.ctrl.noteRecordError(c.ctrl.recorder.Record(c, out, errout, combined, code))
		}
	}
	if c.outW != nil {
		c.outW.flush()
		stdoutBytes = c.outW.byteCount()
	}
	var stderrBytes int64
	if c.errW != nil {
		c.errW.flush()
		stderrBytes = c.errW.byteCount()
	}
	if c.recOut != nil {
		stdoutBytes = c.recOut.Len()
	}
	if c.recErr != nil {
		stderrBytes = c.recErr.Len()
	}
	status := "ok"
	cancelled := c.cancelled()
	if c.ctrl.dryRun {
		status = "skipped"
	} else if err != nil {
		status = "error"
	}
	if cancelled && !c.ctrl.dryRun {
		status = "cancelled"
	}
	data := map[string]any{
		"status":       status,
		"duration_ms":  events.DurationMS(c.start),
		"stdout_bytes": stdoutBytes,
		"stderr_bytes": stderrBytes,
	}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			data["exit_code"] = ee.ExitCode()
		}
		if c.replay != nil {
			data["exit_code"] = c.replay.ExitCode
		}
		kind := "command"
		if cancelled {
			kind = "cancelled"
		}
		var re *replayError
		if errors.As(err, &re) {
			kind = "replay"
		}
		for k, v := range events.ErrorData(kind, strings.Join(c.Args, " "), err) {
			data[k] = v
		}
	} else if !c.ctrl.dryRun {
		data["exit_code"] = 0
	}
	c.ctrl.emitter.EmitContext("cmd.end", c.spanID, c.parentSpanID, c.task, data)
}

func (c *observedCmd) lookupReplay() error {
	rec, err := c.ctrl.replayer.Lookup(c.identity())
	if err != nil {
		return err
	}
	c.replay = &rec
	c.replayErr = replayCommandError(rec)
	c.recOut = newSyncBuffer(true)
	c.recErr = newSyncBuffer(true)
	_, _ = c.recOut.Write([]byte(rec.Stdout))
	_, _ = c.recErr.Write([]byte(rec.Stderr))
	return nil
}

func (c *observedCmd) writeReplayOutput(exposeStdout bool) {
	if c.replay == nil || c.replayWritten {
		return
	}
	c.replayWritten = true
	if exposeStdout && c.Stdout != nil && c.replay.Stdout != "" {
		_, _ = c.wrapStream(c.Stdout, "stdout").Write([]byte(c.replay.Stdout))
	}
	if c.Stderr != nil && c.replay.Stderr != "" {
		_, _ = c.wrapStream(c.Stderr, "stderr").Write([]byte(c.replay.Stderr))
	}
}

func (c *observedCmd) cancelled() bool {
	if c.ctrl.ctx != nil && c.ctrl.ctx.Err() != nil {
		return true
	}
	return c.ctx != nil && c.ctx.Err() != nil
}

func (c *observedCmd) Run() error {
	c.mu.Lock()
	if c.started {
		c.mu.Unlock()
		return errors.New("exec: already started")
	}
	c.started = true
	c.mu.Unlock()
	if err := c.emitStart(""); err != nil {
		c.emitEnd(err, 0)
		return err
	}
	if c.ctrl.dryRun {
		c.emitEnd(nil, 0)
		return nil
	}
	if c.ctrl.replayer != nil {
		if err := c.lookupReplay(); err != nil {
			c.emitEnd(err, 0)
			return err
		}
		c.writeReplayOutput(true)
		c.emitEnd(c.replayErr, 0)
		return c.replayErr
	}
	cmd := c.prepare()
	err := cmd.Run()
	c.emitEnd(err, 0)
	return exitErr(err, strings.Join(c.Args, " "))
}

func (c *observedCmd) Start() error {
	c.mu.Lock()
	if c.started {
		c.mu.Unlock()
		return errors.New("exec: already started")
	}
	c.started = true
	c.mu.Unlock()
	if err := c.emitStart(""); err != nil {
		c.emitEnd(err, 0)
		return err
	}
	if c.ctrl.dryRun {
		c.emitEnd(nil, 0)
		return nil
	}
	if c.ctrl.replayer != nil {
		if err := c.lookupReplay(); err != nil {
			c.emitEnd(err, 0)
			return err
		}
		c.writeReplayOutput(true)
		return nil
	}
	cmd := c.prepare()
	if err := cmd.Start(); err != nil {
		c.emitEnd(err, 0)
		return err
	}
	c.cmd = cmd
	return nil
}

func (c *observedCmd) Wait() error {
	if c.ctrl.dryRun {
		if !c.started {
			return errors.New("exec: not started")
		}
		return nil
	}
	if c.ctrl.replayer != nil {
		if c.replay == nil {
			return errors.New("exec: not started")
		}
		c.writeReplayOutput(true)
		c.emitEnd(c.replayErr, 0)
		return c.replayErr
	}
	if c.cmd == nil {
		return errors.New("exec: not started")
	}
	err := c.cmd.Wait()
	c.emitEnd(err, 0)
	return exitErr(err, strings.Join(c.Args, " "))
}

func (c *observedCmd) Output() ([]byte, error) {
	if c.Stdout != nil {
		return nil, errors.New("exec: Stdout already set")
	}
	c.mu.Lock()
	if c.started {
		c.mu.Unlock()
		return nil, errors.New("exec: already started")
	}
	c.started = true
	c.mu.Unlock()
	if err := c.emitStart("stdout"); err != nil {
		c.emitEnd(err, 0)
		return nil, err
	}
	if c.ctrl.dryRun {
		c.emitEnd(nil, 0)
		return []byte{}, nil
	}
	if c.ctrl.replayer != nil {
		if err := c.lookupReplay(); err != nil {
			c.emitEnd(err, 0)
			return nil, err
		}
		c.writeReplayOutput(false)
		c.emitEnd(c.replayErr, 0)
		return []byte(c.replay.Stdout), c.replayErr
	}
	cmd := c.prepare()
	var out bytes.Buffer
	cmd.Stdout = captureWriter(&out, c.recOut)
	err := cmd.Run()
	c.emitEnd(err, int64(out.Len()))
	return out.Bytes(), exitErr(err, strings.Join(c.Args, " "))
}

func (c *observedCmd) CombinedOutput() ([]byte, error) {
	if c.Stdout != nil {
		return nil, errors.New("exec: Stdout already set")
	}
	if c.Stderr != nil {
		return nil, errors.New("exec: Stderr already set")
	}
	c.mu.Lock()
	if c.started {
		c.mu.Unlock()
		return nil, errors.New("exec: already started")
	}
	c.started = true
	c.mu.Unlock()
	if err := c.emitStart("combined"); err != nil {
		c.emitEnd(err, 0)
		return nil, err
	}
	if c.ctrl.dryRun {
		c.emitEnd(nil, 0)
		return []byte{}, nil
	}
	if c.ctrl.replayer != nil {
		if err := c.lookupReplay(); err != nil {
			c.emitEnd(err, 0)
			return nil, err
		}
		c.writeReplayOutput(false)
		c.emitEnd(c.replayErr, 0)
		if c.replay.Combined != "" {
			return []byte(c.replay.Combined), c.replayErr
		}
		return []byte(c.replay.Stdout + c.replay.Stderr), c.replayErr
	}
	cmd := c.prepare()
	out := newSyncBuffer(true)
	c.recCombined = newSyncBuffer(c.ctrl.recorder != nil)
	mu := &sync.Mutex{}
	cmd.Stdout = &lockedMultiWriter{mu: mu, writers: []io.Writer{c.recCombined, c.recOut, out}}
	cmd.Stderr = &lockedMultiWriter{mu: mu, writers: []io.Writer{c.recCombined, c.recErr, out}}
	err := cmd.Run()
	combined := out.String()
	c.emitEnd(err, int64(len(combined)))
	return []byte(combined), exitErr(err, strings.Join(c.Args, " "))
}

func (c *observedCmd) String() string        { return strings.Join(c.Args, " ") }
func (c *observedCmd) APIType() reflect.Type { return reflect.TypeFor[*exec.Cmd]() }
func (c *observedCmd) Environ() []string {
	if c.Env != nil {
		return c.Env
	}
	return os.Environ()
}

func exitErr(err error, label string) error {
	if err == nil {
		return nil
	}
	return &commandError{op: label, err: err}
}

func runtimeStrings(args []runtime.Value) ([]string, error) {
	out := make([]string, len(args))
	for i, a := range args {
		s, ok := strVal(unwrapValue(a))
		if !ok {
			return nil, fmt.Errorf("arg %d must be a string, got %s", i+1, kindOf(a))
		}
		out[i] = s
	}
	return out, nil
}

func runtimeContext(v runtime.Value) (context.Context, error) {
	v = unwrapValue(v)
	if g, ok := v.(*runtime.GoValue); ok {
		v = g.V
	}
	if c, ok := v.(context.Context); ok {
		return c, nil
	}
	return nil, fmt.Errorf("not a context.Context: %T", v)
}

func unwrapValue(v runtime.Value) runtime.Value {
	if n, ok := v.(*runtime.Named); ok {
		return n.V
	}
	return v
}
