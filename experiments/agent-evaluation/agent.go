package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	agentSchemaVersion  = 1
	maxAgentAttempts    = 3
	agentAttemptTimeout = 10 * time.Minute
	agentEpisodeTimeout = 20 * time.Minute
)

type AgentAdapter interface {
	Attempt(ctx context.Context, req AgentAttemptRequest) (AgentAttemptResult, error)
}

type AgentAttemptRequest struct {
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

type AgentAttemptResult struct {
	InputTokens              *int64 `json:"input_tokens,omitempty"`
	OutputTokens             *int64 `json:"output_tokens,omitempty"`
	CachedInputTokens        *int64 `json:"cached_input_tokens,omitempty"`
	TotalTokens              *int64 `json:"total_tokens,omitempty"`
	ZuruOutputBytesInContext *int64 `json:"zuru_output_bytes_in_context,omitempty"`
}

type episodeMetrics struct {
	SchemaVersion                int    `json:"schema_version"`
	Case                         string `json:"case"`
	Matrix                       string `json:"matrix"`
	Condition                    string `json:"condition"`
	Model                        string `json:"model"`
	Episode                      int    `json:"episode"`
	Success                      bool   `json:"success"`
	AttemptsToSuccess            *int   `json:"attempts_to_success"`
	Attempts                     int    `json:"attempts"`
	InputTokens                  *int64 `json:"input_tokens"`
	OutputTokens                 *int64 `json:"output_tokens"`
	CachedInputTokens            *int64 `json:"cached_input_tokens"`
	TotalTokens                  *int64 `json:"total_tokens"`
	ZuruOutputBytesInContext     *int64 `json:"zuru_output_bytes_in_context"`
	OracleFeedbackBytesInContext int64  `json:"oracle_feedback_bytes_in_context"`
	DurationMS                   int64  `json:"duration_ms"`
	ZuruRevision                 string `json:"zuru_revision"`
	AgentAdapterRevision         string `json:"agent_adapter_revision"`
	CaseSetRevision              string `json:"case_set_revision"`
	Error                        string `json:"error,omitempty"`
}

type agentEvaluationConfig struct {
	Condition       string
	Model           string
	Episodes        int
	AdapterRevision string
	ZuruRevision    string
	CaseSetRevision string
}

type processAgentAdapter struct {
	command string
}

func (p processAgentAdapter) Attempt(ctx context.Context, req AgentAttemptRequest) (AgentAttemptResult, error) {
	var result AgentAttemptResult
	payload, err := json.Marshal(req)
	if err != nil {
		return result, err
	}
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "cmd", "/C", p.command)
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", p.command)
	}
	cmd.Dir = req.Workspace
	cmd.Env = append(os.Environ(),
		"ZURU_BIN="+req.ZuruBin,
		"ZURU_CASE="+req.Case,
		"ZURU_CONDITION="+req.Condition,
		"ZURU_WORKSPACE="+req.Workspace,
		"ZURU_EPISODE="+strconv.Itoa(req.Episode),
		"ZURU_ATTEMPT="+strconv.Itoa(req.Attempt),
	)
	cmd.Stdin = bytes.NewReader(payload)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			return result, fmt.Errorf("agent adapter: %w", err)
		}
		return result, fmt.Errorf("agent adapter: %w: %s", err, detail)
	}
	decoder := json.NewDecoder(&stdout)
	if err := decoder.Decode(&result); err != nil {
		return result, fmt.Errorf("decode agent adapter result: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			err = fmt.Errorf("multiple JSON values")
		}
		return result, fmt.Errorf("decode agent adapter result: %w", err)
	}
	if err := validateAgentAttemptResult(result); err != nil {
		return result, err
	}
	return result, nil
}

