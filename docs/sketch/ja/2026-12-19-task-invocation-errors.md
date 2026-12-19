# task args と error taxonomy の検証

created: 2026-12-19

## 目的

open questions `task-args-cli-shape` と `error-taxonomy-exit-codes` を検証し、CLI argument を typed Go function params にどう対応づけるか、および minigo/host/task failure を JSONL error object と exit status にどう写像するかを決める。

確認したいことは次の4つである。

- `RunFiles` / `Engine.Call` に渡す host value が script の parameter type にどう変換されるか
- positional / variadic / slice argument が実現できるか
- task が返した `error` と script panic / runtime trap / load error が host 側で区別できるか
- context cancellation が `context.Canceled` として観測できるか

非目標:

- zuru 本体の CLI parser implementation
- Go の全 type に対する conversion table
- `os.Exit` の exit code 伝播仕様
- gopls や shell completion の引数 UX

## 結論

typed task args は実現できる。ただし minigo は CLI string を `int` や `bool` に暗黙変換しない。zuru が Taskfile の static signature を読み、host 側で typed value を作ってから `RunFiles` / `Call` に渡す必要がある。host 側で `int64` / `bool` / `[]string` を作れば、script の `int` / `bool` / `[]string` parameter に届いた。variadic string parameter も trailing positional args で呼べた。

したがって args contract は次にする。

- positional args は declaration order に対応づける
- string 以外の scalar param では、positional string を static type に従って zuru が parse する
- `[]string` のような composite value と確実な typed invocation は canonical `--task-json` を使う
- `--task-json` は ordered `args` array に加えて、parameter name を key にする `params` object を許可する。両方の同時指定は usage error にする
- Go には default argument がないので、zuru も default value を発明しない。required param の省略は usage error にし、zero value を暗黙補完しない
- variadic string は positional tail に対応づける
- unknown named param、missing required param、duplicate param、type conversion failure は task execution ではなく CLI usage error にする

初期実装は従来通り string params から始めてよいが、これは最終 contract の部分集合である。typed conversion は別タスクとして実装する。

error taxonomy も区別可能である。load/parse error は通常の Go error、unsupported/undefined は `*runtime.Trap` の stable code、script panic は `*runtime.Panic`、task が return した error は engine error ではなく result value として返る。zuru はこの違いを JSONL error object に写像できる。

一方、cancellation は minigo v0.1.0 では `errors.Is(err, context.Canceled)` にならず、unexported な `vm.procExit` の `minigo: process exited` だった。このため zuru は error text や concrete typeで cancellation を判定せず、runner が持つ `ctx.Err()` と cancellation state を併用して `cancelled` に分類する必要がある。

## 方法

実験コード: `experiments/task-invocation-errors/`

再現条件:

- zuru branch: `devin/1797688838-open-questions-investigation`
- minigo: `v0.1.0`
- Go: `go1.27.1 linux/amd64`
- 実行日: 2026-12-19

実行:

```sh
cd experiments/task-invocation-errors
go run .
```

API inventory は `go doc github.com/podhmo/minigo`、`go doc github.com/podhmo/minigo.Engine`、`go doc github.com/podhmo/minigo/runtime` で確認した。

## 観測

harness は全 assertion を満たし exit code 0 だった。

| scenario | 観測 | 意味 |
| --- | --- | --- |
| `args-strings` | `Pair("left", "right")` が `left|right` を出力 | positional string はそのまま使える |
| `args-arity-too-few` / too many | `not enough arguments to Pair: 1 given, want 2` / `too many arguments to Pair: 3 given, want 2`。通常の `*errors.errorString` | arity は zuru が事前検証しない場合、stable type のない engine error になる |
| `args-int-from-cli-string` | `"1"` は `runtime trap: cannot use string as int` / `MG-RUNTIME`。`minigo.ValueOf(1)` は成功し `int 1` を出力 | CLI string の暗黙 conversion はない。zuru が typed host value を作る必要がある |
| `args-bool-from-cli-string` | `"true"` は `runtime trap: cannot use string as bool`。host bool は成功 | bool も同じく explicit parse が必要 |
| `args-string-slice-from-host` | `minigo.ValueOf([]string{"a","b"})` が成功し `slice 2 a` を出力 | canonical JSON array から slice param を作れる |
| `args-variadic-strings` | `Join("a","b")` が `a,b` を出力 | variadic string は trailing positional args と自然に対応する |
| `task-error-return` | engine は success。result value は `*runtime.GoValue` で、`runtime.ErrorOf` から `task failed intentionally` を回収 | task の error return と engine failure は別経路 |
| `script-panic` | `*runtime.Panic` | panic は trap と区別できる |
| `runtime-trap-unsupported-type-operation` | `*runtime.Trap` / `MG-UNSUPPORTED` (`unsupported types: *runtime.IfaceNil + string`) | unsupported type operation は stable trap code で分類できる |
| `runtime-trap-undefined` | `*runtime.Trap` / `MG-UNDEF` | undefined symbol も stable trap code で分類できる |
| `load-parse-error` | `*fmt.wrapError`、parser detail を保持。trap/panic ではない | parse error は load kind にできる |
| `load-index-duplicate-symbol` | `*errors.errorString`、redeclared detail を保持。trap/panic ではない | duplicate symbol も load/index error として task runtime と分ける |
| `cancellation-context` | `minigo: process exited`、concrete type は unexported `vm.procExit`、`errors.Is(context.Canceled)=false` | cancellation は minigo error chain だけでは判定できない |

