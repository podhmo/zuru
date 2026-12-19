---
name: todo-md
description: Use when maintaining a repository-local TODO.md workflow, including open questions and investigation notes.
license: MIT
metadata:
  version: "0.2.0"
---

# TODO.md upkeep

## Ledger files

- `TODO.md` — the live ledger: actionable work only. `[ ]` is open; `[-]` is partially done.
- `TODO-archive.md` — append-only GC output. It does not need to exist before the first sweep.

Do not read either file whole. Use `rg`, or read only the section being changed. Keep rationale and implementation detail in linked documents, not in ledger entries.

## Adding work

If `TODO.md` is absent, create it as:

```markdown
# TODO

## To Be Implemented
```

Append `- [ ]` under `## To Be Implemented`: a bold title, 1–3 sentences of remaining work, and relative links to design documents or evidence. Add bugs found mid-task too. Never write completed-work narratives here.

If implementation is blocked by an undecided design decision, do not add it here. Record it in the repository's live open-questions ledger instead. When the decision makes the work actionable, copy the actionable part to `TODO.md`. Read [references/open-questions.md](references/open-questions.md) before creating, answering, or sweeping open-question entries.

## Investigation notes

When work requires research, an experiment, a spike, or a measurement, write one sketch report in `docs/sketch/` for English or `docs/sketch/ja/` for Japanese. The report is evidence, not a specification. Before ending the investigation, route actionable work to `TODO.md` and unresolved decisions to the open-questions ledger. Read [references/sketch-reports.md](references/sketch-reports.md) before creating or updating report files.

## Completing work

In the change that lands the work, mark the entry `- [x]` or delete it. Completed children of a still-open `[-]` parent are marked the same way; the parent remains open until its last open child resolves.

Do not edit `TODO-archive.md` when completing work. GC is asynchronous so parallel branches cannot conflict in the archive.

Before reporting that a work stream is complete, record remaining work, known limitations, and bugs as `[ ]` entries.

## Merge and rebase conflicts

When `TODO.md` conflicts, start from the base-branch version and re-apply only the branch's still-open `[ ]` / `[-]` entries. Do not resurrect entries that the base branch completed or removed.

## GC

Trigger: at least one `[x]` entry in `TODO.md`. From the repository root, run:

```sh
go run ./.agents/skills/todo-md/scripts/todo-gc/main.go -w
```

Only GC writes to `TODO-archive.md`.

## Reading the archive

Use `rg <symbol>`. Each entry is one physical line; nested entries start with their ancestor chain, so the matching line is the complete entry. Use `rg -C 3` only when sibling context is needed.
