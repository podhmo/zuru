# os.Exit propagation semantics の比較

created: 2026-12-20

## 目的

open question `os-exit-code-propagation` を検証し、Taskfile 内の `os.Exit` / minigo `ExitRequest` を zuru process exit code に伝播するか、task failure taxonomy に正規化するかを決める。あわせて `run.end`、error object、CLI exit status、dependency sibling への attribution を確認する。

非目標:

- `os.Exit` を推奨 API にすること
- interpreter process 内で `os.Exit` を task-local error に変えるような Go semantics の再定義
- minigo CLI 自体の exit contract 変更
- SIGINT/SIGTERM cancellation の詳細検証。subprocess tree cleanup は main の先行 prototype にあるが、`os.Exit` process termination とは分ける

## 結論

`os.Exit(code)` が要求した code は zuru process exit code に伝播しない。zuru process exit status は既存の broad category に固定し、script `os.Exit` は code 0 を含めて `kind:"exit"` の failure に正規化する。要求された code は error object の `requested_exit_code` に保持する。

細かい contract は次の通り。

- zuru CLI / `run.end.exit_code` は `os.Exit(7)` でも 1 である。7、2、130 などをそのまま返さない
- `os.Exit(0)` も成功にしない。task function が正常 return する前の interpreter process termination request なので failure とする
- minigo の process semantics は保持する。`os.Exit` は defer を実行せず、sibling script goroutine を終了させる
- dependency 内の causal `os.Exit` は `kind:"exit"` で attribution する。victim sibling は causal task にしない
- dependency 経由で run-level error になる場合、外側の kind は `dependency` を優先するが、error object には `requested_exit_code` を保持する
- composable な Taskfile では `os.Exit` を使わず、`nil` / error return を使う

## 方法

実験コード: `experiments/os-exit-propagation/`

再現条件:

- base branch: `devin/1797746147-dependency-failure-semantics`
- Go: `go1.27.1 linux/amd64`
- minigo: `v0.1.1-0.20261220011509-43c6e11afebc`
- 実行日: 2026-12-20

実行:

```sh
cd experiments/os-exit-propagation
go run .
```

fixture は direct `os.Exit(7)` / `os.Exit(0)`、explicit task sequence、parallel dependency、dependency argument 順逆転、package init 中の exit を実行する。harness は zuru binary の CLI exit code、`run.end`、task lifecycle、run-level error、script output marker、`requested_exit_code` を JSON で出す。

比較は2段階で行った。

1. base implementation。`os.Exit` を特別分類せず、nonzero `ExitRequest` は default `load` kind、exit 0 は success になる
2. observation wrapper implementation。zuru が `os.Exit` host binding を wrap して caller invocation と code を記録し、その後 original minigo implementation に delegate する。task/run error classification だけを zuru contract に正規化する

## 観測

### base implementation

| scenario | zuru exit | 観測 |
| --- | ---: | --- |
| direct `os.Exit(7)` | 1 | `defer` / `after` は出ず、error kind は `load`、message は `exit status 7` |
| direct `os.Exit(0)` | 0 | `defer` / `after` は出ないのに task/run は success |
| `First` が `os.Exit(0)`、次に `Second` | 0 | `Second` まで success。`First` の truncation は event から読めない |
| dependency の `os.Exit(7)` | 1 | causal task は `task:exit status 7`、sibling は `minigo: process exited` |
| dependency の `os.Exit(0)` | 1 | causal task は success に見え、run error は sibling の `process exited` に attribution された |
| init の `os.Exit(5)` | 1 | error kind は `load` |

base implementation の最大問題は `os.Exit(0)` である。nonzero exit を exact propagation するかどうか以前に、exit 0 が silent truncation になり、dependency 内では victim sibling が原因のように見えた。

### observation wrapper implementation

