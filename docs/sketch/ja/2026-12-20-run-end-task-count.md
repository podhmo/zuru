# run.end task count semantics の比較

created: 2026-12-20

## 目的

open question `run-end-task-count-semantics` を検証し、`run.end` の task 関連 count を explicit requested task 数、実行された unique task 数、dependency を含む task invocation 数、task discovery 数のどれにするかを決める。

非目標:

- `command_count` の semantics
- dependency dedup key の安定化
- task execution 自体の retry / dedup policy 変更

## 結論

曖昧な `task_count` はやめ、明示的な2 field に分割する。

- `task_started_count`: その run で emit された `task.start` lifecycle invocation 数
- `task_info_count`: その run で emit された `task.info` discovery event 数

`task_started_count` は dependency を含み、dedup された skip は数えず、同じ task が2回 start すれば2回数える。`list` では task を実行しないので 0 である。`task_info_count` は `list` では発見 task 数になり、`run` では通常 0 である。

`task_count` は残さない。field 名だけでは invocation 数とも discovery 数とも読め、command によって意味を変えると consumer が分岐を必要とするためである。schema version 2 の `task_count` からの意味変更なので schema version は 3 にする。

## 方法

実験コード: `experiments/run-end-task-count/`

再現条件:

- 初回 base commit: `d14a2cf`
- 再検証 base: main の先行 prototype を取り込んだ stacked branch
- Go: `go1.27.1 linux/amd64`
- minigo: `v0.1.1-0.20261220011509-43c6e11afebc`
- 実行日: 2026-12-20

実行:

```sh
cd experiments/run-end-task-count
go run .
```

fixture は `Default` が `A` / `B` / duplicate `A` を parallel dependency に持ち、`Extra` が独立した explicit task である。scenario ごとに `task.start` event 数、unique task 数、`task.info` event 数、`run.end` の count field を比較した。

## 観測

初回実験では、base implementation の `task_count` は explicit top-level task 数であり、dependency graph の実際の実行量と一致しなかった。

| scenario | task.start | unique task | explicit requested | base `task_count` |
| --- | ---: | ---: | ---: | ---: |
| `Default` だけを実行 | 3 (`Default`, `A`, `B`) | 3 | 1 | 1 |
| `Default Extra` を実行 | 4 | 4 | 2 | 2 |
| `Default Default` を実行 | 4 (`Default` は2回) | 3 | 2 | 2 |
| `list` | 0 | 0 | 0 | 3 (`task.info` 数) |

分割後の harness では、`run` scenario で `task_started_count` が `task.start` event 数と一致し、`task_info_count` は 0 だった。`list` では `task_started_count` が 0、`task_info_count` が `task.info` event 数と一致した。duplicate explicit task は2回実行されたため invocation 数では4、unique task 数では3になった。dedup された dependency `A` の2回目は `task.skip` であり `task.start` を伴わないため `task_started_count` に入らない。

## 解釈

### task.start event 数は実行量の invariant として有用である

`task_started_count` なら、終端 summary を lifecycle event の集計として説明できる。consumer は `run.end.task_started_count` と `task.start` event 数が一致することを invariant として使える。失敗時も invocation が始まったかどうかを基準にできる。

explicit requested task 数は `run.start.requested_tasks` にすでにある。unique task 数は重複実行を潰してしまい、実際に何回 `task.start` / `task.end` が起きたかを summary だけでは検算できない。

### list の発見数は別概念である

`list` は task を実行しない。したがって execution summary としては `task_started_count` が 0 になる。一方、`list` の primary output は discovery であり、終端 summary だけを見る consumer にとって発見数は有用である。これは execution count ではないので、別 field `task_info_count` にする。

### main prototype との比較

main の先行 prototype では、`run` command の counting は dependency を含む `task.start` invocation 数に実装されていた。一方、`list` では `task.info` 数を同じ `task_count` に入れていた。これは command output summary としては自然だが、field の意味が command によって変わる。

最初の検証では invariant を優先して `list` の `task_count` を 0 にする案を採用した。しかし field 名だけを見た consumer は discovery 数を期待し得るため、0 も人間には不自然である。両方の価値を残しつつ曖昧さを除くには、field 分割がよい。メンテコストは counter を2つ埋めるだけで小さい。どちらの field が実際に使われるかは consumer の利用実績を見て再評価する。

### rejected alternatives

- **explicit requested task 数にする**: `run.start.requested_tasks` と重複し、dependency を含む実作業量を表さない。
- **unique task 数にする**: duplicate explicit invocation を隠し、`task.start` 数との invariant を失う。
- **単一 `task_count` を command ごとの意味にする**: consumer が command ごとに解釈を変える必要がある。
- **単一 `task_count` を常に invocation 数にし list では 0 にする**: invariant は強いが、`list` の primary output である discovery 件数が終端 summary から読めず、field 名に対して直感に反する。
- **既存 `task_count` を deprecated alias として残す**: どの意味の alias かを決めても曖昧さが残る。schema draft 段階で compatibility alias を維持する価値より、明示的な2 field のほうを優先する。

## 残っていること

- 実装、regression test、design への反映はこの change に含める。
- `task_started_count` / `task_info_count` の利用実績を見て、片方が不要なら後続 schema revision で削るかどうかを判断する。