func validateAgentAttemptResult(result AgentAttemptResult) error {
	for _, item := range []struct {
		name  string
		value *int64
	}{
		{name: "input_tokens", value: result.InputTokens},
		{name: "output_tokens", value: result.OutputTokens},
		{name: "cached_input_tokens", value: result.CachedInputTokens},
		{name: "total_tokens", value: result.TotalTokens},
	} {
		if item.value != nil && *item.value < 0 {
			return fmt.Errorf("agent adapter returned negative %s", item.name)
		}
	}
	if result.ZuruOutputBytesInContext != nil && *result.ZuruOutputBytesInContext < 0 {
		return fmt.Errorf("agent adapter returned negative zuru_output_bytes_in_context")
	}
	return nil
}

type optionalTokenSum struct {
	sum      int64
	seen     bool
	complete bool
}

func newOptionalTokenSum() optionalTokenSum {
	return optionalTokenSum{complete: true}
}

func (s *optionalTokenSum) add(value *int64) {
	if value == nil {
		s.complete = false
		return
	}
	s.seen = true
	s.sum += *value
}

func (s optionalTokenSum) value() *int64 {
	if !s.seen || !s.complete {
		return nil
	}
	value := s.sum
	return &value
}

type tokenAggregate struct {
	input  optionalTokenSum
	output optionalTokenSum
	cached optionalTokenSum
	total  optionalTokenSum
}

func newTokenAggregate() tokenAggregate {
	return tokenAggregate{
		input:  newOptionalTokenSum(),
		output: newOptionalTokenSum(),
		cached: newOptionalTokenSum(),
		total:  newOptionalTokenSum(),
	}
}

func (a *tokenAggregate) add(result AgentAttemptResult) {
	a.input.add(result.InputTokens)
	a.output.add(result.OutputTokens)
	a.cached.add(result.CachedInputTokens)
	a.total.add(result.TotalTokens)
}

func evaluateAgentEpisodes(ctx context.Context, adapter AgentAdapter, zuruBin string, cases []evalCase, parent string, config agentEvaluationConfig) []episodeMetrics {
	out := make([]episodeMetrics, 0, len(cases)*config.Episodes)
	for _, c := range cases {
		for episode := 1; episode <= config.Episodes; episode++ {
			out = append(out, runAgentEpisode(ctx, adapter, zuruBin, c, parent, episode, config))
		}
	}
	return out
}

