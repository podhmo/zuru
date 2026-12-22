package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	zuruevents "github.com/podhmo/zuru/internal/events"
	"github.com/podhmo/zuru/internal/runner"
)

var version = "dev"

type eventLogFile interface {
	io.Writer
	io.Closer
	Name() string
}

var createRunRecord = func(dir, runID string) (eventLogFile, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("stat taskfile directory: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("taskfile directory %q is not a directory", dir)
	}
	root := filepath.Join(dir, ".zuru", "runs")
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	gitignorePath := filepath.Join(root, ".gitignore")
	if _, err := os.Stat(gitignorePath); os.IsNotExist(err) {
		if err := os.WriteFile(gitignorePath, []byte("*\n"), 0644); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	return os.OpenFile(filepath.Join(root, runID+".jsonl"), os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0600)
}

type eventMirror struct {
	runRecord    eventLogFile
	runRecordErr error
	digest       *failureDigestCollector
}

func (m *eventMirror) Write(p []byte) (int, error) {
	m.digest.observe(p)
	var first error
	if m.runRecord != nil {
		if err := writeEventLog(m.runRecord, p); err != nil {
			if m.runRecordErr == nil {
				m.runRecordErr = err
			}
			if first == nil {
				first = err
			}
		}
	}
	return len(p), first
}

func writeEventLog(w io.Writer, p []byte) error {
	n, err := w.Write(p)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	return err
}

const (
	failureDigestStderrLines    = 3
	failureDigestLineBytes      = 512
	failureDigestMaxBytes       = 8192
	failureDigestTruncationMark = "… [truncated]"
)

type failureDigestSpan struct {
	parent       string
	openChildren int
	ended        bool
}

type failureDigestCollector struct {
	spans        map[string]*failureDigestSpan
	stderrBySpan map[string][]string
	failures     []map[string]any
}

type failureDigestResult struct {
	entries        []map[string]any
	omittedEntries int
}

func newFailureDigestCollector() *failureDigestCollector {
	return &failureDigestCollector{
		spans:        map[string]*failureDigestSpan{},
		stderrBySpan: map[string][]string{},
	}
}

func (c *failureDigestCollector) observe(p []byte) {
	if c == nil {
		return
	}
	var ev struct {
		Type         string         `json:"type"`
		SpanID       string         `json:"span_id"`
		ParentSpanID string         `json:"parent_span_id"`
		Task         string         `json:"task"`
		Data         map[string]any `json:"data"`
	}
	if err := json.Unmarshal(p, &ev); err != nil {
		return
	}
	c.registerSpan(ev.SpanID, ev.ParentSpanID)
	switch ev.Type {
	case "cmd.stderr":
		text, ok := ev.Data["text"].(string)
		if ok {
			c.addStderr(ev.SpanID, text)
		}
	case "effect.end":
		c.closeSpan(ev.SpanID)
	case "task.end", "cmd.end":
		if status, _ := ev.Data["status"].(string); status == "error" {
			entryType := "task"
			if ev.Type == "cmd.end" {
				entryType = "command"
			}
			entry := map[string]any{
				"type":        entryType,
				"span_id":     ev.SpanID,
				"stderr_tail": copyStringLines(c.stderrBySpan[ev.SpanID]),
			}
			if ev.Task != "" {
				entry["task"] = ev.Task
			}
			c.failures = append(c.failures, entry)
		}
		c.closeSpan(ev.SpanID)
	}
}

func (c *failureDigestCollector) registerSpan(spanID, parentID string) {
	if spanID == "" {
		return
	}
	if _, ok := c.spans[spanID]; ok {
		return
	}
	c.spans[spanID] = &failureDigestSpan{parent: parentID}
	if parentID == "" {
		return
	}
	parent, ok := c.spans[parentID]
	if !ok {
		parent = &failureDigestSpan{}
		c.spans[parentID] = parent
	}
	parent.openChildren++
}

func (c *failureDigestCollector) closeSpan(spanID string) {
	span, ok := c.spans[spanID]
	if !ok {
		return
	}
	span.ended = true
	c.pruneSpans(spanID)
}

func (c *failureDigestCollector) pruneSpans(spanID string) {
	for spanID != "" {
		span, ok := c.spans[spanID]
		if !ok || !span.ended || span.openChildren != 0 {
			return
		}
		parentID := span.parent
		delete(c.spans, spanID)
		delete(c.stderrBySpan, spanID)
		parent, ok := c.spans[parentID]
		if !ok {
			return
		}
		parent.openChildren--
		spanID = parentID
	}
}

func (c *failureDigestCollector) addStderr(spanID, text string) {
	text = truncateFailureDigestLine(text)
	seen := map[string]bool{}
	for id := spanID; id != "" && !seen[id]; id = c.parentSpan(id) {
		seen[id] = true
		lines := append(c.stderrBySpan[id], text)
		if len(lines) > failureDigestStderrLines {
			lines = append([]string(nil), lines[len(lines)-failureDigestStderrLines:]...)
		}
		c.stderrBySpan[id] = lines
	}
}

func truncateFailureDigestLine(text string) string {
	if len(text) <= failureDigestLineBytes {
		return text
	}
	cut := failureDigestLineBytes
	for cut > 0 && cut < len(text) && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + failureDigestTruncationMark
}

func (c *failureDigestCollector) parentSpan(spanID string) string {
	span, ok := c.spans[spanID]
	if !ok {
		return ""
	}
	return span.parent
}

func copyStringLines(lines []string) []string {
	return append([]string{}, lines...)
}

func (c *failureDigestCollector) entries() []map[string]any {
	if c == nil || len(c.failures) == 0 {
		return nil
	}
	out := make([]map[string]any, len(c.failures))
	for i, entry := range c.failures {
		copied := make(map[string]any, len(entry))
		for k, v := range entry {
			copied[k] = v
		}
		if tail, ok := entry["stderr_tail"].([]string); ok {
			copied["stderr_tail"] = copyStringLines(tail)
		}
		out[i] = copied
	}
	return out
}

func (c *failureDigestCollector) digest() failureDigestResult {
	entries := c.entries()
	if len(entries) == 0 {
		return failureDigestResult{}
	}
	total := 2 // JSON array brackets.
	out := make([]map[string]any, 0, len(entries))
	omitted := 0
	for i, entry := range entries {
		encoded, err := json.Marshal(entry)
		if err != nil {
			omitted = len(entries) - i
			break
		}
		entryBytes := len(encoded)
		if len(out) != 0 {
			entryBytes++ // JSON comma.
		}
		if total+entryBytes > failureDigestMaxBytes {
			omitted = len(entries) - i
			break
		}
		out = append(out, entry)
		total += entryBytes
	}
	return failureDigestResult{entries: out, omittedEntries: omitted}
}

func (m *eventMirror) setRunRecord(f eventLogFile) {
	m.runRecord = f
	m.runRecordErr = nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(runMain(ctx, os.Args[1:], os.Stdout))
}

func runMain(ctx context.Context, argv []string, stdout io.Writer) (exitCode int) {
	exitCode = 3
	rawArgv := append([]string{}, argv...)
	argv, outputFormat, formatErr := resolveOutputFormat(argv, os.Getenv)
	emitter := zuruevents.NewEmitter(stdout)
	mirror := &eventMirror{}
	emitter.SetMirror(mirror)
	if formatErr == nil {
		emitter.SetFormat(outputFormat)
	}
	started := time.Now()
	var runRecord eventLogFile
	var runRecordPath string
	defer func() {
		if runRecord != nil {
			_ = runRecord.Close()
		}
	}()
	setupRunRecord := func(files []string) error {
		if runRecord != nil {
			return nil
		}
		if info, err := os.Stat(files[0]); err != nil || !info.Mode().IsRegular() {
			return nil
		}
		f, err := createRunRecord(taskfileDir(files[0]), emitter.RunID())
		if err != nil {
			return err
		}
		runRecord = f
		runRecordPath = f.Name()
		mirror.digest = newFailureDigestCollector()
		mirror.setRunRecord(f)
		return nil
	}
	finishRun := func(status string, code, taskStartedCount, taskInfoCount, commandCount int) int {
		runRecordIncomplete := false
		if err := mirror.runRecordErr; err != nil {
			runRecordIncomplete = true
			emitter.Emit("error", zuruevents.ErrorData("internal", "write run record", err))
			if code == 0 {
				status, code = "error", 3
			}
		}
		return emitRunEndWithArtifacts(emitter, started, status, code, taskStartedCount, taskInfoCount, commandCount, mirror.digest.digest(), runRecordPath, runRecordIncomplete, func(_ error, data map[string]any) {
			if mirror.runRecordErr != nil {
				data["run_record_incomplete"] = true
			}
			if code == 0 {
				data["status"] = "error"
				data["exit_code"] = 3
			}
		})
	}
	finishUsage := func(message string) int {
		emitRunStart(emitter, "usage", rawArgv, nil, nil, false)
		emitter.Emit("error", zuruevents.ErrorData("usage", "zuru", fmt.Errorf("%s", message)))
		return finishRun("error", 2, 0, 0, 0)
	}
	if formatErr != nil {
		if showCommandRequested(rawArgv) {
			emitShowError(stdout, zuruevents.FormatJSONL, "usage", "show", formatErr)
			return 2
		}
		emitRunStart(emitter, "usage", rawArgv, nil, nil, false)
		emitter.Emit("error", zuruevents.ErrorData("usage", "zuru", formatErr))
		return finishRun("error", 2, 0, 0, 0)
	}
	if len(argv) == 0 {
		return finishUsage("missing command; run 'zuru help' for usage")
	}
	cmd := argv[0]
	switch cmd {
	case "--help", "-h":
		cmd = "help"
	case "--version":
		cmd = "version"
	}
	switch cmd {
	case "list", "run", "doctor", "init", "version", "help", "show":
	default:
		return finishUsage("unknown command " + cmd)
	}
	if len(argv) == 2 && (argv[1] == "--help" || argv[1] == "-h") {
		writeHelp(stdout, false)
		return 0
	}

	opts, err := parseOptions(cmd, argv[1:])
	if err != nil {
		if cmd == "show" {
			emitShowError(stdout, outputFormat, "usage", cmd, err)
			return 2
		}
		quietRequested := cmd == "run" && hasQuietFlag(argv[1:])
		if quietRequested {
			emitter.SetFilter(quietEventFilter)
		}
		emitRunStart(emitter, cmd, rawArgv, nil, nil, false)
		emitter.Emit("error", zuruevents.ErrorData("usage", cmd, err))
		return finishRun("error", 2, 0, 0, 0)
	}
	if cmd == "help" {
		if len(argv) > 1 && argv[1] == "events" {
			schema, err := zuruevents.SchemaJSON()
			if err != nil {
				emitter.Emit("error", zuruevents.ErrorData("internal", "event schema", err))
				return 3
			}
			_, _ = stdout.Write(append(schema, '\n'))
			return 0
		}
		writeHelp(stdout, opts.longHelp)
		return 0
	}
	if cmd == "show" {
		return runShow(stdout, opts, outputFormat)
	}
	if opts.quiet {
		emitter.SetFilter(quietEventFilter)
	}
	if cmd == "run" && opts.hasRerunFailed {
		sourcePath, err := resolveRunRecord(taskfileDir(opts.files[0]), opts.rerunFailed)
		if err != nil {
			emitRunStart(emitter, cmd, rawArgv, opts.files, opts.tasks, opts.dryRun)
			emitter.Emit("error", zuruevents.ErrorData("usage", cmd, err))
			return finishRun("error", 2, 0, 0, 0)
		}
		plan, err := scanRerunPlan(sourcePath)
		if err != nil {
			emitRunStart(emitter, cmd, rawArgv, opts.files, opts.tasks, opts.dryRun)
			emitter.Emit("error", zuruevents.ErrorData("load", sourcePath, err))
			return finishRun("error", 1, 0, 0, 0)
		}
		opts.tasks = plan.specs
		if !opts.filesExplicit && len(plan.files) != 0 {
			opts.files = plan.files
		}
	}
	var runRecordSetupErr error
	if cmd == "run" {
		runRecordSetupErr = setupRunRecord(opts.files)
	}
	if runRecordSetupErr != nil {
		emitRunStart(emitter, cmd, rawArgv, opts.files, opts.tasks, opts.dryRun)
		emitter.Emit("error", zuruevents.ErrorData("internal", "create run record", runRecordSetupErr))
		return finishRun("error", 3, 0, 0, 0)
	}
	emitRunStart(emitter, cmd, rawArgv, opts.files, opts.tasks, opts.dryRun)

	status := "ok"
	code := 0
	taskStartedCount := 0
	taskInfoCount := 0
	commandCount := 0
	switch cmd {
	case "version":
		data := map[string]any{"minigo": minigoVersion(), "go": runtime.Version()}
		addZuruVersionFields(data)
		emitter.Emit("version", data)
	case "doctor":
		code = runDoctor(ctx, emitter, opts.files)
		if code != 0 {
			status = "error"
		}
	case "init":
		code = runInit(emitter, opts.files[0])
		if code != 0 {
			status = "error"
		}
	case "list", "run":
		if cmd == "run" && opts.hasRerunFailed && len(opts.tasks) == 0 {
			break
		}
		r, err := runner.New(ctx, emitter, runner.Config{Files: opts.files, DryRun: opts.dryRun, TraceEffects: opts.traceEffects, RecordCommands: opts.recordCommands, ReplayCommands: opts.replayCommands})
		if err != nil {
			kind, trapCode := runner.ClassifyError(ctx, err, "load")
			emitter.Emit("error", zuruevents.ErrorDataWithTrap(kind, strings.Join(opts.files, ","), err, trapCode))
			status, code = "error", 1
			if kind == "internal" {
				code = 3
			}
			break
		}
		if cmd == "list" {
			for _, info := range r.Tasks() {
				taskInfoCount++
				emitter.Emit("task.info", info)
			}
			break
		}
		specs := opts.tasks
		if len(specs) == 0 && !opts.hasRerunFailed {
			specs = []runner.TaskSpec{{Name: "Default", Args: []any{}}}
		}
		var runErr error
		if opts.hasRerunFailed {
			runErr = r.ValidateTasks(specs)
		}
		if runErr == nil {
			runErr = r.RunTasks(ctx, specs)
		}
		closeErr := r.Close()
		if runErr != nil {
			kind, trapCode := runner.ClassifyError(ctx, runErr, "task")
			status, code = "error", 1
			switch kind {
			case "usage":
				code = 2
			case "cancelled":
				status, code = "cancelled", 130
			case "internal":
				code = 3
			}
			emitter.Emit("error", zuruevents.ErrorDataWithTrap(kind, "", runErr, trapCode))
		} else if closeErr != nil {
			emitter.Emit("error", zuruevents.ErrorData("replay", opts.recordCommands+opts.replayCommands, closeErr))
			status, code = "error", 1
		}
		taskStartedCount = r.RunCount()
		commandCount = r.CommandCount()
	}
	return finishRun(status, code, taskStartedCount, taskInfoCount, commandCount)
}

func showCommandRequested(args []string) bool {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--format" {
			i++
			continue
		}
		if strings.HasPrefix(arg, "--format=") {
			continue
		}
		return arg == "show"
	}
	return false
}

