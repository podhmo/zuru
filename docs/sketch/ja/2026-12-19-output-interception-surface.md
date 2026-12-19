# output interception surface の検証

created: 2026-12-19

## 目的

open question `output-interception-surface` の検証として、`print` / `fmt` / `os.Stdout` / `os.Stderr` / direct `os/exec` / file mutation を、minigo v0.1.0 の host binding/facade と zuru 側 proxy でどこまで JSONL event 化できるかを fixture ベースで確認する。

確認したいことは次の4つである。

- `minigo.WithOutput` に渡した writer で script output のどこまでを capture できるか
- `os.Stdout` / `os.Stderr` facade の実挙動と差し替え可能性
- direct `os/exec` を observed command proxy で lifecycle event 化できるか
- file mutation を package symbol replacement で effect event 化できるか

非目標:

- zuru 本体の complete な `exec.Cmd` / `os.File` 互換実装
- sandbox や untrusted script 対策
- 並列 task attribution の確保
- filesystem effect の全 API 網羅実装

## 結論

stdout 系はかなり event 化できる。`fmt.Print` / `Println` / `Printf`、`fmt.Fprint(os.Stdout, ...)`、direct `os.Stdout.Write` / `WriteString`、`io.Copy(os.Stdout, ...)` はすべて `minigo.WithOutput` に渡した writer に届いた。したがって zuru はその writer で chunk を `script.output` event に変換できる。ただし writer interface は byte stream だけなので、どの task が書いたかはここでは分からない。

stderr 系は半分だけ実現できる。minigo v0.1.0 の `os.Stderr` は real `*os.File` で、default では direct write も `fmt.Fprint(os.Stderr, ...)` も host process stderr に直通する。一方、`os` package の `Stderr` symbol を zuru 側 facade に差し替えると、direct write、`fmt.Fprint`、さらに `cmd.Stderr = os.Stderr` とした子 process output まで event writer に capture できた。facade は `APIType` により `%T` 上は `*os.File` に見せられた。

