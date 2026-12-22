# zuru 要求仕様 (draft)

status: draft
created: 2026-12-19

この文書は zuru の要求仕様である。永続的な設計判断の理由は [decisions.md](decisions.md)、未解決の論点は [open questions](open-questions.md)、解決済み open questions の履歴は [open-questions-archive.md](open-questions-archive.md) に分離する。実験の詳細は `docs/sketch/ja/` に残し、この文書には現在の要求と制約だけを書く。

## 1. 目的

zuru は、Go source で書かれた Taskfile を [minigo](https://github.com/podhmo/minigo) で解釈実行する agent-first の task runner である。

中心的な要件は次の2つである。

1. Taskfile を普通の Go source として書ける。関数定義、doc comment、Go tooling による補助をそのまま使う。
2. zuru が意図的に出す実行結果、ログ、コマンド出力、エラーをすべて JSON Lines (JSONL) として扱える。agent は文字列の色付きログではなく、型付きイベント列を consume できる。

zuru は `minigo/examples/task-run` のコンセプトを引き継ぐが、example の再掲ではなく、外部 repository に置く実用ツールとして作る。

## 2. 背景

zuru は `minigo/examples/task-run` の実行 model を product 用に再設計したものである。example から引き継ぐ前提は次の通り。

- exported Go function を task として discovery する
- `task.Deps` / `task.SerialDeps` / `task.F` による依存実行、dedup、cycle 検出を行う
- script の virtual cwd を Taskfile directory に固定する
- `os` や `os/exec` の binding 差し替えによって effect boundary を作る

一方、zuru は example の人間向け出力 model を採用しない。stdout/stderr の生テキスト混在、人間向け error message、最小限 CLI、曖昧な cancellation/output capture/event correlation/interceptor coverage を product requirement として再定義する。

## 3. 用語

| 用語 | 意味 |
| --- | --- |
| Taskfile | task を定義する Go source。通常は `Taskfile.go` |
| task | Taskfile 内の exported function。CLI から呼び出せる |
| dependency | task 内で `task.Deps` / `task.SerialDeps` に渡された task 呼び出し |
| run | zuru process 1回の実行。`run_id` を持つ |
| span | task、command、file effect などの相関単位。`span_id` を持つ |
| event | JSONL の1行に対応する structured object |
| effect | subprocess 実行や filesystem mutation など、script 外に影響する操作 |

## 4. スコープ

### やること

- `Taskfile.go` を minigo embedding で実行する
- exported function の discovery と実行
- `func Name()` / `func Name() error` / `func Name(a string, ...) error` の task shape
- dependency の並列実行、直列実行、dedup、cycle 検出
- Taskfile directory を virtual cwd とする実行
- stdout を canonical JSONL event stream とする CLI
- entry file set / declared imports / materialized source package の load trace
- script 出力、task log、子 process 出力の event 化
- dry-run を同じ event schema で表現する
- command execution layer に埋め込んだ record/replay fake
- subdirectory Taskfile の direct 実行
- structured error と安定した exit status
- `github.com/podhmo/zuru/task` を import できる public stub package

### やらないこと

- YAML Taskfile との互換
- daemon / watch mode
- remote execution、distributed cache
- shell の完全な再実装
- untrusted script の sandbox。Taskfile は信頼済み build script として扱う
- 通常 `run` での package initialization 抑制。listed file の `init` は Go と同じく実行し、`LazyInit` を run mode にしない
- go-task / mage の全機能互換

## 5. 全体構造

```text
cmd/zuru/          CLI entrypoint
internal/runner/   minigo Engine、task discovery、dependency scheduler
internal/events/   JSONL schema、event emitter、stream writer
internal/execer/   subprocess execution と output capture
internal/effects/  os / os/exec interception
task/              Taskfile から import する public stub package
docs/ja/           日本語 requirements / decisions / notes
```

`task` package だけが public script API である。runner や event 内部は `internal` に置き、最初は Go library としての再利用を約束しない。

zuru は `github.com/podhmo/minigo` に依存する。初期版は `v0.1.0` を baseline とし、minigo 側の breaking change には zuru 側で明示的に追随する。example は minigo repository 内で育ったが、zuru では依存 version を go.mod で管理する。

## 6. Taskfile の contract

Taskfile は普通の Go source である。

```go
//go:build task

package main

import (
    "fmt"

    "github.com/podhmo/zuru/task"
)

// Default runs the standard pipeline.
func Default() error {
    task.Deps(Lint, Build)
    fmt.Println("pipeline finished")
    return nil
}

// Build writes the binary.
func Build() error {
    return task.Sh("go build ./...")
}

// Lint runs lint.
func Lint() error {
    return task.Run("go", "vet", "./...")
}
```

task として認める shape は次に限定する。

- exported top-level function
- 引数は 0個以上。初期の typed contract では `string`、`bool`、`int`、`[]string`、および variadic `...string` を扱う
- 返り値はなし、または `error` 1つ
- doc comment の先頭行を list の説明に使う

generic function、method、非 exported function、上記以外の引数、error 以外の返り値は task にしない。helper function としては自由に使える。

minigo は CLI string を `int` や `bool` に暗黙変換しない。zuru は static signature を読み、positional string の parse または canonical JSON value から host 側で typed value を作って `RunFiles` / `Call` に渡す。foundation では従来通り string params から実装し、typed conversion は同じ contract の拡張として後続で実装する。

`task.start.data.args` は positional/`args`/`params` の入力形式をそのまま写さず、conversion 後の実 invocation value を canonical JSON array で出す。`int`/`bool` は typed JSON value、`[]string` は nested array とし、variadic `...string` は trailing argument 列として展開する。引数なしは `null` ではなく empty array とする。`run.start.requested_tasks` はユーザが指定した invocation form の記録、`task.start.data.args` は実行時の canonical representation という役割分担にする。

### 6.1 file loading scope

zuru は example の `LoadDirScope` ベースの sibling 自動取り込みをそのまま採用しない。example は directory 内の same-package sibling を build constraint を無視して読むが、実用 repository では `Taskfile.go` を project root に置いたとき unrelated な application source まで読み込み得るためである。

ここで問題にするのは `init` が実行されること自体ではない。explicit file set でも、明示した file の `init` は実行される。問題は invocation から実際の loading scope を説明できず、unrelated file の parse/index/init が暗黙に混入することである。

代わりに go-run-style の explicit file set にする。

- default は `./Taskfile.go` 1ファイルだけ
- helper を分割する場合は `-f` を repeated flag として明示する: `zuru run -f Taskfile.go -f task_helpers.go Build`
- 明示された file は build tag で除外されていても load する。task file 群は `//go:build task` を付けて通常の `go build ./...` から外せる
- file set は Go の file-list execution と同じく同一 directory・同一 package を前提にする
- directory 全体や import graph の自動 discovery は初期 scope に入れない。必要なら別途 namespace / task module 設計にする

`list` も `run` も同じ file set を使う。`list` は minigo で実行せず file set を parse して task shape を抽出し、`run` は同じ file set を minigo に渡す。

現状、runtime が Go toolchain なしで動くことは supported contract にしない。dependency 除去は roadmap として `TODO.md` で追跡する。少なくとも source-only stdlib package は readable な GOROOT、external module source は local source または populated module cache を必要とし、zuru は module download を行わない。`go` command は GOROOT/GOMODCACHE discovery の hint と editor/type-check support のための integration とする。editor / gopls / `go doc` で型解決するには Taskfile 側 module が `github.com/podhmo/zuru` を require している必要がある。`//go:build task` 付き file は通常の `go test` / `go build` / gopls diagnostics から外れるため、whole-package check には `-tags task` または `GOFLAGS=-tags=task` を使う。root Taskfile は application package と namespace を共有し、helper name collision は `-tags task` の type-check で見える。editor support の導線は `zuru init` / `zuru doctor` が担う。

### 6.2 load trace

zuru は loading scope を invocation だけで推測させず、logical load trace として JSONL event に出す。raw resolver event の生転写ではなく、declared dependency と実際の materialization を分ける。

- `load.entry` を task 実行前に出す。`data.files` は CLI `-f` で確定した entry file set、`data.declared_imports` は file ごとの static import scan、`data.mode` は `explicit-file-set` とする
- `load.package` を source package が materialize された時点で出す。`data` には requested import path、resolved import path、from dir、files、resolver operation、origin を入れる
- single file の `RunFiles` が `LocateDir`、multi file が `LocateFiles` という minigo 上の差は zuru 側で正規化し、利用者には同じ `load.entry` semantics で見せる
- host-bound import (`fmt` など) は source resolver に現れない。`Engine.BoundPackages()` と join し、declared imports 側で `resolution: host-bound` と exact に分類する
- host binding の内部都合で source interpretation される package (`io/fs` など) は user import ではないが実際には load される。隠さず、`origin: host-internal` / `user-source` / `ambiguous` として区別する。host binding が type metadata のために試す speculative source lookup が miss した場合は package が materialize しておらず host implementation が使えることがあるため、user-facing な load error event にしない。user import closure にもある package が host-internal use によって先に materialize された場合は exact attribution ができないため `ambiguous` にする。cache 済み package を user import が後から利用しても新しい `load.package` は出ない。usage 判定は declared imports と join する
- unused function の中だけで使われる import は lazy materialization されないことがある。`load.package` は実際に load されたものだけを示し、potential dependency は static import scan 側で見る
- upstream hook がない間の interim implementation では、`load.package` は run-level event とし、task attribution を保証しない。lazy import は任意の task goroutine から起動され得る一方、minigo v0.1.0 の import loader は caller context を伝えないため、trigger task を確実には復元できない。現行 contract では run-level の load scope 透明化までを要件とし、trigger task 単位の cost attribution や package init duration event は foundation blocker にしない。実害が具体化した場合は [minigo#1569](https://github.com/podhmo/minigo/issues/1569) を再検討する。その場合の preferred shape は raw resolver metadata ではなく logical lifecycle event hook とし、context propagation は trigger attribution の内部前提として扱う
- package initialization 自体は抑制しない。listed file の `init` は Go と同じく実行される。minigo には `WithInitMode` / `LazyInit` があるが、これは inspection/tool 向けで、通常 `run` に使うと uninitialized package state を観測し得る。zuru の `run` は `GoCompatibleInit` を使う。init start/end の厳密な trace は minigo public API に hook がないため現行 implementation にはないが、現時点では debugging 精度の改善候補として扱う

`LoadDirScope` は entry file selection が resolver を通らないため、wrapper resolver では entry scope の load trace を作れない。成功後の `pkg.GoFiles` は読めるが、parse/index error 時には失われる。これも zuru が automatic sibling loading を採らない理由である。

### 6.3 subdirectory task

subdirectory task の扱いは目的別に分ける。

- reusable logic は same-module subpackage として普通に Go import する。これは task composition ではなく code reuse として扱う
- independent な subdirectory task set は `zuru run -f subdir/Taskfile.go` で直接実行できるようにする。cwd と module context は subdir 側に anchor する
- root task から subdirectory task へ delegate する必要がある場合、初期の正式 composition model は recursive zuru subprocess とする。nested module を跨いでも engine context の誤用が起きない。child zuru の JSONL は parent から command output text に見えるため、agent は二段階 decode できる。nested event forwarding は初期 contract に入れず保証しない。将来必要になった場合は child event を無修正で混入せず、parent/child `run_id` と parent span を保持する additive envelope/correlation schema として設計する
- cross-directory file list で root と subdirectory を1つの package にすることはしない。minigo/Go の file-list rule に反する
- in-process namespace API は初期 scope に入れない。event span、cancellation、dedup を統合できる可能性はあるが、module boundary、engine lifecycle、task identity、run-scoped binding の設計を必要とするため、recursive subprocess で不足が具体化してから再検討する

nested module 内の import を持たない named file は root engine でも実行できることがあるが、import resolution は root module context に固定される。zuru はこの partial success を利用せず、nested module では engine を作り直す。

## 7. task package API

`github.com/podhmo/zuru/task` は stub package である。function body は `panic("minigo intrinsic")` とし、zuru process 内で host intrinsic に bind される。これにより gopls や `go doc` からは普通の Go package に見え、実行時には zuru が effect boundary を所有する。

初期 API は example を踏襲する。

| API | 意味 |
| --- | --- |
| `task.Deps(deps ...any)` | dependency を並列実行する。同一 invocation 内で dedup する |
| `task.SerialDeps(deps ...any)` | dependency を caller の goroutine で順に実行する。dedup は `Deps` と共有する |
| `task.F(fn, args ...)` | 引数付き dependency を作る。dedup key は function identity と args |
| `task.Sh(cmd string)` | `sh -c` で実行し、stdout/stderr を zuru に接続する |
| `task.Run(name string, args ...string)` | subprocess を直接実行し、stdout/stderr を zuru に接続する |
| `task.RunIn(dir, name string, args ...string)` | working directory 指定付きで実行する |
| `task.Output(name string, args ...string)` | stdout を capture して返す |
| `task.Target(target string, deps ...string)` | mtime ベースの up-to-date 判定 |
| `task.Log(args ...any)` | structured log event を出す |
| `task.Env(name string)` | environment variable を読む |

`task.Target` は script が explicit に呼ぶ mtime helper であり、zuru が task body を自動で省略する cache ではない。output cache や content-hash based invalidation は zuru の core value に入れない。

`task.Output` で capture された stdout は、外部へ出た output ではないので通常は event 化しない。byte 数、exit status、stderr は `cmd.end` / `cmd.stderr` で観測できる。ただし explicit な command record fixture には stdout/stderr/exit code を保存する。これは script の control flow を replay するために必要で、通常 output への自動露出とは分ける (§13)。

## 8. CLI

操作系 output は default ですべて stdout の JSONL にする。zuru 自身は stderr を通常利用しない。Go runtime panic など制御できない出力が stderr に出た場合は contract 違反ではなく bug として扱う。例外として、`zuru help` / `--help` / `-h` は常に plain text を出し、観測用 event stream を consume しない `zuru run --quiet` は opt-in で stdout 上の routine event を suppress する。人間向け表示が必要な場合は `--format text` または `ZURU_REPORT_FORMAT=text` を使う。`zuru run` では jsonl / text / quiet の stdout はいずれも保存済み run record の projection とし、record 内容は output format に依存させない。

```sh
zuru [--format jsonl|text] list [-f Taskfile.go ...]
zuru [--format jsonl|text] run [-f Taskfile.go ...] [--dry-run] [--trace-effects] [--quiet] [Task ...]
zuru run [-f Taskfile.go ...] --task-json '{"name":"Deploy","args":["prod"]}'
zuru run [-f Taskfile.go ...] --task-json '{"name":"Deploy","params":{"env":"prod","dry_run":true}}'
zuru run [-f Taskfile.go ...] --rerun-failed run_id|last
zuru [--format jsonl|text] show [-f Taskfile.go] [run_id|last] [--task X] [--failed]
zuru version
zuru help [--long]
```

- default Taskfile は `./Taskfile.go`。複数 file を読む場合は `-f` を繰り返す
- `--trace-effects` は通常実行でも selected package-level filesystem/environment mutator の `effect.*` event を出す。指定なしの通常実行では effect event を出さない
- task 省略時は `Default`
- positional task は example 互換の `Name:arg1,arg2` も受理する。positional args は declaration order に対応し、string 以外の scalar param では static type に従って zuru が parse する。variadic `...string` は trailing positional args に対応する
- canonical な structured invocation は repeated `--task-json` とする。comma・空白・JSON array・bool/int を確実に渡す場合はこちらを使う。`args` array は declaration order、`params` object は Go parameter name に対応する。両方の同時指定、unknown/missing/duplicate param、conversion failure は usage error にする
- Go には default argument がないため、zuru は default value や暗黙 zero value 補完をしない。required param の省略は常に usage error にする
- `--dry-run` は example の `-n` に対応する。短 option は必要になってから追加する
- `--quiet` / `-q` は `run` 専用の suppression mode とする。stdout から routine lifecycle、load、script output、command output、log、effect event を落とし、成功時は stdout に何も出さない。default JSONL では stdout に失敗時も `error` event と terminal `run.end` event だけを出し、text format では同じ failure summary を plain text に rendering する。出力を観測しない side-effect-only の実行向けであり、interactive debugging や realtime JSONL consumer には使わない
- `--format` は output representation を選ぶ global flag とし、値は `jsonl` / `text` だけを受理する。command の前後どちらにも書ける。`ZURU_REPORT_FORMAT` でも同じ値を指定でき、explicit な `--format` は environment variable より優先する。短 option は必要になってから追加する。machine consumer は default の JSONL を使い、text renderer は人間向けの presentation convenience に留める
- output projection は jsonl / text / quiet の違いを記録内容ではなく見せ方の違いに限定する。`zuru run` の full JSONL event stream は persistent run record に一度だけ streaming mirror し、text format は同じ event を lossy rendering、quiet mode は同じ event filtering とする。失敗時だけの temporary diagnostic log mirror は持たない。text format の失敗時 terminal rendering には `run_record_path` を出し、詳細は `zuru show` で参照する
- `zuru run` は option parsing に成功した invocation の full JSONL event stream を Taskfile directory 配下の `.zuru/runs/<run_id>.jsonl` に保存する。run record は成功時にも残し、terminal `run.end` event の `data.run_record_path` に absolute path を入れる。command/script output を verbatim に含み secret を含み得るため、sensitive artifact として扱う。zuru は `.zuru/runs/.gitignore` を作り、default では git へ入らないようにする。directory/file は owner-only permission で作る。write error は `kind:"internal"` の error event で報告し、他の failure がない場合は run を exit status 3 の error にする。その場合の `run.end` には `run_record_incomplete:true` を入れる。CLI usage error、help、version、doctor、init、list は run record の対象外とする
- `zuru show` は Taskfile directory 配下の run record を読む query command であり、新しい run、run record、diagnostic log を作らない。selector 省略時は `last` とし、`.zuru/runs` 内の最新 modification time の record を選ぶ。default JSONL output は選択した stored event の元の行を順序通りに返し、text format では同じ選択結果を lossy rendering する。`--task X` は task name が一致したすべての invocation span と descendant span を選び、`--failed` は `run.end.failure_digest` にある失敗 span と descendant span を選ぶ。filter 指定時は global な `run.start` / `run.end` / `error` event を合成せず、matching span と descendant output だけを返す。error がない run に対する `--failed` は空 output を返す。query/usage failure は standalone な `error` event を selected format で返し、`run.start` / `run.end` envelope を作らない
- `--rerun-failed` は Taskfile directory 配下の stored run record から失敗した task invocation を再実行する。source record は新しい run record を作る前に解決するため、`last` は rerun 対象の前回 run を指す。`task.end` が `status:error` だった invocation のうち、failed ancestor task を持たない outermost task だけを explicit task として元の完了順に実行する。引数は `task.start.data.args` の canonical JSON array から復元し、`task.F` の dependency invocation も同じ representation で復元できる。dependency の dedup key は process 内の function identity を含むため別 process で portable な復元 key にはしない。`-f` 未指定なら source record の `run.start.files` と `invocation_cwd` から元の file set を復元し、明示された `-f` は override とする。positional task や `--task-json` との併用は usage error とする。失敗がなければ task を実行せず成功し、runner や command recorder も初期化しない。incomplete な run record や terminal `run.end` を持たない record からは rerun しない。過去の dependency 完了状態や副作用は復元せず、選択した task は新しい invocation の fresh な dependency dedup state で実行される
- 引数なしは usage error とし、error message は `zuru help` を案内する
- `zuru help` / `zuru version` を canonical command とする。`--help` / `-h` / `--version` は conventional alias として受理するが hidden alias とし、help や README などの canonical usage には表示しない。help は event stream を作らず、常に人間向け plain text だけを出す。default help は usage、output format、task selection までの compact overview とし、`Execution model` 以降の詳細は `zuru help --long` にだけ出す。short help は `zuru help --long` への導線を示す。version は default では `version` event を出し、text format では plain text を出す
- writer 向け public `task` API reference の canonical source は `go doc github.com/podhmo/zuru/task` / pkg.go.dev とする。binary には full reference を埋め込まないが、`zuru help --long` は compact な API inventory と exact reference への導線を示し、`zuru init` は representative starter Taskfile を生成する。dry-run/replay など CLI operational semantics の入口は long help text に残す

`zuru list` は `task.info` event を task ごとに出す。default では `run` / `list` / `doctor` / `init` / `version` は `run.start` から `run.end` までの event stream にし、agent が stream の終端と status を同じ手順で判定できるようにする。plain text の `help` と stored event を返す query command `show` はこの invariant の例外とする。`run --quiet` は stdout に対するこの invariant の明示的な opt-out であり、成功時は stdout に event stream を作らず、失敗時だけ error diagnostics を残す。text format は JSONL event を emitter 内部で rendering する。machine readable contract の canonical form は JSONL のままとし、text rendering側に envelope、span、schema version、全 metadata の再現性は持たせない。`zuru run` では lossy な stdout に依存せず、full event stream は persistent run record を参照する。

### exit status

| code | 意味 |
| ---: | --- |
| 0 | 成功 |
| 1 | Taskfile load、task execution、dependency、command、effect、replay、script `os.Exit` の失敗 |
| 2 | CLI usage error。unknown/missing/duplicate task argument と argument conversion failure を含む |
| 3 | zuru internal error / invariant violation |
| 130 | SIGINT などによる cancellation |

default JSONL では usage error でも stdout に `error` event と `run.end` event を出した上で 2 を返す。panic 相当の internal error は可能な限り `error` event に変換するが、runtime panic まで保証対象にはしない。cancellation の分類は minigo v0.1.0 の error が `context.Canceled` を wrap しないため、返された error だけでなく runner が渡した context と signal state を見て行う。

script 内の `os.Exit(code)` が要求した code は zuru process の exit status に伝播しない。任意 code は `usage` (2)、internal error (3)、cancellation (130) と衝突し得るため、zuru の exit status は runner 側の broad category に固定する。`os.Exit` は task が正常 return する前の interpreter process termination request なので、code 0 を含めて `kind:"exit"` の task failure に正規化し、要求された code は error object の `requested_exit_code` に入れる。`run.end.exit_code` はあくまで zuru process 自身の exit status であり、1 になる。

## 9. JSONL event stream

### 9.1 共通 envelope

1行につき1つの JSON object を出す。共通 field は次の通り。

```json
{"v":4,"seq":42,"ts":"2026-12-19T10:00:00.000000000Z","run_id":"01K...","type":"cmd.stdout","span_id":"s7","parent_span_id":"s3","task":"Build","data":{"stream":"stdout","text":"ok"}}
```

| field | 必須 | 意味 |
| --- | --- | --- |
| `v` | yes | event schema version。現在値は 4 |
| `seq` | yes | process 内で単調増加する整数。並列出力の全順序を表す |
| `ts` | yes | event 発生時刻。UTC の RFC3339Nano |
| `run_id` | yes | zuru process 1回を表す ID |
| `type` | yes | event type。dot separated |
| `data` | yes | event 固有 payload。empty object でもよい |
| `span_id` | conditional | 現在の span。task/command などに対応する |
| `parent_span_id` | conditional | causal parent。並列実行の親子関係を復元する |
| `task` | conditional | 関連する task 名 |

`seq` は emit 順であって causal order ではない。因果関係は `span_id` / `parent_span_id` で解釈する。単調増加は保証するが連番とは限らず、`run --quiet` の filtered stdout では suppress された event 分だけ欠番になり得る。時刻表示は相対時刻にせず、常に absolute timestamp と `duration_ms` を使う。

### 9.2 event types

| type | 意味 | 主な `data` |
| --- | --- | --- |
| `run.start` | run 開始 | zuru/minigo version、zuru revision metadata、argv、cwd、files、requested tasks、dry_run |
| `run.end` | run 終了 | status、exit_code、duration_ms、task/command counts、failure digest、run record path/incomplete flag |
| `version` | version 出力 | zuru、zuru revision metadata、minigo、go |
| `error` | task context を持たない error | error object |
| `task.info` | `list` で発見した task | name、params、doc |
| `task.start` | task 開始 | name、args、origin (`explicit` / `dependency`)、dependency では dedup key |
| `task.end` | task 終了 | status、duration_ms、error object |
| `task.skip` | dedup 済み dependency を skip | name、key、reason |
| `dep.edge` | dependency graph の edge 登録 | parent task、dependency task、bound args、mode (`parallel` / `serial`)、key |
| `load.entry` | entry file set の確定 | files、declared imports、mode |
| `load.package` | source package の materialization | requested/resolved import path、from dir、files、origin |
| `cmd.start` | subprocess 開始または dry-run 予定 | argv または shell line、dir、capture、dry_run |
| `cmd.stdout` | subprocess stdout の chunk/line | text、stream metadata |
| `cmd.stderr` | subprocess stderr の chunk/line | text、stream metadata |
| `cmd.end` | subprocess 終了または dry-run skip | status、exit_code、stdout_bytes、duration_ms、error object |
| `script.output` | script 自身の stdout/stderr write chunk | stream、text |
| `log` | `task.Log` による semantic log | level、message |
| `effect.start` | filesystem effect 開始または dry-run 予定 | op、path、dry_run |
| `effect.end` | filesystem effect 終了または dry-run skip | status、duration_ms、error object |

`run.end` では task 関連 count を command ごとの曖昧な `task_count` に入れず、2つの field に分ける。`task_started_count` は emit された `task.start` lifecycle invocation 数とし、dependency を含み、dedup された skip は数えず、同じ task が2回 start すれば2回数える。`task_info_count` は emit された `task.info` event 数とする。`run` では通常 `task_info_count` が 0、`list` では task を実行しないため `task_started_count` が 0 になる。schema v1 では `task_count` は explicit top-level task 数、schema v2 では command によって task invocation 数または task discovery 数を意味した。曖昧な `task_count` を明示的な2 field へ分ける意味変更を schema version 3 とする。schema version 4 では temporary diagnostic log mirror の廃止に伴い `diagnostic_log_path` / `diagnostic_log_incomplete` を取り除き、run record 参照を canonical にする。

`run.end` の `failure_digest` は status が `error` の `task.end` / `cmd.end` ごとの entry array とする。entry は `type` (`task` / `command`)、`span_id`、optional な `task`、その span に対応する `stderr_tail` を持つ。`stderr_tail` は `cmd.stderr` line の末尾最大3行とし、dependency の失敗を親 task から辿れるように parent span chain にも伝播する。error がない run では field を省略する。cancellation は failure digest の対象外とする。

`effect.*` は default では dry-run と明示的な trace mode でだけ出す。通常実行で数千件の file write を event 化すると signal が埋もれるためである。subprocess は task runner の中心的な effect なので default で `cmd.*` を出す。

`run.start` には environment を含めない。`cmd.start` の argv / shell line は実行観測に必要なので記録するが、自動 redaction は初期版の保証にしない。secret は command argument や stdout に直接書かず、environment や file 経由で渡すことを Taskfile 側の責務とする。captured stdout を event 化しない初期方針は、この漏洩面を増やさないためでもある。

### 9.3 error object

error は文字列だけでなく object にする。

```json
{"kind":"command","message":"exit status 1","operation":"go test ./...","cause":"exit status 1"}
```

runtime trap の場合は `trap_code` を追加する。

```json
{"kind":"trap","message":"runtime trap: undefined: helper","trap_code":"MG-UNDEF"}
```

`kind` の初期値は `usage`、`load`、`trap`、`panic`、`task`、`dependency`、`command`、`effect`、`replay`、`cancelled`、`exit`、`internal`。Go の concrete error type は安定 API にしない。agent は `kind`、必要に応じて `trap_code` と lifecycle status を見て分岐し、`message` は表示用として扱う。task が return した non-nil error は `task`、unrecovered script panic は `panic`、minigo の `*runtime.Trap` は `trap` にする。script が `os.Exit` を呼んだ場合は `exit` にし、`requested_exit_code` を optional field として追加する。dependency 経由で伝播した場合の run-level kind は `dependency` を優先するが、error chain が `os.Exit` に由来するなら同じく `requested_exit_code` を保持する。

### 9.4 output chunking

`cmd.stdout` / `cmd.stderr` は command ごとの writerで line-oriented に近い chunk として出す。`script.output` は shared stream への write chunk なので、行単位を保証しない。ただし subprocess が newline を出さない場合や巨大行の場合でも data loss しない。

- command output は通常 newline ごとに event を出し、`text` には末尾 newline を含めない
- script output は write chunk 単位で、`text` に newline を含み得る。並列 write が interleave した場合も `seq` 順が受信 byte stream の再構成順である
- EOF では改行なしの残りを flush する
- 巨大行・巨大 chunk は複数 event に分割してよい。分割時は同じ span と stream を持ち、順序は `seq` で復元する
- invalid UTF-8 は JSON string として表現可能な範囲で replacement rune に変換する
- zuru 自身は ANSI color を付けない。子 process が出した control sequence はそのまま `text` に入る

### 9.5 attribution の保証

event を JSON object にできても、並列実行時に「どの task が出したか」を常に正しく付けられるとは限らない。zuru は不確かな attribution を推測で付けない。

- `task.start` / `task.end` / `cmd.*` / `dep.edge` は scheduler と observed command が span を作るので正確に attribution できる
- `task.Log` は intrinsic 呼び出し時に実行中 task を識別できる API として設計し、task attribution を保証する
- `fmt.Println` や direct `os.Stdout` / `os.Stderr` write は、minigo の task-aware output writer API により caller task を伴って zuru の writer に届く。zuru は `runtime.Task` と依存実行の invocation map を対応付け、`script.output` に `task` / `span_id` を付ける。依存 task 内で spawn された script goroutine は `runtime.Task.Parent` を辿って最も近い dependency invocation に attribution する
- builtin `print` / `println` も同じ upstream output path で attribution される。ただし upstream API は単一 writer なので stream は stdout 側に集約される
- host internal code が caller context を持たずに facade へ書く output、および subprocess が host goroutine から facade へ書く output は、引き続き run-level event になる。zuru はこれらを推測で task に attribution しない
- `task.Log` は structured log message の contract として残る。ordinary output の attribution は script execution surface に限り、すべての byte output を task に結び付けるものではない

## 10. output capture と effect boundary

「出力を全部 JSONL にする」を実現する上で最重要なのは、script が zuru の emitter を bypass しないことである。example では `fmt.Println` と `os.Stdout` 経由の write は runner の stdout writer に向くが、それは生テキスト stream であり、event 化されていない。さらに `os.Stderr` は real file のままで、direct write や `cmd.Stderr = os.Stderr` を持つ子 process は host process の stderr に直通する。zuru では stdout/stderr の両方を初期要件として emitter に集約する。

実装方針は次の順とする。minigo にはすでに `os.Stdout` を engine configured output に向ける facade があるため、stdout の byte stream は `minigo.WithOutput` に渡す writer で capture できる。builtin `print` / `println` も同じ upstream contract に従ってこの writer に届く。stderr には同等の abstraction がないため、zuru 側で補う。

1. `fmt` / direct `os.Stdout` write は `minigo.WithOutput` に渡す JSONL event writer に集約する
2. interpreted `os` package の `Stderr` symbol を、同様の event writer に forward する facade に差し替える
3. `exec.Command` と `exec.CommandContext` を observed command factory に差し替え、`Run` / `Start` / `Wait` / `Output` / `CombinedOutput` の lifecycle event を出す
4. observed command は direct `exec.Command` の Go semantics を主要 surface の範囲で保持する。`cmd.Dir` / `cmd.Env` / `cmd.Stdout` / `cmd.Stderr` の field mutation を受け取り、stdio facade が設定された場合は event writer 側へ流す。未設定なら Go と同じく output を外部へ出さない
5. `task.Sh` / `task.Run` / `task.RunIn` は最初から observed command を使い、明示的に zuru の output stream へ接続する

stderr facade は minigo internal の stdout facade を真似て、`*os.File` を embed しつつ `Write` / `WriteString` / `ReadFrom` を event writer に forward する host object として実装する。対象 surface は direct write、`fmt.Fprint(os.Stderr, ...)`、`cmd.Stderr = os.Stderr` を持つ子 process output とし、`APIType` で `%T` を `*os.File` に見せる。zuru から minigo internal package は import できないため、これは upstream API がない間の interim implementation とする。host unwrap や `*os.File` 互換性で不足した場合は zuru 内に複雑な例外処理を増やさず、その evidence を [minigo#1567](https://github.com/podhmo/minigo/issues/1567) に追加する。

observed command は `*exec.Cmd` 互換の見た目を持つ host object として実装する。初期対応 surface は `Run` / `Output` / `Start` / `Wait` / `CombinedOutput`、`Dir` / `Env` / `Stdout` / `Stderr` / `Stdin` field mutation、`CommandContext` replacement、`APIType` による `%T` 表示とする。`Process` / `ProcessState` / pipe API / in-flight cancellation / platform-specific fields は初期対応 surface に入れず、未対応 member は silent fallback せず error にする。minigo 側の不足があれば zuru 側で無理に workaround せず、必要な upstream change として分ける。

file mutation には central hook がない。初期 zuru は upstream API がない間の interim implementation として high-value mutator の explicit coverage に留める。対象は package-level filesystem mutator (`Chmod`, `Create`, `CreateTemp`, `Link`, `Mkdir`, `MkdirAll`, `MkdirTemp`, `OpenFile`, `Remove`, `RemoveAll`, `Rename`, `Symlink`, `Truncate`, `WriteFile`) と environment/process-state mutator (`Chdir`, `Clearenv`, `Setenv`, `Unsetenv`) を優先する。patch した package-level API は source-interpreted package 経由でも観測できるが、patch していない API、`OpenFile` / `Create` が返す file handle の method call、host-internal code、subprocess 内部の mutation は coverage 外である。event/data/docs に selected coverage であることを出し、interim implementation では filesystem mutation の全量 capture を保証しない。interim patch は upstream os binding を再実装せず、元の builtin を呼ぶ decorator とし、script path spelling と file facade semantics を保持する。ただし `os.Chdir` は zuru が virtual cwd を Taskfile directory に固定し、parallel execution と process-global cwd race を避ける方針と衝突するため、通常実行・dry-run の両方で unsupported effect error にする。

returned file handle coverage の最終 implementation location は zuru facade ではなく minigo upstream の filesystem effect hook / file facade とする。minigo は `*os.File` object facade の method surface、path spelling、`APIType` / `UnwrapHost` を既に所有しており、zuru が複製すると interpreter compatibility を壊しやすい。use case と design tradeoff は [minigo#1570](https://github.com/podhmo/minigo/issues/1570) に説明する。raw file descriptor や `SyscallConn` 経由の mutation は trusted execution 前提の complete capture 対象にせず、coverage limitation として扱う。

保証範囲は次の通り。

- `task.*` helper が起動する subprocess: 保証する
- script output (`fmt.Println`、direct `os.Stdout` / `os.Stderr` write、builtin `print` / `println`): 保証対象として実装する。caller-aware な script output には task/span attribution を付ける。ただし builtin `print` / `println` は upstream の単一 output writer 経由なので stream は stdout に集約する
- interpreted `os/exec` 経由の subprocess: 保証対象として実装する
- script が capture だけして外部に出さない data: external output ではないので通常は event 化しない
- minigo binding を経ない host 側の内部 debug output: 出さない。出た場合は bug
- Go runtime panic: process 制御外。bug として扱う

zuru は sandbox ではない。Taskfile は任意の Go code として file write や network access を行い得る。JSONL は security boundary ではなく observability contract である。

## 11. dependency execution

dependency model は example を継続する。

- `task.Deps` は並列
- `task.SerialDeps` は直列
- dedup key は function identity と `task.F` で束縛した引数
- dedup state は zuru invocation 全体で共有する
- mixed parallel/serial graph でも同じ dedup state を使う
- cycle は error にする。deadlock しない
- top-level で明示指定した task は依存ではないので、同じ task を2回指定すれば2回実行する
- 一方で `A` と `B` が共通 dependency `Setup` を持つ場合、`Setup` は invocation 内で1回だけ実行する

失敗時の初期 policy は conservative にする。

1. top-level tasks は指定順に実行する
2. 1つ失敗したら後続 top-level task は実行しない
3. `Deps` 内では既に開始した dependency はすべて完了まで wait し、最初の error を drain 後に caller に返す。成功した sibling は成功として `task.end` / `cmd.end` を閉じ、複数 failure がある場合は completion race ではなく dependency argument 順の先頭 error を返す
4. sibling dependency が終了しない限り run も終了しない。長時間 task を失敗時に即停止する fail-fast cancellation は初期 default にしない。subprocess tree cancellation は signal handling に使えるが、task-local error attribution を壊さず interpreter goroutine を中断する upstream API が別途必要である
5. cancellation による強制停止は signal handling と `context.Context` で行う

例外として、script 内の `os.Exit` は通常の task failure ではなく interpreter process termination request である。minigo の process semantics に従って defer を実行せず、sibling script goroutine を終了させる。そのため graceful drain は `os.Exit` より前に host command へ入っていた subprocess lifecycle を観測できる範囲に限られ、尚未開始だった sibling task や command の開始を保証しない。zuru は causal な `os.Exit` を `kind:"exit"` として attribution し、victim sibling を causal task と混同しない。composable な失敗には `os.Exit` ではなく error return を使う。

mage や go-task のような高度な scheduling、retry、conditional execution は初期 scope に入れない。event schema に graph edge を出すので、agent が失敗箇所と並列関係を復元できることを優先する。

### 11.1 engine/session lifecycle

zuru は初期実装では run/invocation ごとに1つの engine を作る。その engine が持つ唯一の session state を、invocation に含まれる複数 top-level task と dependency graph の全体で共有する。task ごとに engine/session を分けない。これにより同じ Taskfile package の global state、package init、dependency dedup が invocation 内では Go process に近い意味論になる。

parallel dependency は same session / same script process で実行する。`task.Deps` は script function value と `task.F` の bound arguments を扱うため、dependency ごとに独立した engine/session/process に分けず、caller の `VMCaller` が提供する spawn 系の仕組みを使う。host 側の concurrent `Engine.Call` は independent run を並列化する方法としては使えるが、dependency execution model にはしない。

independent run 同士で engine/session を使い回さない。同じ engine/session を再利用すると package state と init 済み状態が残り、cancelled run の partial mutation も次回 run に漏れる。package initialization 中に cancel された engine/session は retry に使わない。zuru は daemon ではなく CLI process 1回が run なので、per-run engine はこの所有関係をそのまま表現できる。

将来 long-lived host が same module / same construction options の repeated runs を扱う場合、`Engine.NewSession` で run ごとの execution state isolate は可能である。ただし `task` binding のように run-scoped state を持つ host package は session へ fresh な binding を再 bind してから実行する。module context、cwd、argv、output、host policy が変わる場合や再 bind が困難な場合は per-run engine にする。`AssetCache` は FileSet、parsed files、package indexes だけを共有し、package state は共有しないため、独立 engine 間で共有してよい。session をまたいだ package object の cache や共有はしない。

## 12. dry-run

dry-run も通常 run と同じ JSONL schema を使う。人間向けの `echo command` や `# os.WriteFile ...` は出さない。

- `run.start` の `data.dry_run` は true
- `cmd.start` / `effect.start` の `data.dry_run` は true
- 実行しない command/effect は `cmd.end` / `effect.end` に `status:"skipped"` を出す
- file read、control flow、`task.Target` は実際に実行し、現在の filesystem state に基づく分岐を観測できるようにする
- `task.Output` のように実行しないと値を返せないものは空文字を返す。このため output に依存する分岐は real run と違い得ることを contract に書く
- upstream effect hook または file facade が入るまでの interim では、file mutation の dry-run coverage は selected package-level mutator に限る。`Create` / `OpenFile` のように returned file handle を後続処理が使う API は、型互換な fake handle を安全に返せないため、初期版では strict unsupported error にし、skipped effect を成功したかのように見せない。`CreateTemp` / `MkdirTemp` のように生成 path を返す API も同じく conservative unsupported とする

direct `os/exec` も observed command が dry-run mode を理解するため、Taskfile が `task.*` helper を使わず `exec.Command` を直接使っても planned command は event に残る。

## 13. command trace / fake replay

zuru は command fake を外部 wrapper や PATH hack ではなく command execution layer に埋め込む。目的は、実コマンドなしで task の結合結果や output-dependent branch を test できるようにすることである。

CLI shape は次を基本形とする。

```sh
zuru run --record-commands trace.jsonl Build
zuru run --replay-commands trace.jsonl Build
```

- `--record-commands` は実コマンドを実行しつつ、argv、dir、stdout、stderr、exit code、key material を versioned JSONL fixture に書く。command working directory が Taskfile directory 内にある場合は additive field `dir_rel` に taskfile-relative path も書き、replay 時には現在の Taskfile directory から復元する。これにより fixture を checkout path 非依存にできる。Taskfile directory 外の working directory は absolute `dir` だけなので、commit 済み portable fixture では Taskfile tree 内に留める
- `--replay-commands` は実コマンドを実行せず、fixture の stdout/stderr/exit code を返す
- `task.*` helper と direct `os/exec` の両方を同じ controller に接続する
- fixture に無い command は command failure ではなく test infrastructure failure なので strict error にする
- `--dry-run` とは別機能である。dry-run は effect を実行しないことを示し、replay は過去の実行結果で control flow を再現する
- captured stdout/stderr は control flow replay に必要なので fixture には verbatim で保存する。通常の external output event には出さない
- record fixture は sensitive artifact と見なす。自動 redaction を保証せず、commit する場合は利用者が review/sanitize する
- stdin と explicit env は値ではなく canonical digest を key material として保存する。inherited environment は全量保存しない

stdin digest は command を start する前に、reader を消費せず計算できる必要がある。`bytes.Buffer` / `bytes.Reader` / `strings.Reader` では未読 suffix を digest 化し、seekable reader では現在位置から EOF までを stream hash して元の位置へ rewind する。seekable input を全部 memory buffer にはしない代わりに、record/replay では入力サイズに比例した read cost を1回受け入れる。rewind できない streaming reader では digest と実行入力の両方を保証できないため、record/replay mode では command を実行せず `kind:"replay"` の strict error にする。通常実行では streaming stdin をそのまま使える。

並列実行時の replay key は canonical argv、normalized dir、stdin digest、explicit env digest、per-key occurrence counter から作る。argv/dir/stdin/env が完全に同じ並列 command が異なる output を返す場合、初期版は deterministic replay の対象外とする。explicit fake label は direct `os/exec` と Go source 互換の surface が重いため初期 scope に入れない。

## 14. cancellation と timeout

初期版では SIGINT/SIGTERM を run cancellation に変換する。top-level run は `context.Context` を持ち、`task.*` helper と observed `os/exec` の subprocess は cancellation を受け取れる実装にする。Unix では subprocess を専用 process group で起動し、shell が spawn した通常の child/grandchild を含めて cancellation 時に process group へ kill を伝播する。subprocess 自身が新しい process group/session を作って脱出した場合までは初期保証にしない。

timeout 機能は task metadata や CLI option の設計が必要なので後回しにする。

cancellation 時も event stream を閉じる。つまり、中断時には `task.end` / `cmd.end` / `run.end` に `cancelled` status を出し、agent が「出力が途切れたのか正常終了したのか」を区別できるようにする。

## 15. version と互換性

`run.start` に zuru version、minigo version、Go version を入れる。schema version `v` は event format の versionであり、zuru binary versionとは別に管理する。

zuru version は release stamping を優先し、未 stamping の `dev` binary では Go build info の module version に fallback する。`go install ...@main` のような module install では pseudo-version が取得元 revision に対応する。source checkout から build した binary で module version を持たない場合は、利用可能なら `zuru_revision` / `zuru_revision_time` / `zuru_revision_dirty` を `version` event と `run.start` に additive field として出す。

`github.com/podhmo/zuru/task` は type checking と editor support のための facade である。実行時には zuru binary に内蔵された host intrinsic が使われる。このため Taskfile 側 module が require する zuru versionと、実行した zuru binary versionがずれ得る。初期版では `run.start` に binary versionを出し、`zuru doctor` 相当の診断は後続課題とする。

event schema は additive change を許し、既存 field の意味変更や削除では `v` を上げる。agent consumer は未知の `type` と未知の `data` field を無視できる必要がある。

## 16. テスト戦略

実装時には少なくとも次を自動化する。

- JSONL contract test: stdout の全行が JSON object として decode でき、共通 field を持つ
- list test: task discovery、doc comment、params、非 task helper の除外
- run test: explicit task、引数、error propagation、複数 task
- task args test: positional order、type-directed scalar parse、variadic string、`--task-json` の `args` / `params`、missing/unknown/duplicate/conversion error
- error taxonomy test: parse/load error、trap code、panic、task error return、cancellation が error object kind と exit status に写像される
- dependency test: dedup、parallel/serial、cycle が deadlock せず error になる
- output capture test: `fmt.Println`、`os.Stdout`、`task.Log`、`task.Run`、direct `exec.Command`
- output projection test: quiet/text の stdout が suppression/rendering だけの違いになり、full event stream は成功・失敗のどちらでも persistent run record に残る。失敗時の text output には `run_record_path` が出る
- rerun-failed test: canonical typed args の復元、dependency failure で outermost failed task だけを explicit rerun 対象にすること、失敗なし no-op、explicit task selection との併用 error、incomplete record の拒否を確認する
- run record test: `zuru run` が `.zuru/runs/<run_id>.jsonl` に stdout filter の前の full event stream を保存し、quiet な成功 run でも残す。write failure は `run_record_incomplete` 付きで報告する
- failure digest test: error になった task/command の `span_id` を `run.end` から参照でき、stderr tail が parent task span にも伝播する
- show test: `last` / explicit `run_id` で record を読み、filter なしでは元の event stream、`--task` / `--failed` では matching span と descendant output だけが出る。成功 run の `--failed` は空 output になる
- dry-run test: filesystem mutation と subprocess をせず、planned effect が event に出る。coverage 外の returned-handle mutation を成功したかのように見せない
- cwd test: 相対 path が Taskfile directory に固定される
- file set test: repeated `-f` で helper が解決され、未指定 sibling は読み込まれない
- load trace test: entry file set、declared imports、materialized source package、host/internal/ambiguous load classification が event に出る
- init mode test: `run` は GoCompatibleInit で package init を実行し、inspection/list は init を実行しない
- module-less directory test: Go module を持たない directory でも実行できることを確認する
- tooling test: `-tags task` で zuru dependency missing と helper collision が type-check error になり、`zuru doctor` が module/tag/dependency の状態を説明する
- record/replay test: real command trace から captured output に依存する branch と結合結果を再現し、unmatched command が strict failure になり、same-argv parallel command が env-aware key で区別される
- cancellation test: interrupt 時に stream が `cancelled` で閉じる
- engine/session lifecycle test: 1 invocation 内の複数 task が state を共有し、independent run が独立した engine/session state で isolate され、cancelled engine/session が retry に使われない

並列 test は行の出現順全体を golden file にしない。`seq`、span、required event、終了 status を assertion し、race に弱い test を避ける。

### 16.1 Taskfile 側テスト layout

Taskfile 側のテストは pure helper unit test と zuru behavior test に分ける。pure helper は `taskfile_test.go` など通常の Go test file に書き、Taskfile と同じ `//go:build task` を付けて `-tags task` で実行する。`github.com/podhmo/zuru/task` の declaration は compile-time stub なので、Go test から `task.Run` / `task.Output` / `task.Deps` などの intrinsic を直接呼んではいけない。intrinsic が必要な logic は pure helper に切り出す。

task execution、dependency composition、command output に依存する分岐は zuru の record/replay でテストする。fixture は秘密情報を含み得るため review したうえで `testdata/zuru/*.trace.jsonl` に置くことを推奨 layout とする。通常の `go test` から zuru binary を起動する wrapper は初期推奨に入れず、CI や開発者が `zuru run --replay-commands` を直接実行する形にする。これにより Go unit test と zuru integration test の責務、実行時間、secret fixture の扱いを分ける。

## 17. 実装の段階

1. **foundation**: repository scaffold、go.mod、`cmd/zuru`、`internal/events`、最小 runner、`task` stub package。`list` / `run` / structured lifecycle event / logical load trace。
2. **effect boundary**: script output capture、`task.Sh` / `Run` / `Output`、direct `os/exec` interception、command output events、embedded command controller、selected `os` mutator coverage。
3. **dependency runtime**: `Deps` / `SerialDeps` / `F`、dedup、cycle、dependency graph events。
4. **dry-run**: selected os mutator と observed command の dry-run。同じ schema で skipped status を出し、coverage 外の returned-handle API は conservative fallback にする。
5. **hardening**: cancellation、structured error、module-less execution、version metadata、command record/replay、integration tests。
6. **later**: in-process namespace API、`zuru init` / `doctor`、typed task args、up-to-date 判定の強化。

## 18. 初期の実装リスク

- builtin `print` / `println` は capture できるが、upstream の output contract が単一 writer なので stdout/stderr の stream 区別を復元できない。正確な stderr 分類が必要になった場合は upstream output API の metadata 拡張を検討する。
- ordinary script output の task attribution は caller-aware surface に限られる。host internal write や subprocess output は同じ task の実行中でも byte stream だけでは attribution できない。
- `os.Stderr` facade の初期対応 surface は basic write と command wiring に限定する。`*os.File` を強く期待する operation では衝突する可能性がある。衝突した場合は zuru 内に複雑な例外処理を増やさず、minigo への upstream change を検討する。
- `exec.Cmd` 互換 proxy は public field と method surface が広い。初期版は task runner で使われる主要 surface (`Run`, `Start`, `Wait`, `Output`, `CombinedOutput`, `Dir`, `Env`, `Stdout`, `Stderr`, `Stdin`) に限定し、未対応 member は silent fallback せず error にする。
- minigo の host value reflection で不足が見つかった場合、zuru 内に複雑な workaround を置かず、minigo upstream の課題として分離する。
- load trace の raw resolver event は host-internal source load (`io/fs` など) を含み、host-bound import を含まない。classification heuristic が不十分な場合は zuru 内で曖昧さを隠さず、minigo upstream の tracing hook を検討する。
- record fixture は captured stdout/stderr を verbatim で保存するため secret を残しやすい。zuru は fixture を sensitive artifact として扱い、stdin/env は canonical digest に留めるが、commit 前の review/sanitize は利用者の責務とする。