| scenario | zuru exit | causal attribution | その他 |
| --- | ---: | --- | --- |
| direct `os.Exit(7)` | 1 | `kind:"exit"`、`requested_exit_code:7` | `defer` / `after` は出ない |
| direct `os.Exit(0)` | 1 | `kind:"exit"`、`requested_exit_code:0` | success にはならない |
| `First` が `os.Exit(0)`、次に `Second` | 1 | `First` が `exit` | `Second` は実行しない |
| dependency の `os.Exit(7)` | 1 | causal dependency が `exit` | sibling は `minigo: process exited` の victim |
| dependency の `os.Exit(0)` | 1 | causal dependency が `exit` | argument 順を reverse にしても run error は `dep ExitDep` を指す |
| init の `os.Exit(5)` | 1 | `kind:"exit"`、`requested_exit_code:5` | load error とは区別できる |

controlled fixture では、exit 前に sibling が host command に入っていた場合、その subprocess の `cmd.end` は `ok` で閉じた。ただし process termination 後の script continuation (`slow-after-command`) は実行されない。また `os.Exit` が sibling task の開始前に発火し得るため、これは graceful drain の一般保証ではない。

## 解釈

### exact propagation は zuru の machine-readable contract と衝突する

zuru の process exit status は runner 自身の broad category である。script が任意 code を指定すると、少なくとも次の collision が起きる。

- `os.Exit(2)` が CLI usage error に見える
- `os.Exit(3)` が zuru internal error に見える
- `os.Exit(130)` が SIGINT cancellation に見える

agent は `run.end.exit_code` だけでは runner failure と task script の任意 code を区別できない。zuru は JSONL error object を正規 contract にしているため、詳細 code は `requested_exit_code` に置くほうが一貫している。

### `os.Exit(0)` を success にすると silent truncation になる

`os.Exit(0)` は code だけ見れば成功だが、task function が正常 return したことにはならない。実際には defer と後続式を skip し、dependency sibling の script goroutine も終わる。これを `task.end status:ok` / `run.end status:ok` にすると、event stream は実際より多くの作業が完了したように見せる。zuru の task completion は function return を意味するので、code 0 でも failure に正規化する。

### process semantics は変えず、classification だけ変える

zuru は `os.Stdout` / `os.Stderr` / `exec.Command` / selected file mutator を observability のため差し替えているが、Go semantics 自体を変えることを目的にはしない。`os.Exit` を task-local error に見せかけると、defer、sibling goroutine、process termination の意味を独自に変える必要がある。minigo は `os.Exit` を process exit として model しているので、zuru もその semantics を保持する。

その代わり、zuru は host binding を observation wrapper にして caller invocation と requested code を記録する。これにより minigo が code 0 の `ExitRequest` を error として返さなくても、causal task を `exit` として attribution できる。dependency の victim sibling が原因に見える問題も防げる。

### main prototype との比較

main の先行 prototype には graceful drain と subprocess tree cancellation は入っていたが、`os.Exit` の normalization はなく、base implementation と同じ問題が残っていた。つまり dependency failure を待つ機構があっても、`os.Exit(0)` の silent truncation と victim sibling attribution は解決しない。今回の wrapper は main の dependency drain を前提にしつつ、process termination request を観測して分類する追加 layer である。subprocess tree cancellation が利用可能になっても、script goroutine の termination semantics 自体は変わらないため、この観測は引き続き必要である。

### rejected alternatives

- **requested code を zuru process exit code に伝播する**: usage/internal/cancellation code と衝突し、`run.end.exit_code` の意味が input dependent になる。
- **`os.Exit(0)` を success にする**: defer/後続処理/sibling execution の truncation を success に見せる。
- **error kind を `task` にする**: error return と interpreter process termination は lifecycle 影響が違う。`exit` kind に分けて agent が分岐できるようにする。
- **`os.Exit` を task-local failure に再定義する**: Go/minigo の process semantics と衝突し、defer/sibling goroutine の意味を zuru 独自に変える。observability boundary の役割を超える。

## 残っていること

- agent guide、open question archive、design への反映はこの change に含める。
- `os.Exit` が sibling task 開始前に発火した場合は、その sibling command/task の開始自体を保証できない。これは graceful drain の例外として design に明記した。
- 将来的に task-local cancellation/error isolation を minigo upstream に設計する場合でも、`os.Exit` の Go semantics を変える必要はない。通常 failure の cancellation design とは分け、既存の fail-fast TODO で追う。
