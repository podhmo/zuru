# 08-output-formats

Learn when to consume realtime stdout and when to inspect the stored run record.

## Run

```sh
zuru --format text run
zuru run --quiet
zuru run --quiet Fail
zuru show last --failed
```

`Fail` is expected to exit with status 1. The first two commands and the final `zuru show` are expected to succeed.

## Observe

- default JSONL is the machine-readable contract.
- `--format text` renders a lossy human-oriented view of the same run.
- use quiet mode only when no consumer needs the realtime stream.
- JSONL, text, and quiet stdout are projections of the same full run record.
- failed runs print the record path in the terminal status; inspect failure-scoped events with `zuru show last --failed` without starting a new run.
- run records may contain command output verbatim, including secrets. Treat retained records as sensitive artifacts.

Exact flag precedence and output-mode details are in `zuru help --long`; this example keeps only the realtime-versus-stored decision.

## Side effects

Each run writes a persistent record under `.zuru/runs/` in this example directory. The tasks write no other project files.
