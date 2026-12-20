# まっさらな環境に置かれた zuru binary の再探索

created: 2026-12-20

## 目的

[初回の bare binary exploration](2026-12-20-bare-binary-exploration.md) 後に入った修正を含む zuru を、再び repository 外の isolated directory と Go toolchain のない container で観測する。対象は機能の正しさだけでなく、binary 単体から情報を発見・取得できるか、AI が help/init/doctor/go doc の導線だけで実用的な Taskfile を書けるかである。

非目標:

- 初回 report の全 matrix を機械的に再実行すること
- 不具合をその場で実装すること
- untrusted script を安全に実行する sandbox 評価。zuru の Taskfile は trusted code である

## 結論

前回の major issue の多くは解消している。特に conventional help/version flag、no-args hint、version provenance、representative `init`、slice formatting、typed args の event 表現、parallel dependency failure の graceful drain、SIGINT の subprocess tree への即時伝播、ordinary/builtin output attribution は改善を確認した。

一方で「まっさらなバイナリがぽつんと置かれた状態」の評価では、最大の発見は **zuru binary が実行時に Go toolchain discovery を必要とする**ことだった。Go のない Debian/Alpine container では `zuru init` はできるが `zuru list` / `zuru run` は `go env GOROOT` に失敗して動かない。error message 自体は明確だが、`zuru help` はこの前提を示さず、`zuru doctor` も Go toolchain 不在を検出せず exit 0 だった。したがって現状は module-less ではあっても Go-less ではない。

AI が help をもとに使いこなせるかは条件付きで yes である。Go toolchain と network があり、`go mod init` / `go get github.com/podhmo/zuru` まで進めば、`zuru init` の representative Taskfile と `go doc -all github.com/podhmo/zuru/task` から core API (`Deps`, `F`, `Run`, `Sh`, `Output`, `Target` など) に到達できる。simple task、typed args、dependency composition、subprocess execution までは help/init/go doc だけで書ける見込みが高い。

ただし binary と Go toolchain だけがあって network がない場合、または binary が copy されただけで Go module が未設定の場合、API reference 取得は弱い。これは writer API を binary に埋め込まないという既決定の範囲内だが、offline acquisition 上の制限として残る。さらに event envelope (`v`, `seq`, `run_id`, top-level `task`/`span_id`, terminal `run.end`) の consumer contract は help から取得できない。machine consumer は出力を観測すれば推測できるが、stable contract としての発見可能性は低い。

## 方法

対象 revision は `13e64accf6caace964c7258b82cbfbb66c1977f8`。host で `go build ./cmd/zuru` した binary を repository 外 `/home/ubuntu/repos/zuru-sandbox-run2` に置いた。host は Go 1.27.1 linux/amd64。

binary:

| binary | size | SHA256 | linking |
| --- | ---: | --- | --- |
| `bin/zuru` | 19,760,607 bytes | `9e29e8c793f5b4b9690d4a37571a24c9e787a3dcaf59a202513660400011b8cd` | dynamic, glibc |
| `bin/zuru-static` (`CGO_ENABLED=0`) | 19,578,337 bytes | `577cb8ebcf42cb205da43bf28009ac34518db7d2c01a7f97bec3049285f58ebd` | static |

探索環境:

- host: Ubuntu VM、Go 1.27.1、network あり
- `debian:bookworm-slim` container: glibc あり、Go toolchain なし
- `alpine:3.21` container: musl、Go toolchain なし

初回 report 作成者と同様、探索者は zuru の設計を既知である。ただし onboarding 評価では、まず help/init/doctor の出力だけを見て進め、その後に `go doc` へ進む順序を固定した。fixture は repository 外に作り、Taskfile API は `go doc` で確認した範囲で使った。

## 観測

### 1. truly blank container

`alpine:3.21` で dynamic glibc binary を実行すると、shell レベルでは `exec /work/bin/zuru: no such file or directory` だった。これは zuru 自体の error ではなく、glibc dynamic loader を持たない musl環境で dynamic binary を実行したためである。`CGO_ENABLED=0` の static binary では `--help` / `version` / `init` は動いた。

