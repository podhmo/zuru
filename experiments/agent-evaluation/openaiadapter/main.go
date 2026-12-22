package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	defaultBaseURL       = "https://api.openai.com/v1"
	sarashinaBaseURL     = "https://api.sarashina.ai/v1"
	defaultMaxSteps      = 24
	defaultToolOutputMax = 12000
	defaultMaxRetries    = 3
	agentRunTimeout      = 9 * time.Minute
)

type attemptRequest struct {
	SchemaVersion  int    `json:"schema_version"`
	Case           string `json:"case"`
	Matrix         string `json:"matrix"`
	Condition      string `json:"condition"`
	Model          string `json:"model"`
	Episode        int    `json:"episode"`
	Attempt        int    `json:"attempt"`
	MaxAttempts    int    `json:"max_attempts"`
	Workspace      string `json:"workspace"`
	Prompt         string `json:"prompt"`
	OracleFeedback string `json:"oracle_feedback,omitempty"`
	ZuruBin        string `json:"zuru_bin"`
}

type attemptResult struct {
	InputTokens              *int64 `json:"input_tokens,omitempty"`
	OutputTokens             *int64 `json:"output_tokens,omitempty"`
	CachedInputTokens        *int64 `json:"cached_input_tokens,omitempty"`
	TotalTokens              *int64 `json:"total_tokens,omitempty"`
	ZuruOutputBytesInContext *int64 `json:"zuru_output_bytes_in_context,omitempty"`
}

type chatMessage struct {
	Role       string        `json:"role"`
	Content    any           `json:"content"`
	Reasoning  string        `json:"reasoning,omitempty"`
	ToolCalls  []chatToolUse `json:"tool_calls,omitempty"`
	ToolCallID string        `json:"tool_call_id,omitempty"`
}

type chatToolUse struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type chatTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string         `json:"name"`
		Description string         `json:"description"`
		Parameters  map[string]any `json:"parameters"`
	} `json:"function"`
}

type chatRequest struct {
	Model           string        `json:"model"`
	Messages        []chatMessage `json:"messages"`
	ReasoningEffort string        `json:"reasoning_effort,omitempty"`
	Tools           []chatTool    `json:"tools,omitempty"`
	ToolChoice      string        `json:"tool_choice,omitempty"`
}

type chatResponse struct {
	Choices []struct {
		Message chatMessage `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens        *int64 `json:"prompt_tokens"`
		CompletionTokens    *int64 `json:"completion_tokens"`
		TotalTokens         *int64 `json:"total_tokens"`
		PromptTokensDetails struct {
			CachedTokens *int64 `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
	} `json:"usage"`
}

type tokenSum struct {
	sum      int64
	seen     bool
	complete bool
}

func newTokenSum() tokenSum {
	return tokenSum{complete: true}
}

func (s *tokenSum) add(value *int64) {
	if value == nil {
		s.complete = false
		return
	}
	s.seen = true
	s.sum += *value
}

func (s tokenSum) value() *int64 {
	if !s.seen || !s.complete {
		return nil
	}
	value := s.sum
	return &value
}

type usageTotals struct {
	input  tokenSum
	output tokenSum
	cached tokenSum
	total  tokenSum
}

func newUsageTotals() usageTotals {
	return usageTotals{
		input:  newTokenSum(),
		output: newTokenSum(),
		cached: newTokenSum(),
		total:  newTokenSum(),
	}
}

type adapterConfig struct {
	apiKey          string
	baseURL         string
	maxSteps        int
	maxRetries      int
	toolOutputMax   int
	reasoningEffort string
}

