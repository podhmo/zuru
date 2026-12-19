# engine/session lifecycle の検証

created: 2026-12-19

## 目的

open question `engine-session-lifecycle` を検証し、zuru が parallel task execution、複数 top-level task、repeated runs、cancellation を one engine / one session / per-run engine のどれで支えるべきかを決める。

確認したいことは次の5つである。

- minigo v0.1.0 で package state と package initialization cache が session 単位で isolate されるか
- session ownership を越えて package object を呼べないか
- parallel execution を host 側の concurrent `Engine.Call` と script process 内の `VMCaller.Spawn` のどちらで組むべきか
- run-scoped state を持つ host binding が session をまたいで共有されるか
- cancellation 後に同じ session を再利用すると何が残るか

非目標:

- zuru の dependency scheduler 本体の実装
- cycle 検出や dedup の詳細仕様
- cancellation error を JSONL error object にどう写像するか
- minigo upstream の lifecycle spec 全体の再検証

## 結論

決着: 初期実装は **per-run engine** にする。zuru の1回の run/invocation では engine を1つ作り、その engine が持つ唯一の session state を複数 top-level task と dependency graph の全体で共有する。task ごとに engine/session を分けず、independent run 同士で engine/session を使い回さない。parallel dependency は session 内の同じ script process で `VMCaller.Spawn` 系の仕組みを使って実行する。

`Engine.NewSession` は、将来 long-lived host が same module / same construction options の repeated runs を扱う場合の選択肢である。ただし zuru の `task` binding のように run-scoped state を持つ host package は session に再 bind してから実行しなければならない。再 bind せずに base engine から継承すると、実験では host closure の counter が session をまたいで共有された。module context、cwd、argv、output、host policy など construction option が変わる場合や、run-scoped binding の再 bind が困難な場合は per-run engine にする。

同じ engine/session を independent run に再利用すると package state と init 済み状態が残り、前回 run の途中状態を観測する。cancellation 後は特に再利用してはいけない。通常 task の cancellation では session が機械的に壊れなくても partial mutation が残り、package initialization 中の cancellation では同じ session の retry が loud failure になった。`AssetCache` は parse/index などの immutable な source-derived asset だけを共有する cache なので、per-run engine 間で共有しても package state は混ざらない。

## 方法

実験コード: `experiments/engine-session-lifecycle/`

再現条件:

- zuru branch: `devin/1797687076-engine-session-lifecycle`
- minigo: `v0.1.0`
- Go: `go1.27.1 linux/amd64`
- 実行日: 2026-12-19

実行:

```sh
cd experiments/engine-session-lifecycle
go run .
```

fixture は package var `n`、init counter `inits`、mutex 付き increment、並列 loop、cancellation marker file を持つ temporary module である。`zuru.test/parallel` は host binding で、実験用に `VMCaller.Spawn` を使う最小限の dependency-style intrinsic `Run2` を提供する。`zuru.test/state` は host closure に counter を持ち、run-scoped state の共有/再 bind を見る fixture である。

API inventory は `go doc github.com/podhmo/minigo`、`go doc github.com/podhmo/minigo.Engine`、`go doc github.com/podhmo/minigo.Option` で確認した。あわせて module cache 内の v0.1.0 source で `sharedAssets` / `sessionState`、`NewSession`、`Call`、`StopProcOnContext`、package lifecycle を読んだ。

## 観測

harness は全 assertion を満たし exit code 0 だった。

| scenario | 観測 | 意味 |
| --- | --- | --- |
| `top-level-one-session` | 同じ session で `Bump` を2回呼ぶと `n=1,inits=1` → `n=2,inits=1` | 1 invocation 内の複数 top-level task は package state と init 済み状態を共有する |
| `same-engine-independent-runs` | 同じ engine で independent run を2回実行すると `n=1,inits=1` → `n=2,inits=1` | engine/session state の再利用は independent run を汚染する |
| `session-per-independent-run` | `NewSession` ごとの結果は両方 `n=1,inits=1` | repeated independent runs は session ごとに isolate できる |
| `engine-per-independent-run` | 共有 `AssetCache` を使う別 engine でも両方 `n=1,inits=1` | asset cache 共有は execution state の共有を意味しない |
| `stateful-binding-inherited-sessions` | base engine の stateful binding を継承した2 session の結果は `host=1` → `host=2` | explicit host binding object/closure は session をまたいで共有され得る |
| `stateful-binding-rebound-sessions` | session ごとに stateful binding を再 bind すると両方 `host=1` | run-scoped host state は session ごとの再 bind で isolate できる |
| `cross-session-owner` | session A が load した package を session B で `Call` すると `belongs to a different session` | package object は owner session に属し、跨いで呼べない |
| `parallel-engine-calls-same-session` | 同じ session/package に concurrent `Engine.Call` しても最終状態は `n=200,inits=1` | package init の convergence と mutex 付き state 更新は mechanically に成立する |
| `parallel-spawned-deps` | `VMCaller.Spawn` で2つの loop を1つの script process 内で実行し `n=200,inits=1` | dependency-style parallel execution は same session/same process で成立する |
| `parallel-independent-run-sessions` | parallel independent runs on separate sessions は両方 `n=100,inits=1` | independent run 同士は session を分けると並列でも isolate される |
| `cancellation-task-reuse` | cancel 後は `cancel-started` だけ残り、error は `minigo: process exited`。same session の次の `Bump` は `n=2,inits=1`、fresh session は `n=1,inits=1` | 通常 task cancellation 後でも session は呼べるが partial package mutation が残る |
| `cancellation-parallel-spawn` | `SleepA` / `SleepB` は両方 started、両方 finished にならず error は `process exited` | run context cancellation は同じ script process の parallel spawned task をまとめて止める |
| `cancellation-init-reuse` | init cancel 後、same session retry は `minigo: process exited`、fresh session は `n=11,inits=1` で成功 | init 中 cancellation はその session の package init cache を failed 状態として残す。fresh session では再初期化できる |

