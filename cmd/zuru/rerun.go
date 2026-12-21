package main

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/podhmo/zuru/internal/runner"
)

type rerunEventData struct {
	Name                string `json:"name"`
	Args                []any  `json:"args"`
	Status              string `json:"status"`
	RunRecordIncomplete bool   `json:"run_record_incomplete"`
}

type rerunEvent struct {
	Type         string         `json:"type"`
	SpanID       string         `json:"span_id"`
	ParentSpanID string         `json:"parent_span_id"`
	Data         rerunEventData `json:"data"`
}

type rerunInvocation struct {
	name string
	args []any
}

func scanRerunFailedTasks(path string) ([]runner.TaskSpec, error) {
	parentBySpan := map[string]string{}
	starts := map[string]rerunInvocation{}
	failed := map[string]bool{}
	failedOrder := []string{}
	sawRunEnd := false
	err := readStoredEventLines(path, func(line []byte, lineNumber int) error {
		var ev rerunEvent
		dec := json.NewDecoder(bytes.NewReader(line))
		dec.UseNumber()
		if err := dec.Decode(&ev); err != nil {
			return fmt.Errorf("%s:%d: invalid JSONL event: %w", path, lineNumber, err)
		}
		if ev.SpanID != "" && ev.ParentSpanID != "" {
			parentBySpan[ev.SpanID] = ev.ParentSpanID
		}
		switch ev.Type {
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
		return nil, err
	}
	if !sawRunEnd {
		return nil, fmt.Errorf("%s: run record lacks terminal run.end; refusing to derive reruns from it", path)
	}

	specs := []runner.TaskSpec{}
	for _, spanID := range failedOrder {
		if hasFailedTaskAncestor(spanID, parentBySpan, failed) {
			continue
		}
		inv := starts[spanID]
		specs = append(specs, runner.TaskSpec{Name: inv.name, Args: append([]any(nil), inv.args...)})
	}
	return specs, nil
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
