# static subdirectory import と task build tag の検証

created: 2026-12-21

## 目的

open question `static-subdirectory-task-delegation` の判断材料を補う。特に次を確認する。

- subdirectory task を普通の Go import で参照する場合、`//go:build task` ベースの layout で Go tooling が動くか
- zuru がその静的 import を実行できるか
- 静的 import による in-process delegation が recursive zuru subprocess の代替になるか

非目標:

- zuru に build tag 指定機能を正式実装すること
- structured/typed delegation API の final syntax を決めること
- `zuru graph` や nested event forwarding の product surface を決めること
- editor ごとの設定 UI の検証

## 結論

Go tooling は `-tags task` / `GOFLAGS=-tags=task` 前提なら、静的 import を含む type-check、test、vet、build、gopls diagnostics に使える。ただし例外と条件がある。

- `go doc` は少なくとも `GOFLAGS=-tags=task` では tag-only package を読めなかった
- `package main` の subdirectory task package は import できない。static import 対象は `package worker` のような non-main package にする必要がある
- `./...` は全 file が build constraint で除外された directory を黙って skip する。明示した `./worker` は `build constraints exclude all Go files` で失敗する。tag なしの default CI は task package の compile error を拾わない
- gopls v0.25.0 は `GOFLAGS=-tags=task` で root Taskfile から imported worker function への cross-package type error を報告した。default では tagged file を type-check しない

zuru 実行側は現状のままでは動かない。zuru は named entry file では build tag を無視できるが、imported source package の解決には tag なしの build config を使っているため、tag-only worker package は `1 excluded by build constraints` で解決できない。`zuru list` は static scan のため成功し root task だけを列挙するが、`zuru run` は失敗する。

実験用 spike として、zuru source copy の resolver/engine に `Tags: []string{"task"}` を入れた binary では静的 import を実行できた。この条件下では `task.Deps(worker.Build)` が通常の dependency として動き、同一 function の dedup、`dep.edge`、`task.start` が出る。nested module も root module から `require` / `replace` していれば import できた。

ただし static import は recursive subprocess のそのままの代替ではない。in-process delegation の cwd は worker directory ではなく root Taskfile directory だった。nested module を跨いでも root engine / root cwd のままである。さらに、unexecuted function 内だけで使われる import の materialization error が別 task を fail させ得る一方、package init side effect は member use まで遅れる。したがって少なくとも現行 semantics では、static import は independent subdirectory task set の isolation boundary ではなく、same-process composition / reusable task logic の typed surface に近い。

## 方法

実験コード: `experiments/static-subdirectory-import/`

再現条件:

- base commit: `ebab27a1df0c9c439880204b44b178b4ecf20b00`
- Go: `go1.27.1 linux/amd64`
- gopls: `v0.25.0`
- 実行日: 2026-12-21

実行:

```sh
cd experiments/static-subdirectory-import
go run .
```

harness は temp directory に次の fixture を作る。

- same-module root `fixture.test/static` と non-main `worker` package。両方の Taskfile は `//go:build task` を持つ
- root `Taskfile.go` は `fixture.test/static/worker` を static import し、`task.Deps(worker.Build, worker.Build)`、inline call、imported member を使わない task を持つ
- worker `init()` は cwd に `worker-init.txt` を書き、`Build` は `pwd` を実行する
- nested module fixture は root module から `fixture.test/workermod` を `require` / `replace` する
- 比較用に worker を `package main` にした fixtureを作る
- unexecuted function だけが worker member を参照し、worker 自体は parse error を持つ materialization probe fixtureを作る

zuru binary は2種類使う。

1. stock zuru: 実験対象 branch をそのまま build したもの
2. tagged spike: zuru source copy の `resolve.NewGoScanResolver` と `minigo.NewEngine` に `Tags: []string{"task"}` を入れて build したもの。これは capability probe であり、正式実装案そのものではない

## 観測