type adapter struct {
	config adapterConfig
	client *http.Client
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	var req attemptRequest
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		return fmt.Errorf("decode attempt request: %w", err)
	}
	if req.Workspace == "" || req.Prompt == "" || req.ZuruBin == "" || req.Model == "" {
		return fmt.Errorf("workspace, prompt, zuru_bin, and model are required")
	}
	apiKey := os.Getenv("OPENAI_API_KEY")
	if apiKey == "" {
		apiKey = os.Getenv("SARASHINA_API_KEY")
	}
	if apiKey == "" {
		apiKey = os.Getenv("E1_OPENAI_API_KEY")
	}
	if apiKey == "" {
		return fmt.Errorf("OPENAI_API_KEY, SARASHINA_API_KEY, or E1_OPENAI_API_KEY is required")
	}
	baseURL := os.Getenv("OPENAI_BASE_URL")
	if baseURL == "" {
		baseURL = defaultBaseURL
		if os.Getenv("OPENAI_API_KEY") == "" && os.Getenv("SARASHINA_API_KEY") != "" {
			baseURL = sarashinaBaseURL
		}
	}
	maxSteps := envInt("E1_AGENT_MAX_STEPS", defaultMaxSteps)
	maxRetries := envInt("E1_AGENT_MAX_RETRIES", defaultMaxRetries)
	toolOutputMax := envInt("E1_TOOL_OUTPUT_BYTES", defaultToolOutputMax)
	reasoningEffort := os.Getenv("E1_REASONING_EFFORT")
	a := &adapter{
		config: adapterConfig{
			apiKey:          apiKey,
			baseURL:         strings.TrimRight(baseURL, "/"),
			maxSteps:        maxSteps,
			maxRetries:      maxRetries,
			toolOutputMax:   toolOutputMax,
			reasoningEffort: reasoningEffort,
		},
		client: &http.Client{Timeout: 2 * time.Minute},
	}
	ctx, cancel := context.WithTimeout(context.Background(), agentRunTimeout)
	defer cancel()
	result, err := a.runAttempt(ctx, req)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}

func envInt(name string, fallback int) int {
	value := os.Getenv(name)
	if value == "" {
		return fallback
	}
	n, err := strconv.Atoi(value)
	if err != nil || n < 1 {
		return fallback
	}
	return n
}

func (a *adapter) runAttempt(ctx context.Context, req attemptRequest) (attemptResult, error) {
	workspace, err := resolveWorkspace(req.Workspace)
	if err != nil {
		return attemptResult{}, err
	}
	messages := []chatMessage{
		{Role: "system", Content: systemPrompt()},
		{Role: "user", Content: attemptPrompt(req, workspace)},
	}
	totals := newUsageTotals()
	var zuruOutputBytes int64
	for step := 0; step < a.config.maxSteps; step++ {
		response, err := a.chat(ctx, req.Model, messages)
		if err != nil {
			return attemptResult{}, err
		}
		totals.input.add(response.Usage.PromptTokens)
		totals.output.add(response.Usage.CompletionTokens)
		totals.cached.add(response.Usage.PromptTokensDetails.CachedTokens)
		totals.total.add(response.Usage.TotalTokens)
		if len(response.Choices) == 0 {
			return attemptResult{}, fmt.Errorf("provider returned no choices")
		}
		message := response.Choices[0].Message
		messages = append(messages, message)
		if len(message.ToolCalls) == 0 {
			break
		}
		for _, call := range message.ToolCalls {
			output, zuruBytes := a.executeTool(ctx, req, workspace, call)
			zuruOutputBytes += zuruBytes
			messages = append(messages, chatMessage{
				Role:       "tool",
				ToolCallID: call.ID,
				Content:    output,
			})
		}
	}
	return attemptResult{
		InputTokens:              totals.input.value(),
		OutputTokens:             totals.output.value(),
		CachedInputTokens:        totals.cached.value(),
		TotalTokens:              totals.total.value(),
		ZuruOutputBytesInContext: &zuruOutputBytes,
	}, nil
}

