# dependency graph の d2 可視化実験

created: 2026-12-21

note: このレポートは in-process dependency graph だけを対象にした初回 snapshot である。recursive zuru subprocess を含む拡張は [nested zuru subprocess を含む dependency graph 可視化](2026-12-21-dependency-graph-nested-zuru.md) を参照する。

## 目的

zuru の task dependency を、nested dependency、parameterized dependency、dedup された shared dependency を含めて graph 化できるかを検証する。出力形式は d2 とし、Go module dependency には追加せず、d2 CLI を外部 process として使う。

非目標:

- Taskfile を実行せずに静的解析だけで complete graph を作ること
- graph visualization を zuru の正式 CLI command にすること
- Graphviz / Mermaid / d2 の一般論的な比較
- dependency scheduling や failure policy の変更

## 結論

`zuru run --dry-run` の JSONL event stream から nested dependency DAG を復元し、d2 source へ変換できる。dry-run でも control flow と dependency intrinsic は実行されるため、`Default -> Build -> Compile("linux") -> Generate` のような nested edge を観測できた。

一方、実験前の event schema だけでは parameterized dependency の正確な復元に不足があった。`dep.edge` は dependency task 名と opaque な dedup key を持つが bound args を持たず、`task.start` は dedup key を持たなかった。この change では additive field として `dep.edge.data.args` と dependency `task.start.data.key` を追加し、edge、invocation、dedup identity を event stream 内で対応付けられるようにした。event schema version は additive change の方針に従って変更しない。

d2 CLI は単純に `d2 --layout <layout> graph.d2 graph.svg` を呼ぶだけで使え、zuru 側の依存関係や embed 用 library は不要だった。この fixture では `tala` と `elk` は読みやすく、default の `dagre` は serial edge label が重なって見え、shared node への経路も追いにくかった。したがって graph source は d2、layout は少なくともこの形状では `tala` または `elk` を優先するのがよい。

correlation metadata を持たない旧 event stream では、parameterized dependency の edge assignment や nested join を正確に復元できない。converter は推測で繋がず、必要 metadata がない input を error にする。`events.jsonl` は command output を verbatim に含み得るため、出力 copy は owner read/write only (`0600`) とする。

残る制約は、これが静的な complete graph ではなく observed execution graph であることである。conditional dependency は実行された branch だけしか現れず、`task.Output` に依存する branch は dry-run で実実行と変わり得る。failure や cancellation で後続 dependency が始まらなかった場合も、その edge は現れない。

## 方法

実験コード: `experiments/dependency-graph-d2/`

再現条件:

- base commit: `954d0cd` (`main`)
- Go: `go1.27.1 linux/amd64`
- d2: `v0.12.0`（GitHub release binary を repository 外に install）
- 実行日: 2026-12-21

実行:

```sh
cd experiments/dependency-graph-d2
go run . -d2 /path/to/d2 -out /tmp/zuru-dependency-graph
```

`d2` binary が `PATH` または `D2` env にあれば `-d2` は省略できる。d2 CLI がない場合でも `events.jsonl` と `graph.d2` を出力し、SVG rendering だけを省略する。

既存の zuru JSONL event stream を変換する場合:

```sh
go run . -events events.jsonl -out /tmp/zuru-dependency-graph
# stdin から読む場合
zuru run --dry-run -f /path/to/Taskfile.go | go run . -events - -out /tmp/zuru-dependency-graph
```

fixture は次の形状を持つ。

- `Default` が `Build` / `Test` に parallel dependency を張る
- `Build` が `Compile("linux")` / `Assets` に nested parallel dependency を張る
- `Test` が `Compile("linux")` / `Compile("darwin")` に nested serial dependency を張る
- `Compile` と `Assets` が共通 leaf `Generate` に dependency を張る
- `Compile("linux")` は `Build` と `Test` から共有され、dedup 対象になる

生成された d2 source:

```d2
direction: right

n1: "Assets"
n2: "Build"
n3: "Compile(\"darwin\")"
n4: "Compile(\"linux\")"
n5: "Default"
n6: "Generate"
n7: "Test"

n1 -> n6: "parallel"
n2 -> n1: "parallel"
n2 -> n4: "parallel"
n3 -> n6: "parallel"
n4 -> n6: "parallel"
n5 -> n2: "parallel"
n5 -> n7: "parallel"
n7 -> n3: "serial"
n7 -> n4: "serial"
```

