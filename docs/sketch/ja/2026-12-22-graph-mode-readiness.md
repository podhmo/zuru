# graph 作成モード成立度の計測

## 目的

E5 として、`examples/` の Taskfile が「依存は先頭で宣言」規約をどの程度自然に満たすかを測る。あわせて、`task.Deps` / `task.SerialDeps` を graph 作成モードで早期に打ち切る実装にした場合に見落とす可能性がある依存宣言の形を確認する。

非目標:

- `zuru graph` や graph 作成モードを実装すること
- 利用者全体の Taskfile 分布を推測すること
- recursive zuru subprocess を in-process dependency edge に変換すること

## 結論

現行 `examples/` では、依存を持つ exported task 7件・依存宣言8件のすべてが function body 先頭の unconditional declaration だった。他の statement の後に現れる late declaration、if/for など control flow 内の declaration は0件だった。したがって、examples だけを見る限り、graph 作成モードが見落とす in-process dependency declaration はない。

ただしこれは「規約が自然に成立する」ことの強い証拠ではない。examples は dependency API を教えるために書かれており、複雑な conditional dependency を持つ利用者コードを代表しない。今回の結果は、少なくとも現行 examples が graph 作成モードの制約と矛盾しないこと、逆に examples からは制約の破られ方を学べないことを意味する。

もう1つ観測されたのは、`02-dependencies` の `Dedup` が `task.Deps(Shared)` を先頭で2回呼ぶことである。どちらも leading declaration なので今回の front-loaded 判定には含まれるが、graph 作成モードを「1 task 1 declaration」と仮定すると2回目を見落とす。複数回 declaration を許し、実行モードと同じく dedup する必要がある。

## 方法

実験コード: `experiments/graph-mode-readiness/`

再現条件:

- Go: `go1.27.1 linux/amd64`
- 実行日: 2026-12-22

実行:

```sh
(cd experiments/graph-mode-readiness && go run .)
```

harness は `examples/**/Taskfile.go` を Go AST として読み、exported function を task candidate とみなす。`github.com/podhmo/zuru/task` import alias 経由の `task.Deps` / `task.SerialDeps` を dependency declaration として数える。

分類:

- **leading**: function body 先頭から、他の statement が現れる前の direct `task.Deps(...)` / `task.SerialDeps(...)` statement
- **late**: 他の statement の後に現れる direct declaration
- **control flow**: if/for など nested statement 内の declaration
- **front-loaded task**: dependency declaration がすべて leading の task

## 観測

実験 program の集計:

```json
{
  "files_scanned": 9,
  "exported_tasks_scanned": 35,
  "dependency_tasks": 7,
  "dependency_declarations": 8,
  "leading_dependency_declarations": 8,
  "late_dependency_declarations": 0,
  "control_flow_dependency_declarations": 0,
  "front_loaded_dependency_tasks": 7,
  "repeated_declaration_tasks": 1
}
```

dependency declaration を持つ task:

| example | task | declarations | leading | late | control flow |
| --- | --- | ---: | ---: | ---: | ---: |
| `02-dependencies` | `Default` | 1 | 1 | 0 | 0 |
| `02-dependencies` | `Serial` | 1 | 1 | 0 | 0 |
| `02-dependencies` | `Dedup` | 2 | 2 | 0 | 0 |
| `03-commands-events` | `Default` | 1 | 1 | 0 | 0 |
| `07-error-taxonomy` | `DependencyError` | 1 | 1 | 0 | 0 |
| `07-error-taxonomy` | `CycleA` | 1 | 1 | 0 | 0 |
| `07-error-taxonomy` | `CycleB` | 1 | 1 | 0 | 0 |

## 解釈

`examples/` では `Deps` / `SerialDeps` が task body 先頭に置かれている。例外的な late declaration や conditional declaration がないため、declaration prefix だけを実行する graph 作成モードでも、examples に限れば dependency event を欠かない。

一方、examples 全体の exported task 35件のうち dependency を持つのは7件だけであり、依存宣言の分布は薄い。また dependency examples は API の ideal usage を示す目的で書かれている。したがって「利用者が自然に先頭宣言するか」は未検証のままである。graph mode を正式化するなら、leading declaration 以外を static validation error にするのか、実行時に observed graph として扱うのかを別途決める必要がある。

`examples/06-project-layout` の worker delegation は `task.Run("zuru", "run", ...)` / `task.RunIn` の subprocess であり、`task.Deps` ではない。この experiment は in-process dependency declaration だけを数えるため、recursive zuru boundary は対象外である。graph product surface に subprocess delegation を含めるかは引き続き open question の論点である。

## 残っていること

- open question `dependency-graph-product-surface` は未決のまま残す。E5 では現行 examples に graph mode と矛盾する declaration がないこと、examples から conditional/late dependency の実害を得られないことが分かった。
- graph 作成モードを採る場合は、複数回 `Deps` declaration、conditional dependency、effect の後で初めて決まる dependency、recursive zuru subprocess boundary を contract 上どう扱うかを決める必要がある。
- 決定前なので implementation TODO は追加しない。E5 の検証 task はこの report と experiment で完了とする。
