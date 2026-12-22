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