func runAgentEpisode(ctx context.Context, adapter AgentAdapter, zuruBin string, c evalCase, parent string, episode int, config agentEvaluationConfig) episodeMetrics {
	started := time.Now()
	metrics := episodeMetrics{
		SchemaVersion:        agentSchemaVersion,
		Case:                 c.ID,
		Matrix:               c.Matrix,
		Condition:            config.Condition,
		Model:                config.Model,
		Episode:              episode,
		ZuruRevision:         config.ZuruRevision,
		AgentAdapterRevision: config.AdapterRevision,
		CaseSetRevision:      config.CaseSetRevision,
	}
	episodeCtx, cancel := context.WithTimeout(ctx, agentEpisodeTimeout)
	defer cancel()
	episodeCase := c
	episodeCase.ID = fmt.Sprintf("%s-episode-%d", c.ID, episode)
	workspace, err := prepareWorkspace(episodeCase, parent)
	if err != nil {
		return failAgentEpisode(metrics, started, "prepare workspace: %v", err)
	}
	setup, setupPass := runSteps(zuruBin, workspace, c.Setup)
	if !setupPass {
		for _, step := range setup {
			if !step.Pass {
				return failAgentEpisode(metrics, started, "setup %q failed: %s", step.Name, step.Message)
			}
		}
		return failAgentEpisode(metrics, started, "setup failed")
	}

	tokens := newTokenAggregate()
	zuruOutputBytes := newOptionalTokenSum()
	feedback := ""
	for attempt := 1; attempt <= maxAgentAttempts; attempt++ {
		if err := episodeCtx.Err(); err != nil {
			return failAgentEpisode(metrics, started, "episode timeout: %v", err)
		}
		metrics.Attempts = attempt
		metrics.OracleFeedbackBytesInContext += int64(len(feedback))
		req := AgentAttemptRequest{
			SchemaVersion:  agentSchemaVersion,
			Case:           c.ID,
			Matrix:         c.Matrix,
			Condition:      config.Condition,
			Model:          config.Model,
			Episode:        episode,
			Attempt:        attempt,
			MaxAttempts:    maxAgentAttempts,
			Workspace:      workspace,
			Prompt:         c.Prompt,
			OracleFeedback: feedback,
			ZuruBin:        zuruBin,
		}
		attemptCtx, cancelAttempt := context.WithTimeout(episodeCtx, agentAttemptTimeout)
		result, err := adapter.Attempt(attemptCtx, req)
		cancelAttempt()
		if err != nil {
			return failAgentEpisode(metrics, started, "attempt %d: %v", attempt, err)
		}
		if err := validateAgentAttemptResult(result); err != nil {
			return failAgentEpisode(metrics, started, "attempt %d: %v", attempt, err)
		}
		tokens.add(result)
		zuruOutputBytes.add(result.ZuruOutputBytesInContext)

		checks, pass := runOracleChecks(zuruBin, workspace, c.Checks)
		if pass {
			metrics.Success = true
			attemptsToSuccess := attempt
			metrics.AttemptsToSuccess = &attemptsToSuccess
			break
		}
		feedback = oracleFeedback(checks)
	}
	metrics.ZuruOutputBytesInContext = zuruOutputBytes.value()
	metrics.InputTokens = tokens.input.value()
	metrics.OutputTokens = tokens.output.value()
	metrics.CachedInputTokens = tokens.cached.value()
	metrics.TotalTokens = tokens.total.value()
	metrics.DurationMS = time.Since(started).Milliseconds()
	return metrics
}

func failAgentEpisode(metrics episodeMetrics, started time.Time, format string, args ...any) episodeMetrics {
	metrics.Error = fmt.Sprintf(format, args...)
	metrics.DurationMS = time.Since(started).Milliseconds()
	return metrics
}

func runOracleChecks(zuruBin, workspace string, checks []check) ([]checkResult, bool) {
	out := make([]checkResult, 0, len(checks))
	pass := true
	for _, chk := range checks {
		result := runCheck(zuruBin, workspace, chk)
		out = append(out, result)
		if !result.Pass {
			pass = false
		}
	}
	return out, pass
}

func oracleFeedback(results []checkResult) string {
	var b strings.Builder
	for _, result := range results {
		if result.Pass {
			continue
		}
		fmt.Fprintf(&b, "check %q failed", result.Name)
		if result.Exit != 0 || result.StartError == "" {
			fmt.Fprintf(&b, ": exit=%d", result.Exit)
		}
		if result.StartError != "" {
			fmt.Fprintf(&b, ": %s", result.StartError)
		}
		b.WriteByte('\n')
		if result.Output != "" {
			b.WriteString("output:\n")
			b.WriteString(result.Output)
			if !strings.HasSuffix(result.Output, "\n") {
				b.WriteByte('\n')
			}
		}
	}
	return b.String()
}

func detectZuruRevision(zuruBin string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, zuruBin, "version")
	output, err := cmd.Output()
	if err != nil {
		return ""
	}
	scanner := bufio.NewScanner(bytes.NewReader(output))
	for scanner.Scan() {
		var event struct {
			Type string         `json:"type"`
			Data map[string]any `json:"data"`
		}
		if json.Unmarshal(scanner.Bytes(), &event) != nil || event.Type != "version" {
			continue
		}
		if revision, ok := event.Data["zuru_revision"].(string); ok && revision != "" {
			return revision
		}
		if version, ok := event.Data["zuru"].(string); ok {
			return version
		}
	}
	return ""
}

func detectCaseSetRevision(casesDir string) string {
	cmd := exec.Command("git", "-C", casesDir, "rev-parse", "HEAD")
	output, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(output))
}