`parallel-engine-calls-same-session` の個別戻り値は `n=198,inits=1` と `n=200,inits=1` だった。これは各 function が自分の loop 終了時点ではなく shared package state を読むためで、最終状態の assertion は `n=200,inits=1` である。

## 解釈

### 事実を確認したこと

minigo v0.1.0 の `Engine` は `sharedAssets` と `sessionState` に分かれている。`NewSession` は resolver、file set、parse/index cache、construction option などの source-derived asset を共有しつつ、package cache、globals、materialized values、mutex などの execution state を fresh map で作る。実験でも session ごとに `n` と `inits` が独立した。

`AssetCache` が持つのは FileSet、parsed files、package indexes だけである。package object、global variable、init result は入らない。実験でも共有 `AssetCache` を使う independent engines は同じ初期状態から実行された。

`NewSession` は parent の explicit host bindings を継承する。この継承は script-visible package resolution を同じにするには便利だが、host closure が run-scoped state を持つ場合は共有になる。実験では base engine に bind した counter が session A/B で `host=1` → `host=2` に進んだ。session ごとに同じ import path を再 bind すると両方 `host=1` になり、run-scoped state を isolate できた。

package object には owner session がある。別 session の package object を `Call` に渡すと owner guard が error を返す。zuru は session をまたいだ package object の cache や共有をしてはいけない。

`Engine.Call` は call ごとに root VM/process を作り、context が終わると `StopProcOnContext` がその process を kill する。`VMCaller.Spawn` は同じ script process に属する script goroutine を作る。この2つはどちらも並列に見えるが、cancellation scope、spawn tree、process exit の意味が違う。

### 明らかになったこと

複数 top-level task を1つの zuru invocation で実行する場合、session を task ごとに分けてはいけない。Go の1 process に近い実行意味論では、同じ Taskfile package の global state と package init は invocation 内で共有される。実際、同じ session の2回目は `n=2,inits=1` だった。task ごとに session を分けると両方 `n=1,inits=1` になり、dependency dedup や shared setup の意味も変わってしまう。

逆に independent run を host process 内で repeated に実行する場合は、session を使い回してはいけない。同じ engine/session を再利用すると前回の `n` が残った。cancellation では partial mutation も残る。通常 task の cancel 後に同じ session が呼べることは「再利用してよい」ことを意味しない。前回の run がどこで止まったかに依存する状態を次の run が見るためである。

init 中 cancellation はさらに強い。package lifecycle は init failure を absorbing state として扱い、実験でも same session retry は `process exited` で失敗した。fresh session は再初期化に成功した。したがって cancellation を扱える runner は、cancelled session を retry/reuse に使わず、次の independent run では必ず session を作り直す必要がある。

parallel dependency については、concurrent `Engine.Call` が mechanical に動くことだけをもって採用しない。`task.Deps` / `task.F` が扱うのは package member 名だけでなく script function value や bound arguments であり、それらは caller の `VMCaller` を通じて同じ script process 内で呼ぶのが自然である。また `Spawn` なら runtime.Task の parent/spawn tree、process cancellation、goroutine failure propagation を minigo の process model に沿って扱える。zuru の dependency parallel execution は same session + same script process を基本にする。

zuru の初期実装では per-run engine が最も単純で安全である。zuru は daemon ではなく CLI process 1回が run なので、engine を run scope に作れば independent run 間の state 共有は起きない。`task` intrinsics は dependency dedup state、command controller、event emitter、cancellation など run-scoped state を持つ予定であり、これらを base engine から session へ inherited binding にすると漏れる。session reuse を将来最適化として入れる場合は、実行前に session へ fresh な run-scoped binding を rebind する必要がある。module context、cwd、argv、output、host policy が変わる場合はそもそも session 共有の前提を越えるので per-run engine にする。`AssetCache` の共有と execution state の共有は別問題である。

### rejected alternatives

- **long-lived engine/session を independent run に使い回す**: package state と init cache が残り、実験で2回目の independent run が `n=2` を観測した。
- **task ごとに session を分ける**: 1 invocation 内の top-level task 間で package state を共有できず、dependency dedup や shared setup の意味が変わる。
- **dependency ごとに独立した process/engine/session を使う**: function value、`task.F` の bound args、spawn tree、process cancellation を minigo の process model に沿って扱えない。concurrent `Engine.Call` が動くことは dependency execution model の正当化にならない。
- **cancelled session を retry に使う**: partial mutation が残り、init 中 cancellation では loud failure が残った。independent run では使わない。
- **base engine + inherited session を無条件に使う**: run-scoped state を持つ host binding が共有される。same module/same options の将来最適化として `NewSession` は残るが、fresh binding の rebind を設計に入れない限り初期実装には使わない。

## 残っていること

- zuru 本体に lifecycle ownership を実装する。per-run engine、run 内では1つの session state、same-process dependency execution、cancelled engine/session non-reuse、将来 `NewSession` を使う場合の run-scoped binding rebind を `TODO.md` に追加する。
- cancellation error を `context.Canceled`、script trap、command failure、zuru internal error とどう区別して JSONL/exit code に写像するかは未確定である。open question `error-taxonomy-exit-codes` に残す。
- in-process namespace API を入れる場合、directory/module ごとの engine cache と run session ownership をどう整理するかは open question `in-process-namespace-api` に残す。
- 今回の実験で隠すべき minigo bug は見つからなかった。cancellation error が `process exited` になる点は error taxonomy 上の観測として扱い、bug 登録はしない。
