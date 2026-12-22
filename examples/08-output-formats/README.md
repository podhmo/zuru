# 08-output-formats

Learn how the canonical JSONL stream relates to human-oriented text output and quiet execution.

## Run

```sh
zuru --format text run
zuru run --quiet
zuru run --quiet Fail
zuru show last --failed
```

`Fail` is expected to exit with status 1. The first two commands and the final `zuru show` are expected to succeed.

## Observe

- default output is JSONL and remains the machine-readable contract.
- `--format text` renders a lossy human-oriented view of the same run.
- text output keeps semantic logs, command lines, command output, and failures readable without a `jq` pipeline.
- a successful quiet run prints nothing. Use it only when the realtime stream is not consumed.
- a failing quiet run prints only error diagnostics and the terminal status.
- JSONL, text, and quiet output are projections of the same full run record. Failed runs print the record path in the terminal status; inspect failure-scoped events with `zuru show last --failed` without starting a new run.
- run records may contain command output verbatim, including secrets. Treat retained records as sensitive artifacts.

Compare the shapes explicitly:

```sh
zuru --format jsonl run
zuru --format text run
ZURU_REPORT_FORMAT=text zuru run
zuru run --quiet
```

`--format` overrides `ZURU_REPORT_FORMAT` and may appear before or after the command.

## Side effects

Each run writes a persistent record under `.zuru/runs/` in this example directory. The tasks write no other project files.
