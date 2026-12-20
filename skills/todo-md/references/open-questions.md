# Open-questions ledger

Use this ledger for work blocked by a design decision. It is part of the TODO workflow, not a second task tracker.

## Files

Use the existing live/archive pair, never both:

- `docs/open-questions.md` and `docs/open-questions-archive.md`; or
- `docs/ja/open-questions.md` and `docs/ja/open-questions-archive.md` when Japanese documentation lives under `docs/ja/`.

If neither pair exists, use the `docs/ja/` pair when `docs/ja/` exists; otherwise use the `docs/` pair. Create the live file only when the first question is recorded:

```markdown
# Open questions

## Open questions
```

The archive does not need to exist before the first sweep. Do not read either file whole; use `rg` or read only the section being changed.

Once a decision makes work actionable, move that work to `TODO.md`.

## Entry shape

Write each question as a checkbox item so the sweep can handle it mechanically:

```markdown
- [ ] **short-slug**: what is blocked; plausible options; decider or decision process; link to evidence.
```

Use the repository's documentation language. Put extended rationale in a linked design document or sketch report rather than nesting it in the ledger. Independent sub-questions may be nested as checkbox items.

## Answering a question

When the decision is made:

1. Change the item to `[x]` and put the decision first: `**決着:** ...` or the repository's equivalent term.
2. Record the decision in the repository's decision or design document when one exists.
3. Add actionable implementation work to `TODO.md` when the decision leaves work undone.
4. State where the decision propagated in the entry itself: `反映: implemented: ...`, `反映: spec-only decision; todo: ...`, or `反映: deferred: no implementation required`. Include links or section names for the implementation/spec/TODO/decision record. A design-only change does not mean implementation is complete.
5. Leave the `[x]` item in the live ledger for the next sweep; do not edit the archive in the decision change.

If only part of the question was answered, split the unanswered part into a new `[ ]` item before marking the answered item `[x]`.

## Sweep

Trigger: at least one `[x]` entry in the live ledger. From the repository root, run the command for the live pair. For `docs/`:

```sh
go run ./.agents/skills/todo-md/scripts/todo-gc/main.go -w \
  -input docs/open-questions.md \
  -archive docs/open-questions-archive.md
```

For `docs/ja/`:

```sh
go run ./.agents/skills/todo-md/scripts/todo-gc/main.go -w \
  -input docs/ja/open-questions.md \
  -archive docs/ja/open-questions-archive.md
```

Here `[x]` means the question ended through a decision, rejection, or completed investigation; it does not imply that implementation finished. The archive is history, not a specification.
