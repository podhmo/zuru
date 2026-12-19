# logical load trace の host/user/internal 分類の検証

created: 2026-12-19

## 目的

open question `load-trace-host-classification` を検証し、minigo public API だけで logical load trace を初期実装できるか判断する。特に次を見る。

- host-bound import を source resolver event から分類できるか
- host-internal source load (`io/fs` など) を user source load と分けられるか
- lazy import に caller context / trigger task attribution を付けられるか
- upstream minigo に logical load/init tracing hook が必要か

非目標:

- task ごとの lazy import attribution を正確に実装すること
- package init event の詳細 schema
- minigo upstream API の変更実装
- full Go build constraint / conditional import evaluator

## 結論

初期の logical load trace は minigo public API と zuru 側 heuristic で実装できる。upstream minigo hook は初期実装の blocker ではない。

採用する構成は次である。

- `Engine.BoundPackages()` で host-bound import を exact に分類する
- entry file set と source import closure は zuru 側で static scan し、user-declared dependency として run-level event に出す
- resolver wrapper で実際の materialization (`locate` / `locate_files` / `locate_dir`) を観測し、`host-internal` / `user-source` / `ambiguous-shared` の classification を付ける
- lazy import の caller context は引き継がれないため、trigger task attribution は初期 schema に入れない。run-level の materialization event までにする
- init event は初期 schema に入れない。run は `GoCompatibleInit` で package init を実行するという mode event / docs 上の contract に留める

この方針でも完全な attribution は保証できない。特に host binding の内部依存が先に `io/fs` などを materialize すると、user source も同じ package を import していても実際の trigger が host-internal だったとしか分からない場合がある。初期版はこの case を exact attribution せず、shared/ambiguous として扱う。正確な lazy load/init attribution が必要になった場合だけ upstream hook を検討する。

## 方法

実験コード: `experiments/load-classification/`

再現条件:

- zuru branch: `devin/1797688838-open-questions-investigation`
- Go: `go1.27.1 linux/amd64`
- minigo: `v0.1.0`
- 実行日: 2026-12-19

実行:

```sh
cd experiments/load-classification
go run .
```

fixture は user module `fixture.test/classify`、entry `Taskfile.go`、user package `subpkg`、transitive package `transitive` を持つ。`fmt` と `os` は host-bound として import する。`os` host binding は内部で `io/fs` を使うため、user source import がなくても source resolver に `io/fs` が現れる。

2つの scenario を比較した。

1. `host-internal-iofs`: user source は `io/fs` を import しない
2. `direct-iofs-cached-by-host-internal-use`: user source が direct に `io/fs` を import するが、host binding 側の内部利用が先に materialize する

分類 heuristic は次の3つを合成する。

- `Engine.BoundPackages()`
- `parser.ImportsOnly` による user source import closure scan
- resolver wrapper による actual locate event

resolver wrapper には run context marker を入れ、entry file load と lazy import で context propagation を比較した。

## 観測

harness は全 assertion を満たし exit code 0 だった。

| scenario / check | 観測 | 意味 |
| --- | --- | --- |
| host-bound `fmt` / `os` | `Engine.BoundPackages()` に存在し、resolver `locate` event には出ない | host-bound import は exact に分類できる |
| user static closure | `fixture.test/classify/subpkg` と `fixture.test/classify/transitive` を static scan で列挙できた | user-declared dependency は runtime materialization を待たずに出せる |
| host-internal `io/fs` | user import がなくても resolver `locate` event に `io/fs` が出た。`from_dir` は空で、その後 `internal/oserror` も出た | host binding 内部利用は source resolver に現れるが、user import closure との差で分類できる |
| direct `io/fs` | user import closure に `io/fs` がある場合でも、実際の `io/fs` locate は host-internal use と同じ event 列に見えた | user usage と host-internal materialization が cache で混ざると exact attribution はできない |
| entry load context | entry の resolver operation には run context marker が残った | entry file load は invocation metadata を付けられる |
| lazy import context | `locate` event では run context marker が残らなかった | lazy import trigger task attribution は public API だけでは作れない |

experiment 内の classification は、direct `io/fs` scenario を `user-usage-internal-trigger` と返した。これは「user が宣言しているが、観測された materialization trigger は host-internal 側」という ambiguous/shared state を表す。

## 解釈

### logical trace は event の種類を分ければ十分実用になる

initial schema が必要としているのは Go resolver の生 event ではなく、zuru semantic の説明である。次を分ければ、exact trigger attribution がなくても agent は loading scope を理解できる。

- `declared`: entry file set と static user import closure
- `host-bound`: zuru/minigo に host object として存在し source load されない import
- `materialized`: 実際に source resolver から読まれた package
- `host-internal` / `user-source` / `ambiguous`: materialized package の分類

host internal load を完全に隠すと、`os` facade や host helper がなぜ `io/fs` を load したかが見えず、cancellation/lazy import error の説明が難しくなる。一方、user source と混同すると loading scope が過剰に見える。分類付きで出すのが妥当である。

### static scan は authoritative ではない

`parser.ImportsOnly` による closure scan は build tag、conditional import、generated file、resolve error を完全には扱えない。experiment でも resolve failure を run failure にしない設計にした。したがって static scan は declared/expected dependency の表示であり、actual materialization は resolver event 側を正とする。

### lazy import attribution と init event は upstream hook 候補だが初期 blocker ではない

lazy `locate` には caller context が伝わらなかった。task A と task B のどちらが import を trigger したかを zuru public API 側で厳密に知る方法はない。また init の開始/終了を tracing する public hook もない。ただし初期 observability の目的は loading scope と failure explanation であり、per-trigger performance profiling ではない。run-level materialization event で十分である。

upstream hook が必要になる条件は次に限定する。

- lazy import error を trigger task span に正確に接続したい
- parallel dependency の load cost を task ごとに attribution したい
- package init duration/failure を structured event に必要とする

これらは unresolved future work として残し、foundation 実装は待たない。

## 残っていること

- `lazy-load-init-attribution` を open question として残す。trigger task attribution、parallel load cost、init duration/failure event が必要になった場合に upstream hook を検討する。
- `load trace` TODO の evidence にこのレポートを追加する。
- static scan の build tag / generated file / resolve failure coverage は完全ではない。initial schema では static closure を best-effort declared dependency として明示する。