Go toolchain のない Alpine/Debian container では、`zuru-static init` は `Taskfile.go` を作れたが、`list` / `run` は exit 1 だった。error は次の原因を明示する。

> could not determine GOROOT: failed to run 'go env GOROOT': exec: "go": executable file not found in $PATH

同じ container での `doctor` は Taskfile exists/build tag/module-less warning などを出して exit 0 だったが、`go` binary や GOROOT resolution を check しなかった。利用者は doctor が pass/warn だけで終わったあとに、初めて `list` / `run` で runtime prerequisite に気づく。

Go がない環境でも `run.start.data.go` は `go1.27.1` だった。これは host toolchain ではなく zuru binary の Go runtime/version metadata を表している可能性が高いが、field 名だけでは区別しにくい。

### 2. help/init/doctor の onboarding

host の空 directory での結果:

| input | exit | 観測 |
| --- | ---: | --- |
| `zuru` | 2 | `missing command; run 'zuru --help' for usage` |
| `zuru --help` / `-h` / `help` | 0 | command usage、task selection、execution model、effect tracing、command traces、composition、Taskfile API/tooling を返す |
| `zuru --version` / `version` | 0 | zuru pseudo-version、full revision、revision time、minigo version、Go versionを返す |
| `zuru help init` | 0 | command-specific help ではなく generic help |
| `zuru init` | 0 | representative `Taskfile.go` を作り、next action を JSON event に出す |

`init` の生成物は `Default` から `Lint`/`Build` を `task.Deps` で呼び、`task.F(Compile, "api")`、typed CLI params を持つ `Deploy` を含む。前回の「`task.Log` だけの最小例」から改善し、dependency composition と typed args の雛形が binary から得られる。

module-less のまま `list` / `run` は成功した。doctor は module なし・zuru dependency なし・named-file smoke 不可を warning として説明した。`go mod init` と `go get github.com/podhmo/zuru@main` の後は `go doc -all github.com/podhmo/zuru/task` で API と semantics を読め、doctor は全 check を ok で返した。

`go doc` には少なくとも次が書かれており、実用 API の発見性は高い。

- `Deps`: parallel、dedup、failure 時も開始済み dependency を await
- `SerialDeps`: 順次実行、failure 後は後続を開始しない
- `F`: 引数 bound dependency invocation
- `Run`/`RunIn`/`Sh`: subprocess streaming
- `Output`: stdout capture
- `Target`: mtime based freshness
- `Log`: structured semantic log

一方、`task.Output` の dry-run semantics は `go doc` からは読み取れなかった。

### 3. invocation / formatting / invalid shape

`Echo(name string, count int, loud bool, tags ...string)` に対して、positional、`--task-json` ordered args、named params の3形式がすべて成功した。前回は invocation form によって `task.start.data.args` の表現が違ったが、今回は3形式とも typed な `["bob",3,true,"x","y"]` だった。

`task.Log("echo", ..., tags)` の message は `echo bob 3 true [x y]` で、interpreter internal representation は漏れなかった。`[]string{"x","y"}` も `slice [x y]` だった。

`func Hidden() string` は list に出ず、run では `no task "Hidden" (run list to inspect tasks)` の usage error だった。これは silent omission に見えるが、`go doc` の package comment に unsupported exported function は task でなく list から omit されると明記されているため、現在は documented behavior である。

### 4. dependency failure / cancellation

`FailFast` (`exit 7`) と `SlowDep` (`sleep 4`) を parallel dependency に持つ `FanoutFail` は exit 1、約4,018 ms だった。`FailFast` failure 後も `SlowDep` の `slow-done`、`cmd.end status:ok`、`task.end status:ok` が出てから caller の dependency error と `run.end` が出た。sleep process は残らなかった。初回の orphan/lifecycle loss は解消している。

