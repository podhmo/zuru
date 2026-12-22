# Events, record/replay, and troubleshooting

This is the consumer-side reference for agents and the failure-triage reference
for humans using zuru through an agent.

## Consume stdout as JSONL

In the default format, every operational line on stdout is one JSON object.
Help is the plain-text exception. Retrieve the canonical JSON Schema from the
binary instead of transcribing event shapes by hand:

```sh
zuru help events > zuru-events.schema.json
```

`zuru list` emits `task.info.data.params` for positional ordering and variadic
metadata, plus additive `params_schema` for the named `--task-json` `params`
object. Unnamed parameters and duplicate blank `_` or implementation parameter
names use unique `argN`-style machine names in both places; a single `_` remains
usable as `_`. Treat `run.end` as the terminal status:

```sh
zuru run Build > events.jsonl
jq -r 'select(.type=="run.end") | .data.status + " exit=" + (.data.exit_code|tostring)' events.jsonl
```

Useful fields:

| Field | Use |
| --- | --- |
| `type` | event kind such as `task.start`, `cmd.stdout`, `error`, `run.end` |
| `seq` | total ordering of emitted events in this process |
| `run_id` | correlation within one zuru process |
| `span_id` / `parent_span_id` | causal task/command structure |
| `task` | owning task when zuru knows it |
| `data` | type-specific payload |

`seq` is emission order, not causal order. Use span fields to rebuild parent/child
relationships. Do not infer attribution when `task` or `span_id` is absent;
absence means zuru did not know it. `run.end.task_started_count` counts emitted
`task.start` invocations, while `run.end.task_info_count` counts emitted
`task.info` discovery events. `run.end.exit_code` is zuru's own broad
exit status; a Taskfile `os.Exit(N)` request is reported as error object
`requested_exit_code`, never propagated as zuru's process status.

Useful event types:

| Type | Meaning |
| --- | --- |
| `run.start` / `run.end` | invocation metadata and terminal status |
| `task.info` | discovered task from `list` |
| `task.start` / `task.end` | task lifecycle |
| `dep.edge` / `task.skip` | dependency graph and dedup |
| `cmd.start` / `cmd.stdout` / `cmd.stderr` / `cmd.end` | subprocess lifecycle and output |
| `script.output` | ordinary script stdout/stderr write |
| `log` | semantic `task.Log` event |
| `load.entry` / `load.package` | explicit file set and source package loading |
| `effect.start` / `effect.end` | selected filesystem/environment effects |
| `error` | run-level error object |

## Choose realtime stdout versus the stored record

Use `--format text` only for human-oriented reading. It is a lossy presentation
convenience, not a machine contract; agents should consume the default JSONL
directly rather than scraping the rendered form. Exact output flags and command
spelling live in `zuru help --long`.

Every `zuru run` also stores the full JSONL event stream in
`.zuru/runs/<run_id>.jsonl` under the Taskfile directory. JSONL, text, and
quiet stdout are projections of that same record. Use `zuru show` for ad-hoc
failure inspection instead of re-running a task or scraping text output:

```sh
zuru show last --failed
zuru show last --task Build
zuru list | jq -r 'select(.type=="task.info") | [.data.name,.data.doc] | @tsv'
```

After fixing the underlying cause, `zuru run --rerun-failed last` reruns
outermost failed task invocations from the previous stored run. It restores
typed arguments and the recorded file set, but starts a fresh run rather than
replaying dependency completion state. If preparation or successful siblings
are non-idempotent, inspect the graph first and consider whether an explicit
narrower task invocation is safer.

`zuru run --quiet` / `-q` is the opt-in mode for side-effect-only execution:
successful runs print nothing. Do not use quiet mode when consuming events in
realtime; inspect the persistent run record afterward when a quiet run fails.
Treat that record as sensitive because command/script output is stored
verbatim. Do not delete `.zuru/runs` as if it were a temporary cache: zuru
does not automatically delete records, and they are inputs to `zuru show` and
`--rerun-failed`. Apply the project's retention policy explicitly. If the
record could not be written completely, zuru reports an internal error and
`run_record_incomplete`.

