package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type fakeAgentAdapter struct {
	requests []AgentAttemptRequest
}

func int64Ptr(v int64) *int64 { return &v }

func (f *fakeAgentAdapter) Attempt(ctx context.Context, req AgentAttemptRequest) (AgentAttemptResult, error) {
	f.requests = append(f.requests, req)
	if req.Attempt == 2 {
		if err := os.WriteFile(filepath.Join(req.Workspace, "answer.txt"), []byte("expected-secret"), 0644); err != nil {
			return AgentAttemptResult{}, err
		}
	}
	return AgentAttemptResult{
		InputTokens:              int64Ptr(int64(req.Attempt)),
		OutputTokens:             int64Ptr(1),
		CachedInputTokens:        int64Ptr(0),
		TotalTokens:              int64Ptr(int64(req.Attempt + 1)),
		ZuruOutputBytesInContext: int64Ptr(10),
	}, nil
}

func TestRunAgentEpisodeAggregatesAttemptsAndMetrics(t *testing.T) {
	root := t.TempDir()
	caseDir := filepath.Join(root, "case")
	if err := os.MkdirAll(filepath.Join(caseDir, "workspace"), 0755); err != nil {
		t.Fatal(err)
	}
	c := evalCase{
		ID:      "agent-success",
		Matrix:  "T",
		Prompt:  "fix the workspace",
		caseDir: caseDir,
		Checks: []check{{
			Name:           "answer",
			Argv:           []string{"sh", "-c", "cat answer.txt 2>/dev/null || true"},
			Exit:           0,
			StdoutContains: []string{"expected-secret"},
		}},
	}
	adapter := &fakeAgentAdapter{}
	metrics := runAgentEpisode(context.Background(), adapter, filepath.Join(root, "zuru"), c, filepath.Join(root, "work"), 1, agentEvaluationConfig{
		Condition:       "run-store",
		Model:           "test-model",
		AdapterRevision: "adapter-test",
		CaseSetRevision: "case-test",
	})
	if metrics.Error != "" {
		t.Fatalf("episode error: %s", metrics.Error)
	}
	if !metrics.Success || metrics.Attempts != 2 {
		t.Fatalf("success/attempts mismatch: %#v", metrics)
	}
	if metrics.AttemptsToSuccess == nil || *metrics.AttemptsToSuccess != 2 {
		t.Fatalf("attempts_to_success mismatch: %#v", metrics.AttemptsToSuccess)
	}
	if metrics.TotalTokens == nil || *metrics.TotalTokens != 5 {
		t.Fatalf("total tokens = %v, want 5", metrics.TotalTokens)
	}
	if metrics.ZuruOutputBytesInContext == nil || *metrics.ZuruOutputBytesInContext != 20 {
		t.Fatalf("zuru output bytes = %v, want 20", metrics.ZuruOutputBytesInContext)
	}
	if metrics.OracleFeedbackBytesInContext == 0 {
		t.Fatalf("oracle feedback bytes were not measured: %#v", metrics)
	}
	if len(adapter.requests) != 2 {
		t.Fatalf("adapter requests = %d, want 2", len(adapter.requests))
	}
	feedback := adapter.requests[1].OracleFeedback
	if !strings.Contains(feedback, `check "answer" failed`) {
		t.Fatalf("oracle feedback lacks failed check name: %q", feedback)
	}
	if strings.Contains(feedback, "expected-secret") {
		t.Fatalf("oracle feedback exposes stdout_contains expectation: %q", feedback)
	}
	if adapter.requests[0].Prompt != c.Prompt || adapter.requests[0].Workspace == "" {
		t.Fatalf("attempt request lacks prompt/workspace: %#v", adapter.requests[0])
	}
}

func TestOptionalTokenSumIsIncompleteWhenAnyAttemptOmitsValue(t *testing.T) {
	sum := newOptionalTokenSum()
	sum.add(int64Ptr(2))
	sum.add(nil)
	if got := sum.value(); got != nil {
		t.Fatalf("incomplete sum = %v, want nil", *got)
	}
}

func TestProcessAgentAdapterDecodesJSONResult(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script adapter test")
	}
	root := t.TempDir()
	script := filepath.Join(root, "adapter.sh")
	body := `#!/bin/sh
cat >/dev/null
printf '%s' '{"input_tokens":2,"output_tokens":3,"cached_input_tokens":1,"total_tokens":5,"zuru_output_bytes_in_context":7}'
`
	if err := os.WriteFile(script, []byte(body), 0755); err != nil {
		t.Fatal(err)
	}
	adapter := processAgentAdapter{command: script}
	result, err := adapter.Attempt(context.Background(), AgentAttemptRequest{
		Case:      "case",
		Workspace: root,
		ZuruBin:   filepath.Join(root, "zuru"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.TotalTokens == nil || *result.TotalTokens != 5 || result.ZuruOutputBytesInContext == nil || *result.ZuruOutputBytesInContext != 7 {
		t.Fatalf("adapter result mismatch: %#v", result)
	}
}
