package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/podhmo/zuru/internal/runner"
)

type rerunEventData struct {
	Name                string `json:"name"`
	Args                []any  `json:"args"`
	Status              string `json:"status"`
	RunRecordIncomplete bool   `json:"run_record_incomplete"`
	Files               []any  `json:"files"`
	InvocationCWD       string `json:"invocation_cwd"`
}

type rerunEvent struct {
	Type         string         `json:"type"`
	RunID        string         `json:"run_id"`
	SpanID       string         `json:"span_id"`
	ParentSpanID string         `json:"parent_span_id"`
	Data         rerunEventData `json:"data"`
}

type rerunInvocation struct {
	name string
	args []any
}

type rerunPlan struct {
	specs []runner.TaskSpec
	files []string
}

func scanRerunFailedTasks(path string) ([]runner.TaskSpec, error) {
	plan, err := scanRerunPlan(path)
	return plan.specs, err
}

func scanRerunPlan(path string) (rerunPlan, error) {
	plan := rerunPlan{}
	parentBySpan := map[string]string{}
	starts := map[string]rerunInvocation{}
	failed := map[string]bool{}
	failedOrder := []string{}
	sawRunStart := false
	sawRunEnd := false
	runID := ""
	err := readStoredEventLines(path, func(line []byte, lineNumber int) error {
		var ev rerunEvent
		dec := json.NewDecoder(bytes.NewReader(line))
		dec.UseNumber()
		if err := dec.Decode(&ev); err != nil {
			return fmt.Errorf("%s:%d: invalid JSONL event: %w", path, lineNumber, err)
		}
		if sawRunEnd {
			return fmt.Errorf("%s:%d: run record has events after terminal run.end; refusing to derive reruns from it", path, lineNumber)
		}
		if ev.RunID != "" {
			if runID == "" {
				runID = ev.RunID
			} else if ev.RunID != runID {
				return fmt.Errorf("%s:%d: run record mixes run ids %q and %q; refusing to derive reruns from it", path, lineNumber, runID, ev.RunID)
			}
		}
		if ev.SpanID != "" && ev.ParentSpanID != "" {
			parentBySpan[ev.SpanID] = ev.ParentSpanID
		}
		switch ev.Type {
		case "run.start":
			if sawRunStart {
				return fmt.Errorf("%s:%d: run record has duplicate run.start; refusing to derive reruns from it", path, lineNumber)
			}
			sawRunStart = true
			plan.files = rerunSourceFiles(ev.Data.Files, ev.Data.InvocationCWD)
			if len(plan.files) != len(ev.Data.Files) {
				return fmt.Errorf("%s:%d: run.start files must be strings", path, lineNumber)
			}
		case "task.start":
			if ev.SpanID != "" && ev.Data.Name != "" {
				args := append([]any(nil), ev.Data.Args...)
				for i, arg := range args {
					args[i] = rerunJSONValue(arg)
				}
				starts[ev.SpanID] = rerunInvocation{name: ev.Data.Name, args: args}
			}
		case "task.end":
			if ev.Data.Status == "error" {
				if _, ok := starts[ev.SpanID]; ok && !failed[ev.SpanID] {
					failed[ev.SpanID] = true
					failedOrder = append(failedOrder, ev.SpanID)
				}
			}
		case "run.end":
			sawRunEnd = true
			if ev.Data.RunRecordIncomplete {
				return fmt.Errorf("%s: run record is incomplete; refusing to derive reruns from it", path)
			}
		}
		return nil
	})
	if err != nil {
		return plan, err
	}
	if !sawRunEnd {
		return plan, fmt.Errorf("%s: run record lacks terminal run.end; refusing to derive reruns from it", path)
	}
	if !sawRunStart {
		return plan, fmt.Errorf("%s: run record lacks run.start; refusing to derive reruns from it", path)
	}

	for _, spanID := range failedOrder {
		if hasFailedTaskAncestor(spanID, parentBySpan, failed) {
			continue
		}
		inv := starts[spanID]
		plan.specs = append(plan.specs, runner.TaskSpec{Name: inv.name, Args: append([]any(nil), inv.args...)})
	}
	return plan, nil
}

func rerunSourceFiles(files []any, invocationCWD string) []string {
	out := make([]string, 0, len(files))
	for _, raw := range files {
		file, ok := raw.(string)
		if !ok {
			continue
		}
		if file != "" && !filepath.IsAbs(file) && invocationCWD != "" {
			file = filepath.Join(invocationCWD, file)
		}
		out = append(out, file)
	}
	return out
}

func rerunJSONValue(v any) any {
	n, ok := v.(json.Number)
	if !ok {
		return v
	}
	if i, err := n.Int64(); err == nil {
		return i
	}
	if f, err := n.Float64(); err == nil {
		return f
	}
	return v
}

func hasFailedTaskAncestor(spanID string, parentBySpan map[string]string, failed map[string]bool) bool {
	seen := map[string]bool{}
	for parent := parentBySpan[spanID]; parent != "" && !seen[parent]; parent = parentBySpan[parent] {
		seen[parent] = true
		if failed[parent] {
			return true
		}
	}
	return false
}