補足として、`.(type)` outside type switch は `MG-RUNTIME` だった。minigo の trap taxonomy は「unsupported ならすべて MG-UNSUPPORTED」ではなく、compiler が individual trap に付けた code を読む必要がある。zuru は reason string から再分類せず、`StableCode()` をそのまま `trap_code` に写すのがよい。

## 解釈

### CLI args contract

minigo の runtime は Go assignability に近い境界を持ち、host string を int/bool に silently convert しない。これは望ましい。task runner が曖昧な文字列変換を隠すと、script bug を PATH error や runtime trap に押し込んでしまう。zuru は static task discovery で parameter type を既に読むので、invocation parse 時に型付き conversion error を usage error として返せる。

positional syntax は simple task に便利だが、composite value や nullable/optional の表現には向かない。canonical `--task-json` を typed invocation の中心にし、positional syntax は convenience layer にする。Go に default argument がない以上、named params は「順序を書かずに渡せる」機能であって、「省略できる」機能ではない。zero value を暗黙補完すると required input の忘れ物を成功に見せるため採用しない。

### error object への写像

次の分類で初期 contract を作れる。

| kind | 例 | exit |
| --- | --- | ---: |
| `usage` | unknown task arg、missing required arg、type conversion failure、CLI flag error | 2 |
| `load` | parse error、duplicate symbol、file resolution/index error | 1 |
| `trap` | `*runtime.Trap`。`trap_code` は `MG-RUNTIME` / `MG-UNDEF` / `MG-UNSUPPORTED` など | 1 |
| `panic` | unrecovered script panic | 1 |
| `task` | task が return した non-nil error | 1 |
| `dependency` | dependency graph cycle、dependency execution failure propagation | 1 |
| `command` | subprocess nonzero exit / start failure | 1 |
| `effect` | filesystem/environment effect failure | 1 |
| `replay` | unmatched command、fixture schema error、unconsumed fixture | 1 |
| `cancelled` | runner context cancellation、SIGINT/SIGTERM | 130 |
| `internal` | zuru bug / invariant violation | 3 |

exit status は broad category に留め、詳細は error object の `kind` に入れる。`message` は表示用であり、agent は `kind`、`trap_code`、lifecycle status を使って分岐する。cancellation だけは minigo error が `context.Canceled` を wrap しないため、zuru は `RunFiles` に渡した context と signal handler の状態を見て `cancelled` を決める。

### rejected alternatives

- **CLI string を int/bool へ minigo に任せる**: minigo は convert せず runtime trap になる。zuru が static type を見て usage error にする。
- **missing named param を zero value にする**: required input の忘れ物を成功に見せる。Go の default argument がない以上、zuru 独自 default を発明しない。
- **error をすべて文字列の `kind:"task"` にする**: parse error、runtime trap、panic、task return error、cancellation を agent が区別できない。
- **`errors.Is(err, context.Canceled)` に依存する**: minigo v0.1.0 では cancellation が context error を wrap しない。runner の cancellation state と併用する。

## 残っていること

- typed task args conversion と canonical `--task-json` schema を zuru 本体に実装する。`TODO.md` に追加する。
- error taxonomy と exit status table を `docs/ja/design.md` に反映する。
- cancellation classification では `ctx.Err()` / signal state を使う実装を foundation/hardening に含める。
- `os.Exit` の exit code 伝播は今回の範囲外なので、必要になった時点で別途検証する。
