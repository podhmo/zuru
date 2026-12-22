package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func int64Ptr(v int64) *int64 { return &v }

func TestRunAttemptUsesToolsAndAggregatesUsage(t *testing.T) {
	workspace := t.TempDir()
	calls := 0
	var secondRequest chatRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("Authorization = %q", got)
		}
		var req chatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if calls == 2 {
			secondRequest = req
		}
		w.Header().Set("Content-Type", "application/json")
		if calls == 1 {
			arguments, err := json.Marshal(map[string]string{"path": "answer.txt", "content": "ok"})
			if err != nil {
				t.Fatal(err)
			}
			writeChatResponse(t, w, 10, 2, 1, 12, "encrypted-reasoning", []map[string]any{{
				"id":   "call-1",
				"type": "function",
				"function": map[string]string{
					"name":      "write_file",
					"arguments": string(arguments),
				},
			}})
			return
		}
		writeChatResponse(t, w, 20, 3, 2, 23, "", nil)
	}))
	defer server.Close()

	a := &adapter{
		config: adapterConfig{apiKey: "test-key", baseURL: server.URL, maxSteps: 4, toolOutputMax: 1000},
		client: server.Client(),
	}
	result, err := a.runAttempt(context.Background(), attemptRequest{
		Case:      "case",
		Condition: "run-store",
		Model:     "test-model",
		Workspace: workspace,
		Prompt:    "write ok",
		ZuruBin:   filepath.Join(workspace, "zuru"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("provider calls = %d, want 2", calls)
	}
	content, err := os.ReadFile(filepath.Join(workspace, "answer.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "ok" {
		t.Fatalf("answer.txt = %q", content)
	}
	if result.InputTokens == nil || *result.InputTokens != 30 {
		t.Fatalf("input tokens = %v, want 30", result.InputTokens)
	}
	if result.OutputTokens == nil || *result.OutputTokens != 5 {
		t.Fatalf("output tokens = %v, want 5", result.OutputTokens)
	}
	if result.CachedInputTokens == nil || *result.CachedInputTokens != 3 {
		t.Fatalf("cached input tokens = %v, want 3", result.CachedInputTokens)
	}
	if result.TotalTokens == nil || *result.TotalTokens != 35 {
		t.Fatalf("total tokens = %v, want 35", result.TotalTokens)
	}
	if result.ZuruOutputBytesInContext == nil || *result.ZuruOutputBytesInContext != 0 {
		t.Fatalf("zuru bytes = %v, want 0", result.ZuruOutputBytesInContext)
	}

	var assistant map[string]any
	for _, message := range secondRequest.Messages {
		if message.Role == "assistant" {
			assistant = map[string]any{"reasoning": message.Reasoning}
		}
	}
	if assistant == nil || assistant["reasoning"] != "encrypted-reasoning" {
		t.Fatalf("assistant reasoning was not preserved: %#v", secondRequest.Messages)
	}
}

func writeChatResponse(t *testing.T, w http.ResponseWriter, prompt, completion, cached, total int64, reasoning string, toolCalls []map[string]any) {
	t.Helper()
	message := map[string]any{"role": "assistant", "content": ""}
	if reasoning != "" {
		message["reasoning"] = reasoning
	}
	if len(toolCalls) != 0 {
		message["tool_calls"] = toolCalls
	}
	body := map[string]any{
		"choices": []map[string]any{{"message": message}},
		"usage": map[string]any{
			"prompt_tokens":     prompt,
			"completion_tokens": completion,
			"total_tokens":      total,
			"prompt_tokens_details": map[string]any{
				"cached_tokens": cached,
			},
		},
	}
	if err := json.NewEncoder(w).Encode(body); err != nil {
		t.Fatal(err)
	}
}

func TestZuruToolMeasuresReturnedOutputAndEnforcesCondition(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script zuru fixture")
	}
	workspace := t.TempDir()
	zuru := filepath.Join(workspace, "zuru")
	if err := os.WriteFile(zuru, []byte("#!/bin/sh\nprintf out\nprintf err >&2\n"), 0755); err != nil {
		t.Fatal(err)
	}
	req := attemptRequest{Condition: "run-store", ZuruBin: zuru}
	output, bytesInContext := runZuru(context.Background(), req, workspace, []string{"run"}, 1000)
	if !strings.Contains(output, "out") || !strings.Contains(output, "err") {
		t.Fatalf("zuru output missing stdout/stderr: %q", output)
	}
	if bytesInContext != int64(len("outerr")) {
		t.Fatalf("zuru bytes = %d, want %d", bytesInContext, len("outerr"))
	}

	req.Condition = "stdout-only"
	output, bytesInContext = runZuru(context.Background(), req, workspace, []string{"show"}, 1000)
	if !strings.Contains(output, "not allowed") || bytesInContext != 0 {
		t.Fatalf("stdout-only show mismatch: output=%q bytes=%d", output, bytesInContext)
	}
}

func TestRunRecordReadRespectsConditionAndCountsInjectedBytes(t *testing.T) {
	workspace := t.TempDir()
	record := filepath.Join(workspace, ".zuru", "runs", "run.jsonl")
	if err := os.MkdirAll(filepath.Dir(record), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(record, []byte("jsonl\n"), 0644); err != nil {
		t.Fatal(err)
	}
	output, zuruBytes := readWorkspaceFile(workspace, ".zuru/runs/run.jsonl", "stdout-only", 1000)
	if !strings.Contains(output, "not allowed") || zuruBytes != 0 {
		t.Fatalf("stdout-only read mismatch: output=%q bytes=%d", output, zuruBytes)
	}
	output, zuruBytes = readWorkspaceFile(workspace, ".zuru/runs/run.jsonl", "run-store", 1000)
	if output != "jsonl\n" || zuruBytes != int64(len("jsonl\n")) {
		t.Fatalf("run-store read mismatch: output=%q bytes=%d", output, zuruBytes)
	}
}

func TestShellRejectsDirectZuruAccess(t *testing.T) {
	workspace := t.TempDir()
	req := attemptRequest{ZuruBin: filepath.Join(workspace, "zuru")}
	for _, command := range []string{"zuru run", "cat .zuru/runs/x", "echo \"$ZURU_BIN\"", req.ZuruBin + " run"} {
		if got := runShell(context.Background(), req, workspace, command, 1000); !strings.Contains(got, "use the zuru or read_file tools") {
			t.Fatalf("%q was not rejected: %q", command, got)
		}
	}
}

func TestChatRetriesAfterRetryAfterResponse(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"message":"rate limited"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		writeChatResponse(t, w, 1, 1, 0, 2, "", nil)
	}))
	defer server.Close()

	a := &adapter{
		config: adapterConfig{apiKey: "test-key", baseURL: server.URL, maxRetries: 1},
		client: server.Client(),
	}
	response, err := a.chat(context.Background(), "test-model", []chatMessage{{Role: "user", Content: "hello"}})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("provider calls = %d, want 2", calls)
	}
	if response.Usage.TotalTokens == nil || *response.Usage.TotalTokens != 2 {
		t.Fatalf("total tokens = %v, want 2", response.Usage.TotalTokens)
	}
}

func TestNullPromptTokenDetailsDecodes(t *testing.T) {
	var response chatResponse
	body := []byte(`{"choices":[],"usage":{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3,"prompt_tokens_details":null}}`)
	if err := json.Unmarshal(body, &response); err != nil {
		t.Fatal(err)
	}
	if response.Usage.PromptTokensDetails.CachedTokens != nil {
		t.Fatalf("cached tokens = %v, want nil", response.Usage.PromptTokensDetails.CachedTokens)
	}
}
