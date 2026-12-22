# Experiments

`experiments/` contains only active, repeatable investigations. Each active experiment must answer a live TODO, roadmap question, or open question and must have a sketch report when its result is recorded.

## Lifecycle

- **active**: the experiment is still expected to be re-run or extended for a live decision. Keep the module in this directory and compile it in repository validation.
- **promoted**: the result became product behavior or contract tests. Remove the experiment module in the same change that retires it; keep the evidence as a sketch report linked below.
- **archived**: the investigation is closed without product adoption. Remove the experiment module; keep the evidence as a sketch report linked below.

Terminal experiments are intentionally not kept as dead code. Their removal is part of the repository history, so an old module can be recovered from git when exact reproduction is needed. When retiring an experiment, add a module snapshot permalink at a commit before removal to its table entry. When a decision closes an experiment's question, update this list in the same change: retire the module, or rewrite the live question to the remaining condition when it is intentionally kept for a future upstream or product trigger.

## Active experiments

| experiment | live question | primary evidence |
| --- | --- | --- |
| `agent-evaluation` | E1 run store/MCP effect measurement | [agent evaluation set](../docs/sketch/ja/2026-12-22-agent-evaluation-set.md), [measurement protocol](../docs/sketch/ja/2026-12-22-agent-evaluation-protocol.md) |
| `dependency-failure-semantics` | whether a future minigo cancellation/error-attribution API can preserve each sibling's local outcome | [parallel dependency failure semantics](../docs/sketch/ja/2026-12-20-dependency-failure-semantics.md) |
| `embedded-stdlib-estimate` | runtime Go toolchain contract | [embedded stdlib estimate](../docs/sketch/ja/2026-12-22-embedded-stdlib-estimate.md) |
| `dependency-graph-d2` | dependency graph product surface and E5 | [dependency graph d2 visualization](../docs/sketch/ja/2026-12-21-dependency-graph-d2.md) |
| `file-handle-effect-boundary` | upstream filesystem effect hook migration | [file handle effect boundary](../docs/sketch/ja/2026-12-20-file-handle-effect-boundary.md) |
| `graph-mode-readiness` | dependency graph product surface and repeated declaration handling | [graph mode readiness](../docs/sketch/ja/2026-12-22-graph-mode-readiness.md) |
| `inprocess-delegation-boundary` | static subdirectory task delegation | [in-process delegation boundary](../docs/sketch/ja/2026-12-22-inprocess-delegation-boundary.md) |
| `run-output-volume` | failure context selection | [run output volume](../docs/sketch/ja/2026-12-22-run-output-volume.md) |
| `static-subdirectory-import` | static subdirectory task delegation | [static subdirectory import](../docs/sketch/ja/2026-12-21-static-subdirectory-import.md) |

## Retired experiments

| experiment | state | evidence |
| --- | --- | --- |
| `command-fake-trace` | promoted | [command fake/spy/trace](../docs/sketch/ja/2026-12-19-command-fake-trace.md), [module snapshot](https://github.com/podhmo/zuru/tree/cd38d3ef503830782b872c04e2dce71c236bbdfa/experiments/command-fake-trace) |
| `command-replay-stdin` | promoted | [command replay stdin streaming semantics](../docs/sketch/ja/2026-12-20-command-replay-stdin-streaming.md) |
| `engine-session-lifecycle` | promoted | [engine/session lifecycle](../docs/sketch/ja/2026-12-19-engine-session-lifecycle.md) |
| `file-effect-coverage` | promoted | [file effect coverage policy](../docs/sketch/ja/2026-12-19-file-effect-coverage.md) |
| `file-loading-scope` | promoted | [file loading scope](../docs/sketch/ja/2026-12-19-file-loading-scope.md) |
| `init-mode` | promoted | [minigo InitMode](../docs/sketch/ja/2026-12-19-init-mode.md) |
| `load-classification` | promoted | [logical load trace classification](../docs/sketch/ja/2026-12-19-load-classification.md) |
| `load-trace` | promoted | [logical load trace](../docs/sketch/ja/2026-12-19-load-trace.md) |
| `os-exit-propagation` | promoted | [os.Exit propagation semantics](../docs/sketch/ja/2026-12-20-os-exit-propagation.md) |
| `output-interception-surface` | promoted | [output interception surface](../docs/sketch/ja/2026-12-19-output-interception-surface.md) |
| `parallel-command-replay` | promoted | [parallel command replay key and secret policy](../docs/sketch/ja/2026-12-19-parallel-command-replay-key.md) |
| `run-end-task-count` | promoted | [run.end task count semantics](../docs/sketch/ja/2026-12-20-run-end-task-count.md) |
| `subdirectory-tasks` | promoted | [subdirectory task invocation](../docs/sketch/ja/2026-12-19-subdirectory-tasks.md) |
| `task-invocation-errors` | promoted | [task args and error taxonomy](../docs/sketch/ja/2026-12-19-task-invocation-errors.md) |
| `taskfile-test-layout` | promoted | [Taskfile test layout](../docs/sketch/ja/2026-12-20-taskfile-test-layout.md) |
| `taskfile-tooling` | promoted | [Taskfile Go tooling UX](../docs/sketch/ja/2026-12-19-taskfile-go-tooling.md) |
