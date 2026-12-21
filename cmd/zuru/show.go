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
	raw          []byte
	Type         string         `json:"type"`
	SpanID       string         `json:"span_id"`
	ParentSpanID string         `json:"parent_span_id"`
	Task         string         `json:"task"`
	Data         map[string]any `json:"data"`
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
	events, err := readStoredEvents(path)
	if err != nil {
		emitShowError(stdout, format, "load", path, err)
		return 1
	}
	selected := selectStoredEvents(events, opts.showTask, opts.hasShowTask, opts.showFailed)
	if err := writeStoredEvents(stdout, selected, format); err != nil {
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

func readStoredEvents(path string) ([]storedEvent, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	reader := bufio.NewReader(f)
	var events []storedEvent
	lineNumber := 0
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) != 0 {
			lineNumber++
			raw := append([]byte(nil), line...)
			var ev storedEvent
			if err := json.Unmarshal(line, &ev); err != nil {
				return nil, fmt.Errorf("%s:%d: invalid JSONL event: %w", path, lineNumber, err)
			}
			ev.raw = raw
			events = append(events, ev)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return nil, readErr
		}
	}
	return events, nil
}

func selectStoredEvents(events []storedEvent, taskFilter string, hasTaskFilter, failedOnly bool) []storedEvent {
	if !hasTaskFilter && !failedOnly {
		return events
	}
	parentBySpan := map[string]string{}
	for _, ev := range events {
		if ev.SpanID != "" && ev.ParentSpanID != "" {
			parentBySpan[ev.SpanID] = ev.ParentSpanID
		}
	}
	var taskSpans map[string]bool
	if hasTaskFilter {
		roots := map[string]bool{}
		for _, ev := range events {
			if ev.Type == "task.start" && ev.Data["name"] == taskFilter {
				roots[ev.SpanID] = true
			}
		}
		taskSpans = expandSpanSelection(parentBySpan, roots)
	}
	var failedSpans map[string]bool
	if failedOnly {
		failedSpans = expandSpanSelection(parentBySpan, failureSpanIDs(events))
	}
	var out []storedEvent
	for _, ev := range events {
		include := true
		if hasTaskFilter {
			include = spanSelected(ev, taskSpans) || ev.Task == taskFilter
		}
		if include && failedOnly {
			include = spanSelected(ev, failedSpans)
		}
		if include {
			out = append(out, ev)
		}
	}
	return out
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

func failureSpanIDs(events []storedEvent) map[string]bool {
	roots := map[string]bool{}
	foundDigest := false
	for _, ev := range events {
		if ev.Type != "run.end" {
			continue
		}
		digest, ok := ev.Data["failure_digest"].([]any)
		if !ok {
			continue
		}
		foundDigest = true
		for _, item := range digest {
			entry, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if spanID, ok := entry["span_id"].(string); ok && spanID != "" {
				roots[spanID] = true
			}
		}
	}
	if foundDigest {
		return roots
	}
	for _, ev := range events {
		if ev.Type != "task.end" && ev.Type != "cmd.end" {
			continue
		}
		if ev.Data["status"] == "error" && ev.SpanID != "" {
			roots[ev.SpanID] = true
		}
	}
	return roots
}

func spanSelected(ev storedEvent, selected map[string]bool) bool {
	if ev.SpanID != "" && selected[ev.SpanID] {
		return true
	}
	return ev.ParentSpanID != "" && selected[ev.ParentSpanID]
}

func writeStoredEvents(stdout io.Writer, events []storedEvent, format zuruevents.Format) error {
	if format == zuruevents.FormatText {
		emitter := zuruevents.NewEmitter(stdout)
		emitter.SetFormat(format)
		for _, ev := range events {
			emitter.EmitContext(ev.Type, ev.SpanID, ev.ParentSpanID, ev.Task, ev.Data)
		}
		return nil
	}
	for _, ev := range events {
		raw := ev.raw
		if len(raw) == 0 || raw[len(raw)-1] != '\n' {
			raw = append(append([]byte(nil), raw...), '\n')
		}
		if err := writeEventLog(stdout, raw); err != nil {
			return err
		}
	}
	return nil
}
