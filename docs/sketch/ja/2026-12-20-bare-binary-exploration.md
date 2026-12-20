# まっさらな環境に置かれた zuru binary の探索

created: 2026-12-20

## 目的

gom の [sandbox-exploration](https://github.com/podhmo/gom/blob/main/docs/ja/sandbox-exploration.md) の抽象構造 — 真っさらな作業場で触り、成功・迂回・諦め・発見可能性を時系列で残す — を task runner である zuru に適用する。gom と同じ題材をなぞるのではなく、task runner に必要な観測点を作り、bare binary だけで AI/agent が使いこなせるかを評価する。

問いは次の3つである。

1. bare binary がぽつんと置かれたとき、そこから利用方法を発見・取得できるか
2. AI は help message をもとに zuru を使いこなせるか
3. task runner の探索で要求されるタスクセットは何か

## 方法と範囲

zuru repository の `2e6bf14` で `go build ./cmd/zuru` し、repository 外の isolated directory `/home/ubuntu/repos/zuru-sandbox` に binary だけをコピーした。binary は 19,699,708 bytes、SHA256 は `d220f41911f2cb8aa91e945428495d816faa743e615df317408e074ee9a882a0` だった。実行環境は Go 1.27.1 linux/amd64 である。

最初に empty directory で bootstrap 系 command を試し、その後に題材ごとの directory を作った。

- bootstrap: no-args/help/init/doctor/module-less execution
- core: task discovery、typed args、positional/JSON invocation、invalid shape
- deps: parallel/serial/dedup/cycle/failure propagation
- commands: child stdout/stderr、capture、direct `os/exec`、script output、env
- effects: dry-run、filesystem effect tracing、`task.Target`、returned handle
- load: repeated `-f`、未指定 sibling
- composition: subdirectory Taskfile、recursive zuru subprocess
- trace: command record/replay
- cancel: SIGINT と in-flight subprocess

注意として、この探索者は zuru repository の design/task package を読んだ状態でシナリオを作った。したがって厳密な zero-knowledge 実験ではない。ただし bootstrap command の出力と、「help だけでは得られない情報が何か」は客観的に分離できる。

## 結論

### bare binary の発見可能性

現状は「簡単な task なら辿り着けるが、実用レベルでは binary 単独では不十分」である。

よい導線:

- `zuru help` は command 一覧、positional/`--task-json`、record/replay、composition、doctor/init への入口を JSONL の `help` event として返す
- `zuru init` は module-less directory でもそのまま実行できる最小 `Taskfile.go` を作る
- `zuru doctor` は module、zuru dependency、build tag、named-file smoke check を structured event で説明する
- `zuru list` は task name、doc comment、parameter name/type/variadic を machine-readable に返す

欠けている導線:

- 引数なしは `missing command` で exit 2 だが、`zuru help` への hint を出さない
- `--help`、`-h`、`--version` は unknown command として exit 2 になる。一般的な CLI 習慣から最初に試す入力が全部失敗する
- `zuru help` の text は JSON string に nested されている。AIには読めるが、shell で直接見る人間には escaped text で読みにくい
- command-specific help はない。`zuru help init` も generic help を返す
- `task.Deps`、`task.Sh`、`task.Output`、`task.Target` など public Taskfile API の一覧と意味は help/init から分からない。`zuru init` が作るのは `task.Log` だけの最小例である
- `go doc github.com/podhmo/zuru/task` には API 説明があるが、そこへ辿るには module を作り `github.com/podhmo/zuru` を require する必要がある。bare binary はその手順を直接提示しない
- repository に README や install 文書はなく、tagged release もない。`go install github.com/podhmo/zuru/cmd/zuru@main` は成功するが、その binary も `zuru version` で `zuru:"dev"` を返し、取得元 revision に辿れない

### AI は help だけで使いこなせるか

simple task では使える。実用 task runner としては使いこなせない。

help + init だけで可能なのは次である。

1. `zuru init` で `Default` を作る
2. `zuru list` / `zuru run` で実行する
3. help に書かれた positional/`--task-json` invocation、dry-run、record/replay、subdirectory execution の存在を知る

一方、実用 task を書くために必要な次の情報は help だけでは得られない。

- dependency を並列/直列で組む API (`Deps`, `SerialDeps`, `F`)
- subprocess の stream/capture API (`Sh`, `Run`, `RunIn`, `Output`)
- up-to-date 判定 (`Target`)、environment (`Env`)、structured log (`Log`) の signature と返り値
- dry-run の `Output` が空文字を返すこと、returned-handle API が unsupported error になること
- record/replay は filesystem side effect を再生しないこと
- cancellation/error semantics と observable event の読み方

したがって現状では、AI は repository source か Go module 経由の `go doc` を参照できて初めて実用 API に辿り着く。bare binary のみを前提にするなら、少なくとも `zuru help task` 相当の API reference、または `init` の生成例に representative task set を含める必要がある。

## 探索ログ

### 1. bootstrap

empty directory での結果:

| input | exit | stdout | stderr | 観測 |
| --- | ---: | --- | --- | --- |
| `zuru` | 2 | 3 JSONL | empty | `missing command`。help hint なし |
| `zuru help` | 0 | 3 JSONL | empty | `help` event の `data.text` に generic help |
| `zuru --help` | 2 | 3 JSONL | empty | `unknown command --help` |
| `zuru -h` | 2 | 3 JSONL | empty | `unknown command -h` |
| `zuru doctor` | 1 | 3 JSONL | empty | missing Taskfile。hint は `zuru init` |
| `zuru list` | 1 | 3 JSONL | empty | missing file は load error |
| `zuru run` | 1 | 3 JSONL | empty | missing file は load error |
| `zuru init` | 0 | 3 JSONL | empty | starter `Taskfile.go` を作成 |
| 2回目の `zuru init` | 2 | 3 JSONL | empty | already exists は usage error |
| init 後 `zuru doctor` | 0 | 7 JSONL | empty | module-less であることは warn。実行可能だが editor/type-check には module が必要と説明 |
| init 後 `zuru list` | 0 | 5 JSONL | empty | `Default` を doc comment 付きで発見 |
| init 後 `zuru run` | 0 | 8 JSONL | empty | `task.Log` が structured event になる |

module-less のまま starter task は実行できた。これは要求通りである。ただし runtime が Go toolchain から完全に独立しているわけではない。`GOROOT=/nonexistent` を明示すると locator 初期化が `go env GOROOT` 失敗で exit 1 になり、error kind は `command` だった。`PATH` から `go` を外しても、この VM では build machine と同じ `/usr/local/go` が残っているため local subpackage import 付き task は実行できた。真の Go-less machine は未検証であり、少なくとも runtime prerequisite として Go source/toolchain discovery の扱いを利用者が理解する必要がある。

module ありの tooling 導線はよかった。`go mod init`、`go get github.com/podhmo/zuru@main`、`go mod tidy` の後では、doctor の全 check が ok/warn なしで通り、`go test -run '^$' Taskfile.go` と `go test -tags task ./...` が成功した。`go doc github.com/podhmo/zuru/task` では public API と doc comment を読めた。

### 2. task discovery / invocation

fixture には exported task、typed/variadic args、non-exported helper、invalid return shape を入れた。

成功したもの:

- `zuru list` は `Build`, `Default`, `Hello`, `Lint`, `NoReturn`, `Slice` を返し、`Hello` の `name string` / `count int` / `loud bool` / variadic `tags` を params に出した
- positional `Hello:bob,3,true,x,y` は実行できた
- `--task-json '{"name":"Hello","args":["bob",3,true,"x","y"]}'` は実行できた
- named params `{"name":"bob","count":3,"loud":true,"tags":["x","y"]}` も実行できた
- missing args は exit 2 / kind `usage` / `takes at least 3 positional args` になった
- int conversion failure も exit 2 / kind `usage` になった
- unknown task は exit 2 / `run list to inspect tasks` という actionable message になった

観察した不都合:

- invalid shape (`func ReturnsString() string`) は list に出ず、run でも単に `no task` になる。仕様上は非 task だが、利用者には silent omission に見える
- positional invocation の `task.start.data.args` は parse 後ではなく raw string (`"3"`, `"true"`) だった。`--task-json` では number/bool が残るため、event 上の表現が invocation form に依存する
- named params invocation の `task.start.data.args` は `null` だった。`run.start.requested_tasks` には params が残るが、task span 側だけを見ると actual arguments を復元しにくい
- `task.Log("slice", tags)` の message は `slice &{[x y] 0 0 <nil> 0x... <invalid Value>}` のようになり、interpreter internal representation が漏れた。variadic param でも同じだった。structured log の可読性を大きく損なう

### 3. dependency execution

`Prepare`、引数付き `Compile` x2、duplicate `Compile("a")`、serial `Package`/`Verify` を使った。

成功したもの:

- 3つの 150ms 級 dependency command が全体約153msで終わり、parallel execution が確認できた
- duplicate `Compile("a")` は `task.skip` / reason `dedup` になった
- serial dependency は `mode:"serial"` の `dep.edge` を伴い順番に実行された
- cycle は deadlock せず exit 1 になり、`dependency cycle at CycleB` を含む error になった

不都合:

- cycle error は wrapper が何段も重なり、同じ traceback が `dep CycleB: dep CycleA: ...` のように長大化した。検出はできるが診断は読みにくい
- `dep.edge.key` は `0x...` の pointer 値を含む。同一 run 内の dedup 観測には使えるが、安定した semantic key ではない
- `run.end.task_count` は dependency を含まず explicit top-level task 数だけだった。dependency run では 6 task が `task.start` したが `task_count:1` だった。field 名から期待される意味とずれる

重大な failure propagation 問題を再現した。`FanoutFail` が `FailFast`（即失敗）と `SlowDep`（4秒 sleep）を parallel dependency に持つ fixture では、zuru は約16msで exit 1 になった。このとき `SlowDep` の `task.end` / `cmd.end` は出ず、`sh -c ... sleep 4 ...` と `sleep 4` は PID 1 の子として残った。event stream は閉じるが、in-flight dependency の lifecycle event と subprocess 後始末が失われる。

### 4. command / output capture

成功したもの:

- `task.Sh` の child stdout/stderr はそれぞれ `cmd.stdout` / `cmd.stderr` になり、task/span attribution が付いた
- exit 7 の child command は `cmd.end.status:error`、task error、run exit 1 に伝播した
- `task.Output` の captured stdout は external output event に出ず、byte 数だけ `cmd.end` に残った。返り値は script 内で使えた
- direct `os/exec` で `cmd.Stdout = os.Stdout` / `cmd.Stderr = os.Stderr` した command も `cmd.*` event に入った
- `task.Env` は environment variable を読めた

既知どおりの制限:

- `fmt.Println`、direct `os.Stdout`/`os.Stderr` write は task attribution のない run-level `script.output` だった
- builtin `print` は zuru stdout の JSONL に入らず、host process stderr にそのまま出た。このため machine consumer は stdout だけでなく raw stderr の存在も扱う必要がある

dry-run:

- subprocess は実行されず、`cmd.start.dry_run:true`、`cmd.end.status:"skipped"` になった
- `task.Output` は空文字を返し、script の `task.Log` は `captured ` になった。これは design.md どおりだが help にはなく、output-dependent branch が real run と変わり得る
- `command_mode` は dry-run でも `"real"` だった。mode 名だけを見ると実実行に見えるため、consumer は `dry_run` field を見る必要がある

### 5. filesystem effect / up-to-date

成功したもの:

- `os.MkdirAll` / `os.WriteFile` は dry-run で filesystem を変更せず、`effect.start` / `effect.end status:skipped` が出た
- `--trace-effects` 付き real run では同じ event が `status:ok` で出て、file が作成された
- `task.Target(target, dep)` は dep を touch する前は true、touch 後は false を返した
- `os.Create` を使う returned-handle task は dry-run で conservative unsupported error になり、成功したかのように見せなかった。これは design.md どおりである

制限:

- `--trace-effects` の real run では `os.Create` の event は出るが、返された handle の `WriteString` は effect event にならない。coverage が selected package-level mutators であることは help にも明記されているが、write 本体を追うことはできない

### 6. explicit file set

`Taskfile.go` が `task_helpers.go` の helper を呼ぶ fixture を使った。

- default の single-file load では `zuru list` は成功し task を返したが、`zuru run` は `undefined: helperMessage` / trap code `MG-UNDEF` で exit 1 になった
- `zuru run -f Taskfile.go -f task_helpers.go` は成功した
- file order を逆にしても成功した
- `load.entry` は両 file と declared imports を structured に示した

`list` が static discovery で成功し `run` が runtime resolution で失敗するのは仕様どおりだが、bare binary 利用者には「list に出るのに run できない」挙動として見える。error は十分具体的なので、大きな問題ではない。

### 7. composition / cwd

root directory から `zuru run -f sub/Taskfile.go` を実行すると、`run.start.cwd` と child command の `pwd` が両方とも subdirectory になった。生成された marker file も root ではなく sub にできた。subdirectory に cd して実行した場合も同じだった。

recursive zuru subprocess も実行できた。child zuru の JSONL は parent から見ると `cmd.stdout` の JSON string text になる。二段階 decode は可能だが、parent event stream へ nested event は forwarding されない。これは help/design どおりである。

### 8. command record/replay

`RunEcho` と `CreateArtifact` を record すると、versioned fixture には argv、dir、occurrence、stdout、stderr、exit code が保存された。replay では echo output が再現され、exit は 0 だった。

重要な観測:

- record 時に作られた `artifact.txt` を消して replay しても、file は復活しなかった。replay は command の stdout/stderr/exit code を返すが、subprocess の filesystem side effect は再生しない
- task の順序を逆にしても同じ command fixture は replay できた。少なくとも単純な順序違いでは strict failure にならない
- help は record/replay flag を教えるが、side effect が replay 対象外であることや fixture が sensitive artifact であることの運用上の意味までは説明しない

### 9. cancellation

`sleep 30` を shell command として実行し、1秒後に zuru process へ SIGINT を送った。zuru の exit code は最終的に 130 で、`cmd.end` / `task.end` / `run.end` は `cancelled` になった。しかし duration は約30秒だった。つまり SIGINT 後すぐには終わらず、sleep が自然終了するまで待った。

これは design.md §14 の「`task.*` helper の subprocess は cancellation を受け取れる実装にする」「cancellation 時も event stream を閉じる」という要求に反する。shell 直接子へ signal が届いても、grandchild が stdout/stderr pipe を保持し続ける形になっている可能性が高い。少なくとも利用者からは cancellation が効かない。

## 成功したもの / 第一の財産

- module-less の `init` → `list` → `run` がそのまま動く
- JSONL stdout は観測した全 successful/failed case で parse 可能だった
- list が doc/params/type/variadic を machine-readable に出す
- typed scalar args、variadic args、repeated `--task-json`、missing/conversion error が機能する
- parallel execution、dedup、serial deps、cycle detectionがある
- child stdout/stderr、exit status、capture、direct `os/exec` が event stream に入る
- dry-run の planned command/effect event、selected filesystem mutator coverage、returned-handle strict unsupported がある
- repeated `-f`、subdirectory cwd anchor、recursive subprocess composition が動く
- command record/replay が stdout/stderr/exit code を制御下に置ける
- doctor/init が module/editor tooling の次の一手を structured に説明する

## 不備・危険領域

優先度が高いもの:

1. **SIGINT が in-flight shell pipeline に即時伝播しない**。`sleep 30` は30秒待たれた。design.md §14 と矛盾する
2. **parallel dependency failure が sibling task/subprocess を置き去りにする**。run は早期に exit し、sibling の `cmd.end`/`task.end` が欠け、process が PID 1 に reparent された
3. **bare binary の onboarding が弱い**。`--help`/`--version` が失敗し、public Taskfile API は binary 内から取得できない
4. **version provenance がない**。`go install ...@main` でも `zuru:"dev"` で、binary を source revision に結び付けられない

中程度:

5. `task.Log` / `fmt` 系で slice が interpreter internal representation になる
6. invalid task shape が silent omission になる
7. `run.end.task_count` が dependency task を含まず、field 名だけでは意味を誤解しやすい
8. named params の `task.start.args` が null で、raw positional と typed JSON で event 表現が揃っていない
9. cycle error message が wrapper と traceback の repetition で長大化する
10. dry-run/replay の semantics は design にあるが binary help からは十分に取れない

既知として design/docs に明示済みだが consumer が注意すべきもの:

- ordinary script output は task attribution なし
- builtin `print`/`println` は raw host stderr へ漏れる
- filesystem effect coverage は selected package-level mutators に限られる
- replay は filesystem side effect を再生しない

## task runner に要求される探索タスクセット

zuru は言語トランスパイラではないので、「普段作るツールを書く」題材よりも、runner の責務境界を直接叩く matrix が必要である。少なくとも次の task set を exploration または regression test として回す価値がある。

### A. distribution / onboarding

- bare binary no-args、`--help`、`-h`、`help`、`--version`、unknown command
- `init`、既存 file への再 init、doctor、module-less/moduleあり
- version provenance と install path (`go install`、release archive、source build)
- offline machine、Go toolchain が無い/違う場所にある machine

### B. discovery / invocation

- default task、explicit task、複数 task、順序
- doc comment、private/helper function、invalid shape、同名 collision
- positional scalar parse、bool/int/[]string/variadic、JSON args/params
- unknown/missing/duplicate/conversion error、comma/whitespace/empty string
- repeated invocation と interpreter state の shared/isolated semantics

### C. dependency graph

- parallel、serial、dedup、shared transitive dependency、diamond graph
- cycle、self-cycle、deep dependency chain
- dependency failure、複数同時 failure、failure 後の sibling cancellation/await
- explicit task failure と dependency failure の error kind/exit status

### D. subprocess boundary

- stdout/stderr interleaving、newlineなし、巨大行、binary/invalid UTF-8
- exit code、signal termination、not-found executable
- cwd/env/stdin、pipe、shell quoting、`sh` 非依存の direct exec
- captured output、combined output、direct `os/exec` field mutation
- command timeout/cancellation、process group、grandchild cleanup

### E. filesystem / incrementality

- read/write/mkdir/remove/rename/symlink/truncate/temp file
- file handle method、coverage 外 API、permission error
- target mtime、missing dep/target、equal timestamp、generated dependency
- dry-run planned effect と real effect の対応
- concurrent write / path escape / symlink race（untrusted sandbox ではなく trusted script の事故防止として）

### F. loading / project layout

- module-less、root module、nested module、workspace
- repeated `-f`、missing helper、build tag、file order
- subdirectory cwd anchor、recursive composition、import closure
- init/package state、複数 task の shared state、独立 run の isolation

### G. observability / machine consumption

- stdout 全行が JSONL か、raw stderr が漏れないか
- run.start/run.end、seq、span/parent span、absolute timestamp、duration
- parallel event attribution、unknown attribution を推測しないこと
- error kind、trap code、exit status の stability
- secret-like argv/output/fixture の扱い、redaction contract

### H. dry-run / record / replay

- command skip、filesystem effect skip、read/control flow実行
- output-dependent branch、returned handle strict failure
- record fixture schema/versioning、stdout/stderr/exit code replay
- unmatched command、same argv parallel occurrence、env/stdin digest
- replay が filesystem side effect を再生しないことの明示

### I. lifecycle / robustness

- SIGINT/SIGTERM、timeout、child process cleanup、orphan 防止
- parallel failure時の lifecycle completion
- panic/trap/load error/internal error/cancelled の終端 event
- long-running output backpressure、deadlock、queue overflow

今回の探索では A–H の多くを触れたが、I が最も危険な穴だった。task runner は child process を所有する tool なので、cancellation/failure/orphan cleanup は補助機能ではなく中心契約である。

## 次に入れるべき tracker 項目

今回の観測から少なくとも次を actionable item として残す。

- cancellation を shell grandchild まで含めて機能させ、cancellation test を追加する
- parallel dependency failure 時に sibling lifecycle を close し、orphan subprocess を残さない semantics を実装する
- `task.Log` / fmt 系で interpreter slice が内部表現にならないようにする
- conventional help/version flag と no-args hint を改善する
- install/build binary が source revision を報告できるようにする
- bare binary から task API reference へ到達できるようにする方法を決める

最後の API reference は実装方法が未決なので open question 寄りである。他は具体的な不具合または明確な UX 欠損として TODO 向きである。