harness は全 scenario で assertion を満たし exit code 0 だった。

| scenario | 観測 | 意味 |
| --- | --- | --- |
| `go test ./...` tag なし | 成功。worker package は出ない | wildcard は全 file 除外 directory を skip する |
| `go test ./worker` tag なし | `build constraints exclude all Go files` で失敗 | explicit package では tag 不足が error になる |
| `go test -tags task ./...` / `./worker` | 両方成功。worker package も現れる | test/type-check は tags 指定で動く |
| `go vet -tags task ./...` / `go build -tags task ./...` | 成功 | vet/build も tags 指定で動く |
| `go list -tags task ./worker` | `GoFiles=[Taskfile.go]` | Go package loading は tag を認識する |
| `GOFLAGS=-tags=task go doc fixture.test/static/worker` | `build constraints exclude all Go files` | `go doc` にはこの形の tag-only package 対応が効かない |
| correct fixture を `GOFLAGS=-tags=task gopls check` | diagnostics なし | gopls は static import を解決できる |
| wrong arity fixtureを `GOFLAGS=-tags=task gopls check` | `too many arguments in call to worker.Build` | cross-package type-check が効く |
| 同じ fixtureを default gopls check | その diagnostics は出ない | default では tagged file が見えない |
| worker を `package main` にして import | `is a program, not an importable package` | static import 対象は non-main package が必要 |
| stock zuru `run -f worker/Taskfile.go Build` | 成功。`pwd` は worker directory | zuru は non-main package の named file を直接実行でき、cwd を worker に anchor する |
| stock zuru `run -f Taskfile.go Default` | import resolution が `1 excluded by build constraints` で失敗 | 現行 zuru は tag-only static import package を実行解決できない |
| stock zuru `list -f Taskfile.go` | 成功。`Default` / `DirectCall` / `Other` だけ。`Build` は出ない | list は entry file の static discovery であり、imported task を root task にしない。runtime resolution も検証しない |
| tagged spike `Default` | 成功。`dep.edge` 2件、dedup `task.skip` 1件、dependency `task.start Build` 1件 | tag を渡せば imported function を zuru dependency として実行できる |
| tagged spike `Default` の `pwd` | root directory | in-process delegation は worker cwd に移らない |
| tagged spike `DirectCall` | 成功。`dep.edge` なし、`task_started_count=1` | inline function call は dependency metadata を持たず caller task に帰属する |
| tagged spike `Other` | worker の `load.package` は出るが `worker-init.txt` は作られない | unused imported package は load/materialize されても init side effect は member 使用前には走らない |
| tagged spike + unexecuted function 経由の broken worker import | invoked `Other` 自体は worker を使わないが、worker parse error で exit 1 | unexecuted function 内だけで使われる import でも materialization error は別 task を fail させ得る |
| tagged spike `Default` / `DirectCall` | root directory に `worker-init.txt` が作られる | member use 時の init 副作用 cwd も root である |
| nested module + stock zuru | same-module と同じく build constraints で失敗 | module boundary 以前に tag resolution が blocker |
| nested module + tagged spike | dependency `Build` 実行成功。`pwd` は root directory | require/replace を越えた import はできるが engine/cwd isolation はない |
| nested module + `go test -tags task` | root module側、worker module側とも成功 | Go compile/type-check は nested module dependencyでも動く |

## 解釈

### Go tooling は条件付きで使える

static import と `//go:build task` は Go tooling と両立する。必要な条件は次である。

1. imported subdirectory task package を non-main packageにする
2. whole-package tooling では `-tags task` または `GOFLAGS=-tags=task` を使う
3. CI/editor が tag なし default だけを通る場合、task package の error を見ないことを理解する

`go doc` だけはこの実験では例外だった。zuru public API 自体は untagged packageなので `go doc github.com/podhmo/zuru/task` には使えるが、tag-only task package 内 symbol の documentation lookup には使えない。

### zuru runtime には少なくとも1つ implementation gap がある