func resolveWorkspace(workspace string) (string, error) {
	if filepath.IsAbs(workspace) {
		return filepath.Clean(workspace), nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return filepath.Clean(cwd), nil
}

func systemPrompt() string {
	return `You are an autonomous coding agent in a controlled evaluation. Work only inside the given workspace. Use read_file and write_file for file inspection and edits, shell for ordinary non-zuru commands, and the zuru tool for every zuru invocation. Do not inspect evaluation harness code, case definitions, hidden oracle definitions, solution files, or paths outside the workspace. Make the requested workspace changes directly. When the workspace is ready, finish with a brief response instead of explaining speculative work.`
}

func attemptPrompt(req attemptRequest, workspace string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Case prompt:\n<prompt>\n%s\n</prompt>\n\n", req.Prompt)
	fmt.Fprintf(&b, "Workspace: %s\n", workspace)
	fmt.Fprintf(&b, "Episode: %d, attempt: %d of %d\n", req.Episode, req.Attempt, req.MaxAttempts)
	fmt.Fprintf(&b, "zuru binary: %s\n\n", req.ZuruBin)
	fmt.Fprintf(&b, "Condition: %s\n", req.Condition)
	if req.Condition == "stdout-only" {
		b.WriteString("Allowed zuru surface: only zuru run and zuru list through the zuru tool. Do not use zuru show, .zuru/runs, or direct run-record files.\n")
	} else {
		b.WriteString("Allowed zuru surface: zuru run, zuru list, zuru show, and stored run records through the zuru or read_file tools.\n")
	}
	b.WriteString("Use shell only for commands that do not invoke zuru or read .zuru. File contents may mention zuru; use file tools for those.\n")
	if req.OracleFeedback != "" {
		fmt.Fprintf(&b, "\nHidden oracle feedback from the previous attempt:\n<oracle-feedback>\n%s\n</oracle-feedback>\n", req.OracleFeedback)
	}
	return b.String()
}

func (a *adapter) chat(ctx context.Context, model string, messages []chatMessage) (chatResponse, error) {
	requestBody, err := json.Marshal(chatRequest{
		Model:           model,
		Messages:        messages,
		ReasoningEffort: a.config.reasoningEffort,
		Tools:           toolDefinitions(),
		ToolChoice:      "auto",
	})
	if err != nil {
		return chatResponse{}, err
	}
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.config.baseURL+"/chat/completions", bytes.NewReader(requestBody))
		if err != nil {
			return chatResponse{}, err
		}
		req.Header.Set("Authorization", "Bearer "+a.config.apiKey)
		req.Header.Set("Content-Type", "application/json")
		resp, err := a.client.Do(req)
		if err != nil {
			if attempt < a.config.maxRetries && ctx.Err() == nil {
				if !sleepBeforeRetry(ctx, retryBackoff(attempt)) {
					return chatResponse{}, ctx.Err()
				}
				continue
			}
			return chatResponse{}, fmt.Errorf("chat completion request: %w", err)
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if readErr != nil {
			return chatResponse{}, readErr
		}
		if retryableStatus(resp.StatusCode) && attempt < a.config.maxRetries {
			delay := retryBackoff(attempt)
			if retryAfter, ok := parseRetryAfter(resp.Header.Get("Retry-After")); ok {
				delay = retryAfter
			}
			if !sleepBeforeRetry(ctx, delay) {
				return chatResponse{}, ctx.Err()
			}
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return chatResponse{}, fmt.Errorf("chat completion status %s: %s", resp.Status, truncateText(string(body), 1000))
		}
		var decoded chatResponse
		if err := json.Unmarshal(body, &decoded); err != nil {
			return chatResponse{}, fmt.Errorf("decode chat completion response: %w", err)
		}
		return decoded, nil
	}
}

func retryableStatus(status int) bool {
	return status == http.StatusTooManyRequests || status == http.StatusInternalServerError || status == http.StatusBadGateway || status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout
}

func retryBackoff(attempt int) time.Duration {
	if attempt > 3 {
		attempt = 3
	}
	return time.Duration(1<<attempt) * time.Second
}

func parseRetryAfter(value string) (time.Duration, bool) {
	if value == "" {
		return 0, false
	}
	if seconds, err := strconv.Atoi(value); err == nil {
		if seconds < 0 {
			seconds = 0
		}
		return time.Duration(seconds) * time.Second, true
	}
	if at, err := http.ParseTime(value); err == nil {
		return time.Until(at), true
	}
	return 0, false
}