func resolveOutputFormat(args []string, getenv func(string) string) ([]string, zuruevents.Format, error) {
	out := make([]string, 0, len(args))
	value := ""
	hasValue := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a != "--format" && !strings.HasPrefix(a, "--format=") {
			out = append(out, a)
			continue
		}
		v, err := optionValue(args, &i, a, "--format")
		if err != nil {
			return args, zuruevents.FormatJSONL, err
		}
		if hasValue {
			return args, zuruevents.FormatJSONL, fmt.Errorf("--format cannot be repeated")
		}
		hasValue = true
		value = v
	}
	if hasValue {
		format, err := zuruevents.ParseFormat(value)
		if err != nil {
			return args, zuruevents.FormatJSONL, fmt.Errorf("invalid --format: %w", err)
		}
		return out, format, nil
	}
	envValue := getenv("ZURU_REPORT_FORMAT")
	if envValue == "" {
		return out, zuruevents.FormatJSONL, nil
	}
	format, err := zuruevents.ParseFormat(envValue)
	if err != nil {
		return args, zuruevents.FormatJSONL, fmt.Errorf("invalid ZURU_REPORT_FORMAT: %w", err)
	}
	return out, format, nil
}

func writeHelp(w io.Writer, long bool) {
	text := helpText(long)
	_, _ = io.WriteString(w, text)
	if !strings.HasSuffix(text, "\n") {
		_, _ = io.WriteString(w, "\n")
	}
}

