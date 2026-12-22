# 01-taskfile-basics

Learn how exported Go functions become zuru tasks, how doc comments appear in discovery output, and how typed arguments are passed.

## Run

```sh
zuru doctor
zuru list
zuru run
zuru run 'Greet:podhmo,2,true'
zuru run --task-json '{"name":"Greet","params":{"name":"podhmo","count":2,"excited":true}}'
zuru run --task-json '{"name":"Tags","params":{"values":["alpha","beta"]}}'
zuru run 'Join:alpha,beta'
ZURU_EXAMPLE_NAME=podhmo zuru run Whoami
```

## Observe

- `zuru doctor` emits `doctor.check` events for the Taskfile, build tag, module, zuru dependency, and named-file smoke check.
- `zuru list` emits one `task.info` event per supported exported function.
- `Default` is selected when `zuru run` has no task argument.
- positional scalar arguments are parsed using the Go parameter types.
- `[]string` parameters require `--task-json`.
- variadic `...string` parameters accept trailing positional values.
- `task.Log` emits semantic `log` events; `fmt.Println` emits incidental `script.output`.
- top-level `task` and `span_id` fields carry attribution when zuru knows it.

Useful filters:

```sh
zuru list | jq -r 'select(.type == "task.info") | [.data.name, .data.doc] | @tsv'
zuru run | jq -r 'select(.type == "log" or .type == "script.output") | [.type, .task, (.data.message // .data.text)] | @tsv'
```

## Notes

Use `--task-json` for commas, whitespace, empty strings, arrays, booleans, and integers when exact machine-generated invocation matters. `ZURU_EXAMPLE_NAME` is optional and intentionally not a secret.

Apart from zuru's run record under `.zuru/runs/`, there is no filesystem side effect in this example.
