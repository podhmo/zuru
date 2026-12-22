package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	zuruevents "github.com/podhmo/zuru/internal/events"
)

type storedEvent struct {
	Type         string         `json:"type"`
	SpanID       string         `json:"span_id"`
	ParentSpanID string         `json:"parent_span_id"`
	Task         string         `json:"task"`
	Data         map[string]any `json:"data"`
}

type failureDigestEntryMeta struct {
	SpanID string `json:"span_id"`
}

type storedEventMetaData struct {
	Name                 string                    `json:"name"`
	Status               string                    `json:"status"`
	FailureDigest        *[]failureDigestEntryMeta `json:"failure_digest"`
	FailureDigestOmitted int                       `json:"failure_digest_omitted"`
}

type storedEventMeta struct {
	Type         string              `json:"type"`
	SpanID       string              `json:"span_id"`
	ParentSpanID string              `json:"parent_span_id"`
	Task         string              `json:"task"`
	Data         storedEventMetaData `json:"data"`
}

type storedEventSelection struct {
	taskFilter    string
	hasTaskFilter bool
	failedOnly    bool
	taskSpans     map[string]bool
	failedSpans   map[string]bool
}

func runShow(stdout io.Writer, opts cliOptions, format zuruevents.Format) int {
	if len(opts.positionals) > 1 {
		emitShowError(stdout, format, "usage", "show", fmt.Errorf("show accepts at most one run id"))
		return 2
	}
	selector := "last"
	if len(opts.positionals) == 1 {
		selector = opts.positionals[0]
	}
	path, err := resolveRunRecord(taskfileDir(opts.files[0]), selector)
	if err != nil {
		emitShowError(stdout, format, "usage", "show", err)
		return 2
	}
	selection := &storedEventSelection{}
	if opts.hasShowTask || opts.showFailed {
		var err error
		selection, err = scanShowSelection(path, opts.showTask, opts.hasShowTask, opts.showFailed)
		if err != nil {
			emitShowError(stdout, format, "load", path, err)
			return 1
		}
	} else if err := validateStoredEventLines(path); err != nil {
		emitShowError(stdout, format, "load", path, err)
		return 1
	}
	if err := writeStoredEvents(stdout, path, selection, format); err != nil {
		emitShowError(stdout, format, "internal", "write show output", err)
		return 3
	}
	return 0
}

func emitShowError(stdout io.Writer, format zuruevents.Format, kind, operation string, err error) {
	emitter := zuruevents.NewEmitter(stdout)
	emitter.SetFormat(format)
	emitter.Emit("error", zuruevents.ErrorData(kind, operation, err))
}