type cliOptions struct {
	files          []string
	filesExplicit  bool
	longHelp       bool
	tasks          []runner.TaskSpec
	positionals    []string
	dryRun         bool
	quiet          bool
	traceEffects   bool
	recordCommands string
	replayCommands string
	showTask       string
	hasShowTask    bool
	showFailed     bool
	rerunFailed    string
	hasRerunFailed bool
}

func parseOptions(cmd string, args []string) (cliOptions, error) {
	var opts cliOptions
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--long":
			if cmd != "help" {
				return opts, fmt.Errorf("--long is only valid for help")
			}
			opts.longHelp = true
		case a == "--quiet" || a == "-q":
			if cmd != "run" {
				return opts, fmt.Errorf("--quiet is only valid for run")
			}
			opts.quiet = true
		case a == "--dry-run":
			if cmd != "run" {
				return opts, fmt.Errorf("--dry-run is only valid for run")
			}
			opts.dryRun = true
		case a == "--trace-effects":
			if cmd != "run" {
				return opts, fmt.Errorf("--trace-effects is only valid for run")
			}
			opts.traceEffects = true
		case a == "--failed":
			if cmd != "show" {
				return opts, fmt.Errorf("--failed is only valid for show")
			}
			opts.showFailed = true
		case a == "--rerun-failed" || strings.HasPrefix(a, "--rerun-failed="):
			if cmd != "run" {
				return opts, fmt.Errorf("--rerun-failed is only valid for run")
			}
			if opts.hasRerunFailed {
				return opts, fmt.Errorf("--rerun-failed cannot be repeated")
			}
			v, err := optionValue(args, &i, a, "--rerun-failed")
			if err != nil {
				return opts, err
			}
			if v == "" {
				return opts, fmt.Errorf("--rerun-failed needs a value")
			}
			opts.rerunFailed = v
			opts.hasRerunFailed = true
		case a == "--task" || strings.HasPrefix(a, "--task="):
			if cmd != "show" {
				return opts, fmt.Errorf("--task is only valid for show")
			}
			if opts.hasShowTask {
				return opts, fmt.Errorf("--task cannot be repeated")
			}
			v, err := optionValue(args, &i, a, "--task")
			if err != nil {
				return opts, err
			}
			opts.showTask = v
			opts.hasShowTask = true
		case a == "-f" || strings.HasPrefix(a, "-f="):
			if cmd != "list" && cmd != "run" && cmd != "doctor" && cmd != "init" && cmd != "show" {
				return opts, fmt.Errorf("-f is only valid for list/run/doctor/init/show")
			}
			var v string
			if a == "-f" {
				i++
				if i >= len(args) {
					return opts, fmt.Errorf("-f needs a value")
				}
				v = args[i]
			} else {
				v = strings.TrimPrefix(a, "-f=")
			}
			opts.files = append(opts.files, v)
			opts.filesExplicit = true
		case a == "--task-json" || strings.HasPrefix(a, "--task-json="):
			if cmd != "run" {
				return opts, fmt.Errorf("--task-json is only valid for run")
			}
			var v string
			if a == "--task-json" {
				i++
				if i >= len(args) {
					return opts, fmt.Errorf("--task-json needs a value")
				}
				v = args[i]
			} else {
				v = strings.TrimPrefix(a, "--task-json=")
			}
			spec, err := parseTaskJSON(v)
			if err != nil {
				return opts, fmt.Errorf("invalid --task-json: %w", err)
			}
			opts.tasks = append(opts.tasks, spec)
		case a == "--record-commands" || strings.HasPrefix(a, "--record-commands="):
			if cmd != "run" {
				return opts, fmt.Errorf("--record-commands is only valid for run")
			}
			v, err := optionValue(args, &i, a, "--record-commands")
			if err != nil {
				return opts, err
			}
			opts.recordCommands = v
		case a == "--replay-commands" || strings.HasPrefix(a, "--replay-commands="):
			if cmd != "run" {
				return opts, fmt.Errorf("--replay-commands is only valid for run")
			}
			v, err := optionValue(args, &i, a, "--replay-commands")
			if err != nil {
				return opts, err
			}
			opts.replayCommands = v
		case strings.HasPrefix(a, "-"):
			return opts, fmt.Errorf("unknown flag %s", a)
		default:
			opts.positionals = append(opts.positionals, a)
			if cmd == "run" {
				name, targs := a, []string(nil)
				if before, after, ok := strings.Cut(a, ":"); ok {
					name, targs = before, strings.Split(after, ",")
				}
				args := make([]any, len(targs))
				for i, arg := range targs {
					args[i] = arg
				}
				opts.tasks = append(opts.tasks, runner.TaskSpec{Name: name, Args: args, Positional: true})
			}
		}
	}
	if len(opts.files) == 0 {
		opts.files = []string{"Taskfile.go"}
	}
	if opts.recordCommands != "" && opts.replayCommands != "" {
		return opts, fmt.Errorf("--record-commands and --replay-commands cannot be combined")
	}
	if opts.dryRun && (opts.recordCommands != "" || opts.replayCommands != "") {
		return opts, fmt.Errorf("--dry-run cannot be combined with command record/replay")
	}
	if opts.hasRerunFailed && len(opts.tasks) != 0 {
		return opts, fmt.Errorf("--rerun-failed cannot be combined with explicit task selection")
	}
	return opts, nil
}