## stderr is not part of the JSONL contract

zuru itself writes operational output to stdout. If raw bytes appear on process
stderr, treat them as a boundary violation or third-party/runtime output, not as
JSONL.

## Error classification

Classify by `error.kind` before choosing a fix.

| kind | Typical meaning | First action |
| --- | --- | --- |
| `usage` | unknown task, bad arguments, invalid CLI combination | inspect `zuru list` and invocation JSON |
| `load` | file missing, parse/loading initialization failure | inspect `-f` file set and paths |
| `trap` | minigo runtime reached unresolved/unsupported behavior | read trap code and innermost source location |
| `panic` | unrecovered script panic | compare the Taskfile logic with ordinary Go |
| `task` | task returned a non-nil error | inspect the task implementation |
| `dependency` | dependency invocation failed or cycle detected | inspect failing dependency first, then graph shape |
| `exit` | Taskfile called `os.Exit` before task completion | use error return instead; inspect `requested_exit_code` |
| `command` | subprocess failed or could not execute | inspect argv, cwd, exit code, stdout/stderr events |
| `effect` | filesystem/environment effect failed or unsupported in dry-run | inspect operation/path and coverage boundary |
| `replay` | command fixture mismatch or fixture IO failure | inspect trace fixture and invocation ordering/key |
| `cancelled` | SIGINT/SIGTERM cancellation | inspect whether child cleanup completed |
| `internal` | zuru invariant violation | report as a zuru bug |

For long wrapped messages, read the innermost error first. Dependency and cycle
failures can repeat outer traceback frames. When the failure is a minigo trap,
host/source boundary question, or unsupported interpreted-Go behavior, switch
to the `minigo-agent-guide` instead of treating zuru as the root cause.

## Record and replay command traces

Record real commands while executing them:

```sh
zuru run --record-commands trace.jsonl Build
```

Replay those stdout/stderr/exit-code results without executing the commands:

```sh
zuru run --replay-commands trace.jsonl Build
```

Use replay to test task composition and output-dependent control flow. Do not
use it as a filesystem snapshot: files created by commands are not recreated.
The fixture contains captured stdout/stderr verbatim and may contain secrets;
review it before committing. Commands whose working directory is inside the
Taskfile directory are replayed through taskfile-relative `dir_rel`, so those
fixtures can move with the checkout; commands outside that tree remain
absolute-path-dependent.

A command absent from the fixture is a test-infrastructure failure, not a normal
command failure. Keep the invocation close to the recorded one, including argv,
working directory, environment-relevant behavior, and parallelism. Stdin keying
constraints are in `zuru help --long`; non-rewindable streaming stdin cannot be used
for record/replay.

## Common symptoms and next actions

| Symptom | Likely cause | Next action |
| --- | --- | --- |
| `unknown command X` | typo or unsupported command name | run `zuru help` and compare the command inventory |
| `no task "X"` | invalid task shape, wrong file set, or typo | compare with `zuru list` and task shape rules |
| task appears in `list` but runtime says undefined helper | helper is in an unloaded sibling file | pass repeated `-f` |
| editor cannot resolve `github.com/podhmo/zuru/task` | module does not require zuru | run `zuru doctor`; add module dependency |
| `go test ./...` ignores Taskfile | `//go:build task` excludes it | use `-tags task` for whole-package checks |
| dry-run branch differs from real run | `task.Output` is empty in dry-run | use record/replay for output-dependent branches |
| dry-run fails at `os.Create` | returned-handle APIs are conservative unsupported | use `os.WriteFile` when possible |
| no `effect.*` for `f.WriteString` or `f.Sync` | returned file-handle methods are outside selected coverage | treat filesystem effect tracing as selected coverage, not complete capture |
| raw text appears on stderr | external process or host-internal output boundary | inspect third-party/runtime behavior and report a zuru bug if script output bypassed capture |

The detailed exploration evidence is in
[`docs/sketch/ja/2026-12-20-bare-binary-exploration.md`](../../../docs/sketch/ja/2026-12-20-bare-binary-exploration.md).
