# 08-output-formats

Learn how the canonical JSONL stream relates to human-oriented text output and quiet execution.

## Run

```sh
zuru --format text run
zuru run --quiet
zuru run --quiet Fail
```

`Fail` is expected to exit with status 1. The first two commands are expected to succeed.

## Observe

- default output is JSONL and remains the machine-readable contract.
- `--format text` renders a lossy human-oriented view of the same run.
- text output keeps semantic logs, command lines, command output, and failures readable without a `jq` pipeline.
- a successful quiet run prints nothing. Use it only when the realtime stream is not consumed.
- a failing quiet run prints only error diagnostics and the terminal status.
- text and quiet invocations mirror the full JSONL event stream to a diagnostic log. Successful runs delete it; failures retain it and print its path.
- diagnostic logs may contain command output verbatim, including secrets. Treat retained logs as sensitive artifacts.

Compare the shapes explicitly:

```sh
zuru --format jsonl run
zuru --format text run
ZURU_REPORT_FORMAT=text zuru run
zuru run --quiet
```

`--format` overrides `ZURU_REPORT_FORMAT` and may appear before or after the command.

## Side effects

Successful text and quiet runs create and delete a temporary diagnostic log. Failed runs retain that log under the OS temporary directory. The tasks write no project files.