func sleepBeforeRetry(ctx context.Context, delay time.Duration) bool {
	if delay <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func toolDefinitions() []chatTool {
	object := func(properties map[string]any, required []string) map[string]any {
		return map[string]any{
			"type":       "object",
			"properties": properties,
			"required":   required,
		}
	}
	stringParam := func(description string) map[string]any {
		return map[string]any{"type": "string", "description": description}
	}
	tools := []chatTool{
		newTool("read_file", "Read a UTF-8-ish file inside the workspace. Output may be truncated.", object(map[string]any{
			"path": stringParam("Workspace-relative file path"),
		}, []string{"path"})),
		newTool("write_file", "Write a file inside the workspace, creating parent directories. Do not use for .zuru run records.", object(map[string]any{
			"path":    stringParam("Workspace-relative file path"),
			"content": stringParam("Complete replacement file content"),
		}, []string{"path", "content"})),
		newTool("shell", "Run an ordinary shell command in the workspace. Do not invoke zuru or access .zuru with this tool.", object(map[string]any{
			"command": stringParam("Shell command to execute"),
		}, []string{"command"})),
		newTool("zuru", "Run the zuru binary with argv in the workspace and return combined stdout/stderr.", object(map[string]any{
			"args": map[string]any{
				"type":        "array",
				"description": "Arguments passed to zuru",
				"items":       map[string]any{"type": "string"},
			},
		}, []string{"args"})),
	}
	return tools
}

func newTool(name, description string, parameters map[string]any) chatTool {
	var tool chatTool
	tool.Type = "function"
	tool.Function.Name = name
	tool.Function.Description = description
	tool.Function.Parameters = parameters
	return tool
}

func (a *adapter) executeTool(ctx context.Context, req attemptRequest, workspace string, call chatToolUse) (string, int64) {
	switch call.Function.Name {
	case "read_file":
		var args struct {
			Path string `json:"path"`
		}
		if err := json.Unmarshal([]byte(call.Function.Arguments), &args); err != nil {
			return "error: invalid read_file arguments: " + err.Error(), 0
		}
		return readWorkspaceFile(workspace, args.Path, req.Condition, a.config.toolOutputMax)
	case "write_file":
		var args struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		}
		if err := json.Unmarshal([]byte(call.Function.Arguments), &args); err != nil {
			return "error: invalid write_file arguments: " + err.Error(), 0
		}
		return writeWorkspaceFile(workspace, args.Path, args.Content)
	case "shell":
		var args struct {
			Command string `json:"command"`
		}
		if err := json.Unmarshal([]byte(call.Function.Arguments), &args); err != nil {
			return "error: invalid shell arguments: " + err.Error(), 0
		}
		return runShell(ctx, req, workspace, args.Command, a.config.toolOutputMax), 0
	case "zuru":
		var args struct {
			Args []string `json:"args"`
		}
		if err := json.Unmarshal([]byte(call.Function.Arguments), &args); err != nil {
			return "error: invalid zuru arguments: " + err.Error(), 0
		}
		return runZuru(ctx, req, workspace, args.Args, a.config.toolOutputMax)
	default:
		return "error: unknown tool " + call.Function.Name, 0
	}
}

func workspaceFilePath(workspace, name string) (string, error) {
	if name == "" {
		return "", fmt.Errorf("path is empty")
	}
	if filepath.IsAbs(name) {
		return "", fmt.Errorf("absolute paths are not allowed")
	}
	path := filepath.Join(workspace, filepath.Clean(name))
	rel, err := filepath.Rel(workspace, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes workspace")
	}
	return path, nil
}

func isRunRecordPath(workspace, path string) bool {
	rel, err := filepath.Rel(workspace, path)
	if err != nil {
		return false
	}
	rel = filepath.ToSlash(rel)
	return strings.HasPrefix(rel, ".zuru/runs/")
}

