# 01-taskfile-basics

Learn how exported Go functions become zuru tasks and how typed arguments are passed. The complete invocation syntax is in `zuru help`; this example keeps only the smallest useful forms.

## Run

```sh
zuru doctor
zuru list
zuru run
zuru run 'Greet:podhmo,2,true'
zuru run --task-json '{"name":"Greet","params":{"name":"podhmo","count":2,"excited":true}}'
```

## Observe

- `zuru doctor` checks local setup before `list` or `run` failures are interpreted as Taskfile problems.
- `zuru list` emits one `task.info` event per supported exported function.
- `Default` is selected when `zuru run` has no task argument.
- positional scalar arguments are parsed using the Go parameter types.
- use `--task-json` when machine-generated invocation needs exact values.
- `task.Log` emits semantic `log` events; `fmt.Println` emits incidental `script.output`.

Useful filters:

```sh
zuru list | jq -r 'select(.type == "task.info") | [.data.name, .data.doc] | @tsv'
zuru run | jq -r 'select(.type == "log" or .type == "script.output") | [.type, .task, (.data.message // .data.text)] | @tsv'
```

Apart from zuru's run record under `.zuru/runs/`, there is no filesystem side effect in this example.