func optionValue(args []string, i *int, arg, name string) (string, error) {
	if arg != name {
		return strings.TrimPrefix(arg, name+"="), nil
	}
	*i++
	if *i >= len(args) {
		return "", fmt.Errorf("%s needs a value", name)
	}
	return args[*i], nil
}

func hasQuietFlag(args []string) bool {
	for _, arg := range args {
		if arg == "--quiet" || arg == "-q" {
			return true
		}
	}
	return false
}

func quietEventFilter(typ string, data any) bool {
	if typ == "error" {
		return true
	}
	if typ != "run.end" {
		return false
	}
	fields, ok := data.(map[string]any)
	if !ok {
		return true
	}
	status, _ := fields["status"].(string)
	return status != "ok"
}

func taskfileDir(file string) string {
	if abs, err := filepath.Abs(file); err == nil {
		return filepath.Dir(abs)
	}
	cwd, _ := os.Getwd()
	return cwd
}

func emitRunStart(e *zuruevents.Emitter, command string, argv, files []string, tasks []runner.TaskSpec, dryRun bool) {
	invocationCWD, _ := os.Getwd()
	cwd := invocationCWD
	if len(files) > 0 {
		cwd = taskfileDir(files[0])
	}
	data := map[string]any{
		"command":        command,
		"argv":           append([]string{}, argv...),
		"cwd":            cwd,
		"invocation_cwd": invocationCWD,
		"minigo":         minigoVersion(),
		"go":             runtime.Version(),
		"dry_run":        dryRun,
	}
	addZuruVersionFields(data)
	if files != nil {
		data["files"] = files
	}
	if tasks != nil {
		data["requested_tasks"] = tasks
	}
	e.Emit("run.start", data)
}