`LongSleep` (`sleep 30`) 実行中に 1 秒後 SIGINT を送ると、signal 後約2 ms で zuru は exit 130 になった。`cmd.end` / `task.end` / `run.end` は `cancelled` で、`sleep 30` は残らなかった。前回の 30 秒 wait は解消している。

### 5. subprocess / script output / parallel attribution

- `task.Output("printf", "abc\n")` は stdout を event stream へ出さず、返り値 `abc` / length 3 を script が使えた
- `task.Sh` の child stdout/stderr は `cmd.stdout` / `cmd.stderr` に分かれた
- direct `os/exec.Command` with `cmd.Stdout = os.Stdout` も `cmd.start` / `cmd.stdout` / `cmd.end` に入った
- `fmt.Println` は `script.output` になり、top-level `task` / `span_id` を持った
- builtin `print` も raw stderr に漏れず、`script.output` stream stdout として capture され、top-level attribution を持った
- parallel dependencies `NoisyA`/`NoisyB` の `fmt.Println` は、それぞれ正しい task/span attribution付きで interleave した

重要な schema 観測として、attribution は `data` の中ではなく event top-levelにある。例: `{"type":"script.output","span_id":"s1","task":"OrdinaryOutput","data":...}`。machine consumer が `data` だけを見ると attribution を見落とす。help は JSONL であることだけを示し、envelope field や terminal event の説明はない。

### 6. dry-run / filesystem effect / target

`os.MkdirAll` / `os.WriteFile` を使う task を `--dry-run` で実行すると、filesystem は変更されず `effect.start` / `effect.end status:skipped` が出た。`--trace-effects` の real run では同じ event が `status:ok` で出て file が作られた。`task.Target` は dependency より target が新しい間 true、dependency touch 後 false を返した。

`task.Output` を `--dry-run` で実行すると command は `status:skipped` になり、返り値は空文字・length 0 だった。したがって output-dependent control flow は real run と分岐し得る。これは初回 report と同じで、design 上の挙動だが、writer API reference からは発見しにくい。

### 7. command record/replay

subprocess が `cmdartifact.txt` を作る task を record し、file を消して replay すると、stdout `command-out` と exit 0 は再現されたが file は復活しなかった。replay fixture schema は stdout/stderr/exit code/argv/dir/occurrence を持つ。

help は recorded stdout/stderr/exit code と digest policy、secret riskを説明する。一方、「subprocess の filesystem side effect は replay されない」という operational semantics は明示されていない。初回と同じ穴である。

### 8. file set / composition

`Taskfile.go` が sibling `task_helpers.go` の helper を呼ぶ場合、default single-file load では list は task を返すが run は `undefined: helperMessage` で失敗した。`zuru run -f Taskfile.go -f task_helpers.go UseHelper` は成功した。help に repeated `-f` の説明はあるが、runtime error 自体に sibling file や `-f` への hint はない。

root から `zuru run -f sub/Taskfile.go Whereami` を実行すると、`run.start.cwd`、child `pwd`、生成 file の位置はすべて subdirectory 側だった。`task.Env` も読めた。

## 解釈

### 改善した点

初回 report で tracker に入った中心項目は概ね解消している。

| 初回の問題 | run2 の結果 |
| --- | --- |
| `--help`/`--version` が unknown command | 両方 exit 0 |
| no-args hint なし | `zuru --help` への hint あり |
| version provenance なし | pseudo-version/full revision/time/minigo version が出る |
| init が最小すぎる | deps/F/typed args を含む representative Taskfile |
| slice が internal representation | `[x y]` に formatting される |
| positional/raw args と JSON typed args の event 不整合 | 3形式とも typed args に揃う |
| named paramsの args 欠損 | typed args に揃う |
| `run.end.task_count` の曖昧さ | `task_started_count` / `task_info_count` に分割済み |
| parallel failure が sibling/subprocessを孤立させる | graceful drain で lifecycle が閉じる |
| SIGINT が grandchild に効かない | signal 後数 ms で cancelled stream が閉じる |
| builtin print が raw stderr に漏れる | attribution付き `script.output` になる |
| ordinary output attribution なし | parallel dependencyでも task/span attribution が付く |

