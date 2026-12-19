# todo-md

Repository-local task ledgers for actionable work, undecided design decisions, and investigation evidence.

This README is the human quickstart. [`SKILL.md`](SKILL.md) is the operating procedure for agents.

## Placement

| Input | Live location |
| --- | --- |
| Actionable work | `TODO.md` |
| Undecided design decision | `docs/open-questions.md` or `docs/ja/open-questions.md` |
| Investigation evidence | `docs/sketch/` or `docs/sketch/ja/` |

A live file is created with its first entry, not during installation. Completed `[x]` entries remain in the live file until the next sweep; the sweep moves them to the matching archive and creates that archive when needed. Investigation reports remain as evidence after their actions and questions are routed back to the ledgers.

## Installed shape

Use `todo-md-init` to install the workflow. The result is one canonical copy plus runtime entrypoints:

```text
skills/todo-md/            # canonical copy
.agents/skills/todo-md     # relative symlink when supported
AGENTS.md                  # points at .agents/skills/todo-md/SKILL.md
```

## Sweep

For `TODO.md`, run from the repository root:

```sh
go run ./.agents/skills/todo-md/scripts/todo-gc/main.go -w
```

For an open-questions pair, pass the files explicitly:

```sh
go run ./.agents/skills/todo-md/scripts/todo-gc/main.go -w \
  -input docs/open-questions.md \
  -archive docs/open-questions-archive.md
```

Use the `docs/ja/` paths when the repository keeps Japanese documentation there.
