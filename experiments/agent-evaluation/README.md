# agent-evaluation

This experiment validates the A–I evaluation case set and runs E1 agent measurement episodes.

## Validate case solutions

```sh
go run . -zuru /path/to/zuru
```

Use `-case <id>` for one case and `-work <dir>` to keep prepared workspaces. A `-work` directory can be reused; each case workspace is recreated before use.

## Run agent measurement

```sh
go run . \
  -zuru /path/to/zuru \
  -agent '/path/to/agent-adapter --model example-model' \
  -model example-model \
  -condition run-store \
  -adapter-revision example-revision \
  -out rows.json
```

`-agent` is a shell command run once per attempt in the case workspace. The harness writes one `AgentAttemptRequest` JSON object to stdin. The command must inspect or edit the workspace and write one JSON object to stdout with provider-reported token usage and measured context bytes:

```json
{
  "input_tokens": 0,
  "output_tokens": 0,
  "cached_input_tokens": 0,
  "total_tokens": 0,
  "zuru_output_bytes_in_context": 0
}
```

Omit token fields the provider does not report; do not estimate them from bytes. Omit `zuru_output_bytes_in_context` when the adapter did not measure the zuru output actually injected into the agent context. The harness aggregates attempts, runs the hidden oracle after each attempt, and sends only check name, exit code, and command output as feedback on the next attempt. `stdout_contains` expectations and solution files are not exposed.

The adapter also receives `ZURU_BIN`, `ZURU_CASE`, `ZURU_CONDITION`, `ZURU_WORKSPACE`, `ZURU_EPISODE`, and `ZURU_ATTEMPT` environment variables. Measurement rows follow `docs/sketch/ja/2026-12-22-agent-evaluation-protocol.md`: three episodes per case by default, at most three attempts per episode, ten minutes per attempt, and twenty minutes per episode.

## OpenAI-compatible reference adapter

`openaiadapter/` is an experiment-scoped concrete adapter for OpenAI-compatible Chat Completions APIs. Build it once, then pass the binary as `-agent`:

```sh
go -C experiments/agent-evaluation build -o /tmp/zuru-e1-openai-adapter ./openaiadapter
cd experiments/agent-evaluation
OPENAI_API_KEY=... go run . \
  -zuru /path/to/zuru \
  -agent /tmp/zuru-e1-openai-adapter \
  -model example-model \
  -condition run-store \
  -out rows.json
```

`OPENAI_BASE_URL` can point at another OpenAI-compatible endpoint. `E1_OPENAI_API_KEY` is accepted when `OPENAI_API_KEY` is unset. For Sarashina API, set `SARASHINA_API_KEY` and `-model sarashina3.2-mini-thinking`; when no OpenAI key or explicit base URL is set, the adapter uses `https://api.sarashina.ai/v1` and preserves Sarashina's encrypted `reasoning` field across tool rounds. `E1_REASONING_EFFORT=low|medium|high` can be set for Sarashina thinking models. `E1_AGENT_MAX_STEPS`, `E1_AGENT_MAX_RETRIES`, and `E1_TOOL_OUTPUT_BYTES` override the default 24 model/tool steps, 3 retries honoring `Retry-After` for rate limits and transient upstream errors, and 12000-byte per-tool output cap.

The reference adapter exposes file, shell, and zuru tools to the model. It routes zuru invocations through a dedicated tool so returned zuru output bytes can be measured, and rejects direct shell access to zuru or `.zuru` as a cooperative measurement guard. This is not a security sandbox; run it only against the trusted evaluation case set. Sarashina API rejects access from outside Japan with `403 Forbidden`; run measurement from a Japan-network machine rather than a foreign CI/VM egress.

For copy-paste operator prompts and a command runbook for local full-matrix measurement, see [`prompts/full-matrix-local.md`](prompts/full-matrix-local.md). Because the adapter prefers `OPENAI_API_KEY` over `SARASHINA_API_KEY`, unset `OPENAI_API_KEY` in a Sarashina measurement shell.