func emitRunEndWithArtifacts(e *zuruevents.Emitter, started time.Time, status string, code, taskStartedCount, taskInfoCount, commandCount int, failureDigest failureDigestResult, runRecordPath string, runRecordIncomplete bool, onMirrorError func(error, map[string]any)) int {
	data := map[string]any{
		"status":             status,
		"exit_code":          code,
		"duration_ms":        zuruevents.DurationMS(started),
		"task_started_count": taskStartedCount,
		"task_info_count":    taskInfoCount,
		"command_count":      commandCount,
	}
	if len(failureDigest.entries) != 0 || failureDigest.omittedEntries != 0 {
		data["failure_digest"] = failureDigest.entries
	}
	if failureDigest.omittedEntries != 0 {
		data["failure_digest_omitted"] = failureDigest.omittedEntries
	}
	if runRecordPath != "" {
		data["run_record_path"] = runRecordPath
	}
	if runRecordIncomplete {
		data["run_record_incomplete"] = true
	}
	finalCode := code
	e.EmitContextWithMirrorErrorHandler("run.end", "", "", "", data, func(err error) {
		if onMirrorError != nil {
			onMirrorError(err, data)
		}
		if code, ok := data["exit_code"].(int); ok {
			finalCode = code
		}
	})
	return finalCode
}