func readWorkspaceFile(workspace, name, condition string, maxBytes int) (string, int64) {
	path, err := workspaceFilePath(workspace, name)
	if err != nil {
		return "error: " + err.Error(), 0
	}
	runRecord := isRunRecordPath(workspace, path)
	if runRecord && condition == "stdout-only" {
		return "error: direct run-record access is not allowed in the stdout-only condition", 0
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "error: " + err.Error(), 0
	}
	truncated, wasTruncated := truncateBytes(b, maxBytes)
	out := string(truncated)
	if wasTruncated {
		out += "\n[truncated]\n"
	}
	var zuruBytes int64
	if runRecord {
		zuruBytes = int64(len(truncated))
	}
	return out, zuruBytes
}

func writeWorkspaceFile(workspace, name, content string) (string, int64) {
	path, err := workspaceFilePath(workspace, name)
	if err != nil {
		return "error: " + err.Error(), 0
	}
	if isRunRecordPath(workspace, path) {
		return "error: writes under .zuru/runs are not allowed", 0
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return "error: " + err.Error(), 0
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		return "error: " + err.Error(), 0
	}
	return fmt.Sprintf("wrote %d bytes", len(content)), 0
}

func runShell(ctx context.Context, req attemptRequest, workspace, command string, maxBytes int) string {
	if command == "" {
		return "error: command is empty"
	}
	if blockedZuruReference(req, command) {
		return "error: use the zuru or read_file tools for zuru invocations and .zuru access"
	}
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "cmd", "/C", command)
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", command)
	}
	cmd.Dir = workspace
	cmd.Env = append(os.Environ(), "ZURU_BIN="+req.ZuruBin)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	truncated, wasTruncated := truncateBytes(out.Bytes(), maxBytes)
	result := string(truncated)
	if wasTruncated {
		result += "\n[truncated]\n"
	}
	if err != nil {
		result += "\nexit error: " + err.Error() + "\n"
	}
	if result == "" {
		return "command completed with no output"
	}
	return result
}

func blockedZuruReference(req attemptRequest, command string) bool {
	if strings.Contains(command, ".zuru") || strings.Contains(command, "ZURU_BIN") || strings.Contains(command, req.ZuruBin) {
		return true
	}
	for _, field := range strings.FieldsFunc(command, func(r rune) bool {
		return strings.ContainsRune(" \t\n|;&()<>", r)
	}) {
		if field == "zuru" {
			return true
		}
	}
	return false
}

func runZuru(ctx context.Context, req attemptRequest, workspace string, args []string, maxBytes int) (string, int64) {
	if len(args) == 0 {
		return "error: zuru args are empty", 0
	}
	if !zuruCommandAllowed(req.Condition, args) {
		return "error: this zuru command is not allowed in the " + req.Condition + " condition", 0
	}
	cmd := exec.CommandContext(ctx, req.ZuruBin, args...)
	cmd.Dir = workspace
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	truncated, wasTruncated := truncateBytes(out.Bytes(), maxBytes)
	result := string(truncated)
	zuruBytes := int64(len(truncated))
	if wasTruncated {
		result += "\n[truncated]\n"
	}
	if err != nil {
		result += "\nexit error: " + err.Error() + "\n"
	}
	if result == "" {
		result = "zuru completed with no output"
	}
	return result, zuruBytes
}

func zuruCommandAllowed(condition string, args []string) bool {
	command := ""
	skipValue := false
	for _, arg := range args {
		if skipValue {
			skipValue = false
			continue
		}
		if arg == "--format" {
			skipValue = true
			continue
		}
		if strings.HasPrefix(arg, "--format=") || strings.HasPrefix(arg, "-") {
			continue
		}
		command = arg
		break
	}
	if command == "" {
		return false
	}
	if command == "run" || command == "list" {
		return true
	}
	return condition != "stdout-only" && command == "show"
}

func truncateBytes(b []byte, maxBytes int) ([]byte, bool) {
	if maxBytes < 1 || len(b) <= maxBytes {
		return b, false
	}
	return b[:maxBytes], true
}

func truncateText(text string, maxBytes int) string {
	truncated, wasTruncated := truncateBytes([]byte(text), maxBytes)
	if wasTruncated {
		return string(truncated) + "…"
	}
	return text
}