### bare binary としての残りの穴

最大の穴は runtime boundary である。zuruは Go source を解釈する task runnerなので Go toolchain 前提自体は不合理ではないが、現状は次の3点が食い違っている。

1. binary は `init`/`help`/`version` までは Go なしで動く
2. `list`/`run` だけが Go toolchain discovery に失敗する
3. doctor はその前提を診断しない

「module-less execution possible」という説明は、利用者に Go-less execution まで期待させ得る。Go toolchain を前提にするなら install/help/doctor で explicit にすべきである。逆に single binary distribution を目指すなら、stdlib/source resolution を bundled/embedded する設計が必要になる。これは実装方針の差が大きいので open question 向きである。

また、default build の dynamic linking は release/distribution を考えると無視できない。今回の host default build は glibc dynamic binaryで、Alpine では loader 起因で起動すらしない。`CGO_ENABLED=0` で static binary を作れば起動するが、Go toolchain prerequisite は残る。zuru に公式 release archive ができたとき、static linking を保証するか、target libc を明記するかが必要である。

### AIは使いこなせるか

現状の到達度を3段階に分ける。

| レベル | help/init/doctor/go doc で到達できるか | 根拠 |
| --- | --- | --- |
| bootstrap/simple task | できる | `--help`、no-args hint、`init`、`list`、`run`、doctor warning が揃う |
| practical task writing | Go module + network があれば概ねできる | `go doc -all` が core API と dependency semantics を返す。init に representative example がある |
| machine consumer implementation | 不十分 | JSONL であることは分かるが、envelope/attribution/terminal `run.end`/error taxonomy が help にない |
| truly bare offline operation | できない | Go toolchain必須。API reference は外部 module/network依存 |

したがって「AI は help message をもとに使いこなせるか」への答えは、**Taskfile を書く writer としてはかなり改善したが、event streamを implement する consumer としてはまだ不十分**である。

### task runner の探索 task set

初回 report の A–I matrix は有効だった。run2 で特に重要だと確認できたのは次の更新である。

- distribution/onboarding は「moduleなし」だけでなく、**Go toolchainなし、musl/glibc、offline、networkあり、Go version差**を分けて試す必要がある
- observability は JSONL parse 可否だけでなく、attribution が top-level field にあること、terminal event、schema version、event stability を consumer 視点で試す必要がある
- failure/cancellation は task runner の中心契約であり、feature matrix の末尾ではなく early gate にすべきである
- record/replay/dry-run は「何を実行しないか」だけでなく、「返り値や filesystem effect がどう変わるか」を必ず観測する必要がある

言語トランスパイラの探索が「普段のツールを書けるか」に重心を置くのに対し、task runner は **project choreograph の信頼性**が中心である。したがって task set は application functionality より先に、dependency graph、process ownership、cleanup、observability、incrementality、replay determinism を叩くべきである。

## 残っていること

actionable work は `TODO.md` に振り分けた。

- doctor/help が Go toolchain runtime prerequisite を扱わない問題
- dry-run/replay semantics が canonical writer/CLI surface に不足している問題
- machine consumer向け event envelope/schema の discovery 導線がない問題

design decision が必要なものは open question に振り分けた。

- zuru binary をどこまで self-contained にするか。Go toolchain prerequisite を explicit contract にするのか、bundled runtime artifact を目指すのか。release binary の static linking/libc 方針も同じ decision に含める

今回は tracker へ登録しないもの:

- invalid shape (`func Hidden() string`) の omission: `go doc` に明記済み
- repeated `-f` が必要な helper error: help に file set rule があり、error も具体的。改善余地はあるが重大な発見性問題ではない
- dependency key に pointer らしき値が入ること: run 内 correlation には使える。cross-run stable key が必要になった時点で再評価する