func resolveRunRecord(dir, selector string) (string, error) {
	root := filepath.Join(dir, ".zuru", "runs")
	if selector != "last" {
		if selector == "" || selector == "." || selector == ".." || strings.ContainsAny(selector, `/\`) {
			return "", fmt.Errorf("invalid run id %q", selector)
		}
		path := filepath.Join(root, selector+".jsonl")
		if _, err := os.Stat(path); err != nil {
			return "", fmt.Errorf("run record %s is not available: %w", selector, err)
		}
		return path, nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", fmt.Errorf("no run records in %s: %w", root, err)
	}
	var best string
	var bestInfo os.FileInfo
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if best == "" || info.ModTime().After(bestInfo.ModTime()) || (info.ModTime().Equal(bestInfo.ModTime()) && entry.Name() > best) {
			best = entry.Name()
			bestInfo = info
		}
	}
	if best == "" {
		return "", fmt.Errorf("no run records in %s", root)
	}
	return filepath.Join(root, best), nil
}

func scanShowSelection(path, taskFilter string, hasTaskFilter, failedOnly bool) (*storedEventSelection, error) {
	selection := &storedEventSelection{
		taskFilter:    taskFilter,
		hasTaskFilter: hasTaskFilter,
		failedOnly:    failedOnly,
	}
	parentBySpan := map[string]string{}
	taskRoots := map[string]bool{}
	digestFailureRoots := map[string]bool{}
	fallbackFailureRoots := map[string]bool{}
	foundDigest := false
	digestOmitted := false
	err := readStoredEventLines(path, func(line []byte, lineNumber int) error {
		var ev storedEventMeta
		if err := json.Unmarshal(line, &ev); err != nil {
			return fmt.Errorf("%s:%d: invalid JSONL event: %w", path, lineNumber, err)
		}
		if ev.SpanID != "" && ev.ParentSpanID != "" {
			parentBySpan[ev.SpanID] = ev.ParentSpanID
		}
		if hasTaskFilter && ev.Type == "task.start" && ev.Data.Name == taskFilter {
			taskRoots[ev.SpanID] = true
		}
		if failedOnly {
			if ev.Type == "run.end" && ev.Data.FailureDigest != nil {
				foundDigest = true
				digestOmitted = ev.Data.FailureDigestOmitted != 0
				for _, entry := range *ev.Data.FailureDigest {
					if entry.SpanID != "" {
						digestFailureRoots[entry.SpanID] = true
					}
				}
			}
			if (ev.Type == "task.end" || ev.Type == "cmd.end") && ev.Data.Status == "error" && ev.SpanID != "" {
				fallbackFailureRoots[ev.SpanID] = true
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if hasTaskFilter {
		selection.taskSpans = expandSpanSelection(parentBySpan, taskRoots)
	}
	if failedOnly {
		failureRoots := fallbackFailureRoots
		if foundDigest && !digestOmitted {
			failureRoots = digestFailureRoots
		}
		selection.failedSpans = expandSpanSelection(parentBySpan, failureRoots)
	}
	return selection, nil
}

func readStoredEventLines(path string, handle func(line []byte, lineNumber int) error) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	reader := bufio.NewReader(f)
	lineNumber := 0
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) != 0 {
			lineNumber++
			if err := handle(line, lineNumber); err != nil {
				return err
			}
		}
		if readErr == io.EOF {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}

func validateStoredEventLines(path string) error {
	return readStoredEventLines(path, func(line []byte, lineNumber int) error {
		var ev storedEventMeta
		if err := json.Unmarshal(line, &ev); err != nil {
			return fmt.Errorf("%s:%d: invalid JSONL event: %w", path, lineNumber, err)
		}
		return nil
	})
}

func expandSpanSelection(parentBySpan map[string]string, roots map[string]bool) map[string]bool {
	children := map[string][]string{}
	for span, parent := range parentBySpan {
		children[parent] = append(children[parent], span)
	}
	selected := map[string]bool{}
	stack := make([]string, 0, len(roots))
	for span := range roots {
		if span != "" {
			stack = append(stack, span)
		}
	}
	for len(stack) != 0 {
		span := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if selected[span] {
			continue
		}
		selected[span] = true
		stack = append(stack, children[span]...)
	}
	return selected
}

func (s *storedEventSelection) include(ev storedEventMeta) bool {
	if !s.hasTaskFilter && !s.failedOnly {
		return true
	}
	include := true
	if s.hasTaskFilter {
		include = spanSelected(ev, s.taskSpans) || ev.Task == s.taskFilter
	}
	if include && s.failedOnly {
		include = spanSelected(ev, s.failedSpans)
	}
	return include
}

func spanSelected(ev storedEventMeta, selected map[string]bool) bool {
	if ev.SpanID != "" && selected[ev.SpanID] {
		return true
	}
	return ev.ParentSpanID != "" && selected[ev.ParentSpanID]
}

func writeStoredEvents(stdout io.Writer, path string, selection *storedEventSelection, format zuruevents.Format) error {
	if !selection.hasTaskFilter && !selection.failedOnly && format == zuruevents.FormatJSONL {
		return copyRunRecord(stdout, path)
	}
	var emitter *zuruevents.Emitter
	if format == zuruevents.FormatText {
		emitter = zuruevents.NewEmitter(stdout)
		emitter.SetFormat(format)
	}
	return readStoredEventLines(path, func(line []byte, lineNumber int) error {
		var meta storedEventMeta
		if err := json.Unmarshal(line, &meta); err != nil {
			return fmt.Errorf("%s:%d: invalid JSONL event: %w", path, lineNumber, err)
		}
		if !selection.include(meta) {
			return nil
		}
		if format == zuruevents.FormatText {
			var ev storedEvent
			if err := json.Unmarshal(line, &ev); err != nil {
				return fmt.Errorf("%s:%d: invalid JSONL event: %w", path, lineNumber, err)
			}
			emitter.EmitContext(ev.Type, ev.SpanID, ev.ParentSpanID, ev.Task, ev.Data)
			return nil
		}
		raw := line
		if len(raw) == 0 || raw[len(raw)-1] != '\n' {
			raw = append(append([]byte(nil), raw...), '\n')
		}
		return writeEventLog(stdout, raw)
	})
}

func copyRunRecord(stdout io.Writer, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(stdout, f)
	return err
}