type zuruProvenance struct {
	version  string
	revision string
	time     string
	dirty    bool
}

var (
	zuruProvenanceOnce sync.Once
	zuruProvenanceData zuruProvenance
)

func currentZuruProvenance() zuruProvenance {
	zuruProvenanceOnce.Do(func() {
		zuruProvenanceData = readZuruProvenance()
	})
	return zuruProvenanceData
}

func readZuruProvenance() zuruProvenance {
	p := zuruProvenance{version: version}
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return p
	}
	for _, setting := range bi.Settings {
		switch setting.Key {
		case "vcs.revision":
			p.revision = setting.Value
		case "vcs.time":
			p.time = setting.Value
		case "vcs.modified":
			p.dirty = setting.Value == "true"
		}
	}
	p.version = resolveZuruVersion(version, bi.Main.Version)
	return p
}

func resolveZuruVersion(stamped, moduleVersion string) string {
	if stamped != "dev" {
		return stamped
	}
	if moduleVersion != "" && moduleVersion != "(devel)" {
		return moduleVersion
	}
	return stamped
}

func addZuruVersionFields(data map[string]any) {
	p := currentZuruProvenance()
	data["zuru"] = p.version
	if p.revision != "" {
		data["zuru_revision"] = p.revision
	}
	if p.time != "" {
		data["zuru_revision_time"] = p.time
	}
	if p.dirty {
		data["zuru_revision_dirty"] = true
	}
}

