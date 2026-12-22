# 04-files-dry-run

Learn how selected filesystem effects appear in dry-run and traced real runs, and how `task.Target` performs an explicit mtime-based up-to-date check.

## Run

Start clean, then compare the three modes:

```sh
zuru run Clean
zuru run --dry-run
test ! -e out/generated.txt && echo 'dry-run did not write'

zuru run --trace-effects
cat out/generated.txt

zuru run
```

The second real `zuru run` should log `up-to-date true` because `out/generated.txt` is newer than `Taskfile.go`.

## Observe

```sh
zuru run --dry-run | jq -r 'select(.type | test("^effect\\.")) | [.type, .data.status, .data.path] | @tsv'
zuru run --trace-effects | jq -r 'select(.type | test("^effect\\.")) | [.type, .data.status, .data.path] | @tsv'
zuru run | jq -r 'select(.type == "log") | .data.message'
```

Important points:

- dry-run still evaluates ordinary Go control flow and `task.Target`.
- filesystem mutations planned through covered package-level APIs emit `effect.start/end` with skipped status in dry-run.
- `--trace-effects` emits the same shape for a real run, with real mutations.
- `task.Target` is an explicit helper, not an automatic content-hash cache.

## Coverage boundary

This example intentionally uses `os.MkdirAll` and `os.WriteFile`, which are clear package-level mutators. APIs returning file handles, writes through those handles, host-internal writes, and subprocess-internal writes are not a complete filesystem audit trail. Prefer `os.WriteFile` when the complete content is known and dry-run clarity matters.

## Cleanup

```sh
zuru run Clean
```

`out/` is the only task-managed side-effect location. zuru also writes its run record under `.zuru/runs/`.