zuru は entry file set を explicit に扱うため、entry file の `//go:build task` は無視できる。しかし static import closure は Go package loading なので、build tag を渡さない限り tagged worker package は存在しない扱いになる。static import ベースの delegation を採るなら、少なくとも次のどれかが必要である。

- zuru が Taskfile convention として `task` tagを resolver build config に常時含める
- `zuru run --tags task` のような明示 surface を持つ
- import closure だけ別の file scope/ruleで解決する

どれが正しいかは未決である。特に `task` 以外の project-local build tag をどう扱うかが surface design に効く。

### static import は typed dependency にはなるが subdirectory delegation ではない

`task.Deps(worker.Build)` は function value を渡すだけで dependency event/dedup に乗った。この意味では、新しい structured reference を invent しなくても in-process typed composition の一部は既に近い。一方で cwd は root で、recursive subprocess の module/cwd/process isolation はない。したがって static import を採用しても、次の2つは別物として残る。

- independent な subdirectory task set をその directory context で実行する recursive zuru subprocess
- same-process で type-safe に呼ぶ reusable task/function composition

`task.RunIn("worker", ...)` を worker側に書けば cwd を明示できるが、それは呼び出し側の static import model ではなく task implementation が自分の anchor を知っている必要がある。`worker/Taskfile.go` を direct実行したときと import 経由で実行したときで同じ relative path semantics にしたいなら、task origin directory を intrinsic が理解する仕組みか、API 側で explicit anchor を要求する設計が必要である。

### init / validation / list の意味論は完全な Go compile とは違う

invoked task から使われていない import でも、zuru/minigo は package を materialize し得る。実際、unexecuted function 内だけで参照される broken worker package の parse error が、worker を使わない `Other` を fail させた。一方で init side effect は member use まで走らず、member use 時には root cwd で走った。つまり materialization/validation は意外と eager だが、initialization は compiled Go program の import initialization より lazy である。Taskfile で init side effect を推奨すべきではないが、static import を「普通のGoプログラムと同じ」として説明はできない。

また `zuru list` は static discovery であり、stock zuru では runtime import failure があっても成功した。imported symbol existence/type validation は Go tooling か `zuru run` に寄る。static import に rename 追従や validation を求めるなら、`zuru list` の責務を増やすか、gopls/Go compile を validation path に明示する必要がある。unexecuted function の import error が別 task を fail させる eager materialization を validation 上の利点とみなすか、task 分離を弱める欠点とみなすかも API design の判断材料である。

### rejected / weakened alternatives

- **static import を recursive subprocess の drop-in replacementとみなす**: cwd/module/process isolationが違うため成立しない。
- **subdirectory Taskfileを `package main` のまま static importする**: Go compile が `program, not an importable package` で拒否する。
- **tagなし default toolingだけでカバーする**: wildcard `./...` は passしても tagged task packageを見ない。explicit packageは失敗する。`-tags task` が必要。
- **tag-only packageでも `go doc` が効く前提にする**: 少なくとも `GOFLAGS=-tags=task` では動かなかった。
- **inline function callを composition metadataとして扱う**: dependency eventは出ず、caller taskに吸収される。compositionにするなら `task.Deps` / `task.SerialDeps` を通す必要がある。

## 残っていること

- open question `static-subdirectory-task-delegation` は未決のまま残す。今回の結果で、static import は技術的には可能だが、recursive subprocessとは別の composition modelとして評価する必要がある。
- static import方向を採る場合に決めること: zuruのbuild tag surface、non-main task package convention、cwd/task origin semantics、`zuru list` / validation / graph metadataに何を求めるか。
- 現時点では決定前なので `TODO.md` へ implementation taskは追加しない。方向が決まった時点で、build tag surfaceまたはtyped delegation APIの actionable taskに分ける。
- recursive zuru subprocess側は、cwd isolationが必要な independent task set の方式として引き続き比較対象に残す。
