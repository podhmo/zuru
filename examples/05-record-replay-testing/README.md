# 05-record-replay-testing

Learn the two-layer Taskfile testing strategy:

1. pure helper logic: ordinary tagged Go tests
2. task execution and output-dependent control flow: zuru command record/replay

## Pure helper test

`classifyOutput` does not call zuru intrinsics, so `taskfile_test.go` can test it as ordinary Go code:

```sh
go test -tags task .
```

When running from the repository root instead:

```sh
go test -tags task ./examples/05-record-replay-testing
```

Do not call `task.Output`, `task.Run`, or other intrinsics from compiled Go tests. Their compiled implementations are tooling stubs and panic with `minigo intrinsic`.

## Record and replay

The checked-in fixture is `testdata/zuru/default.trace.jsonl`. Run without executing the recorded `printf` subprocess:

```sh
zuru run --replay-commands testdata/zuru/default.trace.jsonl
```

Observe replay mode:

```sh
zuru run --replay-commands testdata/zuru/default.trace.jsonl |
  jq -r 'select(.type == "cmd.start" or .type == "log" or .type == "run.end") | [.type, .data.command_mode, .data.message, .data.status] | @tsv'
```

Regenerate the fixture after intentional Taskfile or command behavior changes:

```sh
zuru run --record-commands testdata/zuru/default.trace.jsonl
```

Then review the diff before committing. Recorded stdout and stderr are verbatim and can contain secrets in real projects.

## What replay does and does not do

Replay reproduces recorded stdout, stderr, and exit codes so output-dependent branches can be tested deterministically. It does not recreate files written by the original subprocess and it is not a filesystem snapshot. Run records under `.zuru/runs/` are observability artifacts, not replay fixtures.

## Side effects

Record/replay in this example writes only the fixture when recording. Apart from zuru's run record, the replay run writes no files.