ただし builtin `print` / `println` はこの facade を通らない。minigo v0.1.0 の builtin 実装は script-visible `os.Stderr` binding ではなく host process の `os.Stderr` に直接書く。`os` package symbol を差し替えても intercept できず、process-wide な stderr capture なしには zuru 側で event 化できない。これは `WithOutput` の public documentation と矛盾するため、minigo issue [#1566](https://github.com/podhmo/minigo/issues/1566) として登録した。

direct `os/exec` は、default のままでは lifecycle event を作れない。default binding は real `*exec.Cmd` を返すため、zuru は command の開始/終了を観測できない。output も script が `cmd.Stdout` / `cmd.Stderr` を wiring した場合だけ見え、`cmd.Output` で capture された bytes は外部 output ではない。一方、`exec.Command` を host object factory に差し替えると、`Run` / `Output` / `Start` / `Wait` / `Dir` / `Env` / `Stdout` / `Stderr` の fixture では lifecycle event と Go らしい field mutation を両立できた。`CommandContext` は別 symbol なので、片方だけ差し替えると bypass される。proxy object も `APIType` で `%T` 上は `*exec.Cmd` に見せられた。

file mutation は「選んだ symbol は event 化できるが、漏れなくは保証できない」が結論である。`os.WriteFile` / `Mkdir` / `Create` / `Rename` / `Remove` を差し替え、`Create` が返す file facade の `WriteString` も観測できた。しかし minigo v0.1.0 には filesystem mutation の central hook はなく、patch していない `os.OpenFile` は実際に file を作りながら event を出さなかった。全 coverage には package-level mutator、file constructor、返された file の mutating method、link/temp file API などの exhaustive enumeration が必要で、zuru だけで「漏れない」ことは保証できない。

## 方法

実験コード: `experiments/output-interception-surface/`

再現条件:

- zuru branch: `devin/1797686601-output-interception-surface`
- minigo: `v0.1.0`
- Go: `go1.27.1 linux/amd64`
- 実行日: 2026-12-19

実行:

```sh
cd experiments/output-interception-surface
go run .
```

harness は assertion 付きで JSONL result を出す。script ごとに temporary module を作り、`minigo.WithOutput` には write ごとに event object を記録する writer を渡した。host process stderr は fixture 実行中だけ pipe に差し替え、minigo binding を bypass した output と zuru が capture した output を区別した。

主な fixture は次の通り。

- output baseline: builtin `print` / `println`、`fmt.Print*`、`fmt.Fprint`、`os.Stdout` / `os.Stderr` direct write、`io.Copy`
- stderr facade patch: `os.Stderr` symbol を custom facade に置換し、direct write / `fmt.Fprint` / child stderr / builtin `println` を比較
- exec baseline: default `exec.Command`、stdout/stderr wiring、`Output` capture、unwired command
- exec proxy: `exec.Command` / `exec.CommandContext` を observed command に置換し、`Run` / `Output` / `Start` / `Wait` / `Dir` / `Env` / stdio assignment を確認
- file mutation: baseline と、`os` package の selected mutator を置換した場合を比較

## 観測

harness は全 assertion を満たし exit code 0 だった。

| scenario | 観測 | 意味 |
| --- | --- | --- |
| baseline-output | engine output は `fmt-print` / `fmt-println` / `fmt-printf` / `fmt-fprint-stdout` / `stdout-writestring` / `stdout-write` / `stdout-io-copy` を含んだ。process stderr は `builtin-printbuiltin-println` / `fmt-fprint-stderr` / `stderr-writestring` を含んだ | stdout 系は `WithOutput` に集約できる。stderr 系と builtin print は default では漏れる |
| stderr-facade-patch | facade の stderr events に `fmt-fprint-stderr` / `stderr-writestring` / child process の `tool-err` が入った。process stderr には `builtin-after-facade` だけ残った。`%T` は `*os.File` だった | `os.Stderr` symbol replacement は有効。ただし builtin print は intercept できない |
| exec-baseline | `cmd.Stdout = os.Stdout` の child stdout は engine output、`cmd.Stderr = os.Stderr` の child stderr は process stderr に出た。`Output` の bytes は script 内の `captured:` log としてだけ見えた。unwired command output は外部に出なかった。command lifecycle event はなかった | default direct `os/exec` では byte の行き先は制御できても command lifecycle は観測できない |
| exec-proxy-core | `Run` / `Output` / `Start`+`Wait` / `CommandContext` の4 command について `cmd.start` / `cmd.end` を記録した。`Dir` / stdio assignment は動いた。proxy の `%T` は `*exec.Cmd` だった | factory replacement により direct `os/exec` も event 化できる。主要 surface は host object reflection で成立する |
| exec-proxy-env-assignment | script の `cmd.Env = []string{"FIXTURE_ENV=from-script"}` が host object field に反映され、child output は `env:from-script` だった | public field mutation は少なくとも `Env` でも機能する |
| exec-proxy-context-cancel | 事前 cancel 済みの `CommandContext` で `err != nil` になり、`cmd.start` / `cmd.end` が error status で記録された | context object は host context として proxy に引き渡せる。in-flight cancellation の挙動は未検証 |
| exec-commandcontext-unpatched | `Command` だけ patch した状態で `CommandContext` を使うと output は出たが observer event は0件だった | `Command` / `CommandContext` は両方差し替える必要がある |
| file-baseline | `WriteFile`+`Rename`、`Create`+`WriteString`、`OpenFile`+`WriteString` の結果 file はすべて実際にできたが event は0件だった | default file mutation は silent に実行される |
| file-proxy-selected-mutators | `writefile` / `mkdir` / `create` / `write` / `rename` / `remove` の event を記録し、file も実際に mutate された。patch していない `OpenFile` は `openfile.txt` を作ったが event はなかった。observed file の `%T` は `*os.File` だった | selected symbol replacement は機能するが、central hook がないので網羅性は人手の enumeration に依存する |

## 解釈

### stdout capture は zuru 側で実装できる

`fmt.Print*` は host-bound `fmt` が engine configured output に書く。direct `os.Stdout` は minigo の `EngineStdout` facade で、`Write` / `WriteString` / `ReadFrom` が engine output に forward される。fixture でも `io.Copy(os.Stdout, ...)` が capture された。

したがって zuru は `WithOutput` に JSONL emitter writer を渡せば stdout 系を `script.output` にできる。chunk は write 単位であり、行単位とは限らない。task attribution は writer に context が渡らないので付けられない。

### stderr facade は有効だが builtin print だけは zuru 側では解決できない

`os.Stderr` の package symbol replacement は fixture の範囲では広く効いた。direct write、`fmt.Fprint`、observed ではない real `*exec.Cmd` への `cmd.Stderr = os.Stderr` wiring でも、child stderr copy が facade writer に届いた。これは zuru が stderr を `script.output` / `cmd.stderr` へ集約する実装に使える。

一方、builtin `print` / `println` は minigo runtime が host `os.Stderr` へ直接書く。script-visible package binding ではないため、zuru が `os.Stderr` を差し替えても無関係である。process 全体の stderr を pipe に redirect すれば byte は拾えるが、これは process-global で、他の host output と混ざり、task attribution も付かず、parallel session と相性が悪い。zuru の通常実装には採用せず、upstream に engine-controlled stderr/print output を求めるほうがよい。

### direct `os/exec` は proxy 化できるが、surface を限定する必要がある

default `exec.Command` が real `*exec.Cmd` を返す以上、zuru は command の存在自体を観測できない。stdio wiring があっても byte の一部が見えるだけで、`cmd.start` / `cmd.end` は作れない。

experiment の host object proxy は次を確認した。

- `exec.Command` symbol replacement は機能する
- `Run` / `Output` / `Start` / `Wait` method call は機能する
- `Dir` / `Env` / `Stdout` / `Stderr` assignment は機能する
- `CommandContext` も同じ factory に差し替えられ、事前 cancel 済み context は command error に反映される
- `APIType` により `%T` 表示は `*exec.Cmd` にできる

一方でこれは complete な `exec.Cmd` emulation ではない。`Process` / `ProcessState` / `ExtraFiles` / `Cancel` / `WaitDelay` / `SysProcAttr` / stdin pipe / in-flight cancellation / process tree kill などは未検証である。zuru 初期版は主要 surface を明示し、未対応 member は silently fallback せず error にする必要がある。

### file mutation は selective observation までで、全量保証はできない

`runtime.Package.Globals.Set` で bound `os` package の selected symbol を置き換えると、実 mutation と effect event を両立できた。`Env.Set` は binding generation を進めるため、VM cache 面でも単なる hack ではなく session-local binding として機能する。file constructor を差し替えて custom file facade を返せば、`WriteString` のような method も観測できた。

しかし central hook がないため、網羅性は zuru の enumeration に依存する。fixture でも `OpenFile` を patch していないだけで silent mutation が残った。実際の対象は `OpenFile` / `CreateTemp` / `MkdirTemp` / hardlink/symlink API、`os.File.Write` / `WriteAt` / `Truncate` / `Chmod`、rename/remove 系など広い。さらに source interpretation された package が内部で使う mutation も同じ surface 経由で考える必要がある。

したがって zuru は「file mutation を漏れなく event 化する」とは言えない。初期 scope では、dry-run/trace mode で明示列挙した high-value mutator だけを observed coverage とし、coverage list を event/schema/document に出すのが現実的である。完全な保証が必要になった場合は minigo upstream に filesystem effect hook か facade layer が必要である。

### rejected alternatives

- **process stderr を一時 redirect して全部拾う**: builtin print は拾えるが process-global で、他の host output と混ざり、並列 session や task attribution と両立しない。
- **`exec.Command` だけを差し替える**: `exec.CommandContext` が bypass することが fixture で確認された。
- **bound package 全体を zuru 独自実装で shadow する**: missing member が source implementation に fall through しないため、`os` / `os/exec` の広い surface を最初から全部実装する必要がある。selected symbol replacement のほうが小さい。
- **file mutation の全量 capture を初期版の保証にする**: central hook がなく、enumeration 漏しで silent mutation が残る。signal が多すぎる問題もあるため、dry-run/trace mode の明示 coverage に限定する。

## 残っていること

- zuru 本体では stdout 系を `WithOutput` emitter、stderr 系を `os.Stderr` facade、direct `os/exec` を observed command factory に接続する。これは `TODO.md` の effect boundary に反映する。
- builtin `print` / `println` の capture は minigo issue [#1566](https://github.com/podhmo/minigo/issues/1566) の upstream 判断待ちとする。zuru 側では process-wide stderr capture を通常実装にしない。
- file mutation の coverage policy は未決定である。全量保証を諦めて high-value mutator の explicit coverage にするか、minigo upstream hook を先に作るかは open question に残す。
- `exec.Cmd` proxy の未対応 surface (`Process` / `ProcessState` / pipes / cancellation / platform-specific fields) は追加検証が必要である。
- parallel script output の attribution は writer API に task context がないため、別途 `task.Log` または upstream context-aware output hook が必要である。
