# Migration guide: `diagnostic_log_path` to `run_record_path`

This guide is for consumers that read zuru's terminal `run.end` event before event schema version 4.

## What changed

Schema v3 and earlier could expose these fields in `run.end.data`:

```json
{
  "diagnostic_log_path": "/tmp/zuru-diagnostic-....jsonl",
  "diagnostic_log_incomplete": true
}
```

Schema v4 removes both fields. The canonical fields are now:

```json
{
  "run_record_path": "/path/to/project/.zuru/runs/run-....jsonl",
  "run_record_incomplete": true
}
```

The meaning changed as well as the names:

| old diagnostic log | new run record |
| --- | --- |
| temporary mirror used mainly for text/quiet failure diagnostics | persistent full event stream for `zuru run` |
| often removed after success | retained after success |
| stored outside the project in an OS temporary location | stored in `.zuru/runs/` under the Taskfile directory |
| not a query input | queryable with `zuru show` and reusable by `--rerun-failed` |

## Required consumer migration

1. Replace `run.end.data.diagnostic_log_path` with `run.end.data.run_record_path`.
2. Replace `run.end.data.diagnostic_log_incomplete` with `run.end.data.run_record_incomplete`.
3. During a mixed-version transition, read the new field first and only then fall back to the old field:

   ```python
   data = run_end["data"]
   record_path = data.get("run_record_path") or data.get("diagnostic_log_path")
   incomplete = data.get("run_record_incomplete", data.get("diagnostic_log_incomplete", False))
   ```

4. Do not treat the presence of a record as evidence of failure. Successful `zuru run` invocations also leave records.
5. Do not delete `.zuru/runs` as if it were a temporary directory. It is persistent project-local state used by `zuru show` and potentially by `zuru run --rerun-failed`.
6. Prefer `zuru show` for failure inspection instead of assuming direct file layout is the primary interface. Direct consumers may read the JSONL record, but should treat it as sensitive data.

## Secret handling

Run records can contain command arguments, command output, script output, task arguments, and error messages verbatim. They may therefore contain secrets even when zuru does not intentionally record environment variables.

Consumers and operators should:

- keep `.zuru/runs` out of version control; zuru creates `.zuru/runs/.gitignore` by default
- preserve owner-only file permissions and avoid copying records into shared artifacts or chat logs
- avoid passing secrets as command arguments or writing them to stdout/stderr in Taskfiles
- apply an explicit retention procedure instead of committing or uploading old records

The project-side retention policy is documented in [docs/ja/run-record-retention.md](ja/run-record-retention.md). zuru does not automatically delete records in v0.1.0.

## Cleanup migration

If an old integration cleaned up `diagnostic_log_path` after reading a failed run, do not reuse that logic unchanged for `run_record_path`. The new record is intentionally persistent. Deleting it immediately removes the input to later inspection or rerun workflows.

A migration-safe pattern is:

1. read or query the record you need;
2. store only the derived summary in your own system;
3. leave the zuru record in place;
4. prune old complete records separately under the project retention policy.

## Compatibility notes

- The event schema version is `v:4` on every event line.
- `run_record_path` is emitted by `zuru run`; query commands such as `zuru show` do not create a new run record.
- `run_record_incomplete` indicates that writing the persistent record failed or was incomplete. It does not mean the task itself was incomplete.
- Run records are newline-delimited event JSON, but consumers should use `zuru help events` for the schema of the binary they are integrating with rather than hard-coding field lists from documentation alone.