func minigoVersion() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	for _, dep := range bi.Deps {
		if dep.Path == "github.com/podhmo/minigo" {
			return dep.Version
		}
	}
	return "unknown"
}

func helpText(long bool) string {
	text := `zuru is a JSONL-first task runner for Go Taskfiles.

Usage:
  zuru [--format jsonl|text] list [-f Taskfile.go ...]
  zuru [--format jsonl|text] run [-f Taskfile.go ...] [--dry-run] [--trace-effects] [--quiet] [Task[:arg1,arg2] ...]
  zuru run [-f Taskfile.go ...] [--record-commands trace.jsonl|--replay-commands trace.jsonl] [Task ...]
  zuru run [-f Taskfile.go ...] --task-json '{"name":"Deploy","args":["prod"]}'
  zuru run [-f Taskfile.go ...] --task-json '{"name":"Deploy","params":{"env":"prod"}}'
  zuru run [-f Taskfile.go ...] --rerun-failed run_id|last
  zuru doctor [-f Taskfile.go]
  zuru init [-f Taskfile.go]
  zuru [--format jsonl|text] show [-f Taskfile.go] [run_id|last] [--task X] [--failed]
  zuru version
  zuru help [--long]
  zuru help events

Running zuru without a command is a usage error; use zuru help for this text.
Help output is always plain text, except that zuru help events prints the canonical event JSON Schema.

Output format:
  default jsonl emits JSON Lines on stdout for machine consumers
  --format text or ZURU_REPORT_FORMAT=text selects lossy human-oriented output
  --format overrides ZURU_REPORT_FORMAT and may appear before or after the command

Task selection:
  positional Task:arg1,arg2 selects tasks in order; scalar args are parsed using the task parameter type
  repeated --task-json selects tasks in order; use ordered args or named params, never both
  named params keys are Go parameter names; use JSON for commas, whitespace, or empty strings
  []string parameters require --task-json; variadic ...string accepts trailing positional values
  argument and task-selection mistakes are usage errors with exit status 2`
	if !long {
		return text + `

Detailed help:
  use zuru help --long for execution model, tracing, composition, runtime, API, tooling, and version details`
	}
	return text + `

Execution model:
  the working directory is the Taskfile directory, not necessarily the caller's shell directory
  --quiet (-q) suppresses routine stdout events; successful quiet runs print nothing
  quiet and text-format run output are projections of the same full JSONL event stream
  zuru run stores that stream in .zuru/runs/<run_id>.jsonl under the Taskfile directory
  failed runs print a terminal run.end with run_record_path for zuru show
  run records persist after successful runs and may contain command/script output verbatim, including secrets
  run records are observability artifacts, not --replay-commands fixtures
  run record write failures are reported with run_record_incomplete and fail otherwise successful runs
  use quiet mode only when the realtime JSONL event stream is not being consumed for observability
  zuru show reads a stored run record and writes selected original events without starting a new run
  with --task or --failed, show output is limited to matching spans and their descendant output
  --rerun-failed reruns outermost failed task invocations from a stored run as explicit tasks
  rerun-failed restores typed args and the recorded file set unless -f is explicit; dependency state is not restored
  the default file set is ./Taskfile.go; repeat -f for helpers in the same directory and package
  zuru help events prints the canonical event JSON Schema as JSON\n  zuru list is static discovery; zuru run is the execution check
  explicitly named files load even when build tags would exclude them
  Taskfiles are trusted code; zuru is not an untrusted-script sandbox

Effect tracing:
  effect events are emitted only for dry-run or explicit --trace-effects
  coverage is selected os package-level mutators; returned file-handle methods are not covered
  os.Chdir is unsupported because the virtual working directory is fixed to the Taskfile directory

Command traces:
  recorded stdout, stderr, and exit codes are verbatim and may contain secrets
  stdin and explicit env are stored only as digests; inherited env is not stored
  stdin digesting is non-consuming and covers unread bytes; non-rewindable streaming stdin is a strict replay error
  replayed commands are not executed; filesystem and other external side effects are not reproduced
  --rerun-failed is not replay: it executes the current Taskfile again, so side effects can recur
  dry-run returns empty task.Output output, so output-dependent branches can differ from real runs

Composition:
  run subdirectory tasks directly with: zuru run -f subdir/Taskfile.go
  root tasks may delegate through that command as a recursive zuru subprocess
  child JSONL appears to the parent as command output text and can be decoded in a second pass
  nested event forwarding into the parent event stream is not guaranteed

Runtime Go dependency:
  source-only standard-library imports need a readable GOROOT
  external module source needs local source or an existing module cache
  install Go for editor and type-check support

Taskfile API quick reference:
  task.Deps(deps ...any)
  task.SerialDeps(deps ...any)
  task.F(fn any, args ...any) any
  task.Sh(cmd string) error
  task.Run(name string, args ...string) error
  task.RunIn(dir, name string, args ...string) error
  task.Output(name string, args ...string) (string, error); empty output in dry-run
  task.Target(target string, deps ...string) (bool, error)
  task.Log(args ...any)
  task.Env(name string) string

Taskfile API references:
  exact writer API reference: go doc github.com/podhmo/zuru/task (needs Go tooling)
  online API reference: https://pkg.go.dev/github.com/podhmo/zuru/task
  zuru init creates a representative starter Taskfile

Optional Go tooling:
  use zuru doctor to inspect Go availability, module, zuru dependency, //go:build task, and smoke checks
  use -tags task or GOFLAGS=-tags=task for whole-package Go tooling
  editor and go doc support need the module dependency
  write pure helper tests in tagged Go test files; use zuru record/replay for task behavior

Version provenance:
  module-installed binaries report the module version; source-built binaries may report dev
  zuru_revision, zuru_revision_time, and zuru_revision_dirty appear when VCS metadata is available`
}