## 観測

`zuru run --dry-run` の event stream から復元した graph は 7 nodes / 9 unique edges だった。node は explicit root `Default` と dependency invocation `Build`、`Test`、`Assets`、`Generate`、`Compile("linux")`、`Compile("darwin")` である。edge 数が dependency task 数より多いのは、`Compile("linux")` と `Generate` が複数 parent から参照される shared node だからである。

`dep.edge` には同じ dependency への repeated request も出る。converter は graph shape を読む用途では同一 parent / child / mode の重複 edge を1本にまとめ、件数だけを label に残す設計にした。今回の fixture では dedup は異なる parent 間で起きるため、すべての edge count は 1 だった。

d2 CLI rendering は3 layout で成功した。

| layout | output | SVG bytes | 観察 |
| --- | --- | ---: | --- |
| `tala` | `graph-tala.svg` | 12345 | shared `Generate` への収束が直線的で最も追いやすい |
| `elk` | `graph-elk.svg` | 12555 | layered 構造が明確で edge crossing は少ない |
| `dagre` | `graph-dagre.svg` | 12611 | serial edge label が重なって見え、shared node への経路が追いにくい |

byte 数は layout 品質指標ではなく、rendering が成功したことと output size の記録である。SVG font embed のため byte 数差は小さい。

## 解釈

### event stream は graph reconstruction の入力として十分になった

dependency graph は static metadata ではなく、実行中に `task.Deps` / `task.SerialDeps` が呼ばれて初めて分かる。zuru はすでに `dep.edge` event を出していたため、experiment では新しい scheduler hook を作らずに JSONL consumer として graph を作れた。必要だったのは、consumer が event 同士を正確に join するための additive metadata だけだった。

`key` は invocation 内の dedup identity として正確だが、memory address を含むため run 間で stable ではない。converter は graph node の内部 identity には `key` を使い、出力順や visual label には task 名と args を使う。これにより nondeterministic な memory address が d2 source に直接漏れない。

### d2 CLI 分離は dependency を増やさずに済む

d2 を Go library として vendoring したり go.mod に追加したりせず、converter は `.d2` text を書くだけにできる。SVG rendering は外部 CLI なので、d2 がない環境でも graph source の生成と検証はできる。正式化する場合も、少なくとも rendering backend を hard dependency にする必要はない。

### dry-run graph は complete graph ではない

Taskfile は普通の Go code なので dependency を conditional に張れる。したがって static complete graph は意味論的に存在しない。dry-run は side effect を抑えながら control flow を観測する practical approximation である。ただし `task.Output` は dry-run で空文字を返すため、output-dependent branch は実実行とずれ得る。この制約は graph feature の contract に明示する必要がある。

### rejected alternatives

- **Taskfile を静的解析する**: conditional dependency や loop で生成される dependency を表せない。実行観測を canonical input にする方が zuru の dynamic task model に合う。
- **`task.skip` を edge として描かない**: dedup request を落とすと、なぜ同じ node に複数 parent から edge があるかを説明しにくい。`dep.edge` は logical request、node は dedup 後の shared invocation と解釈する。
- **d2 library を zuru に組み込む**: graph text 生成と SVG rendering の責務が混ざり、dependency が増える。今回の用途では CLI 分離で十分だった。
- **Graphviz / Mermaid を同時に試す**: 今回の判断対象は zuru event から dependency graph を作れるかと、d2 CLI 分離の実用性である。複数 backend の比較は正式化する場合に分ける。

## 残っていること

- 正式化するか、する場合は external converter のままにするか、`zuru graph` command / JSONL event として提供するかは未決。open question `dependency-graph-product-surface` に記録した。
- graph source に status color、failure highlight、dedup count、parallel/serial style の視覚差を入れるかは未決。今回は label だけに留めた。
- output-dependent branch や failure truncation を graph consumer に warning として示す metadata はまだない。
- correlation metadata 追加前の旧 event stream は変換対象にしない。必要なら別途、精度制限を明示した legacy heuristic mode を検討する。
