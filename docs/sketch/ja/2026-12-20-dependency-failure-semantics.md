# parallel dependency failure semantics の比較

created: 2026-12-20

## 目的

open question `dependency-failure-sibling-semantics` を検証し、parallel dependency の1つが失敗したとき、sibling task を cancel するか完了を待つかを決める。あわせて、現状で発生している missing lifecycle event と orphan subprocess がどの実装方針で防げるかを比較する。

非目標:

- SIGINT/SIGTERM の shell grandchild への即時伝播修正
- timeout API、retry、conditional execution の設計
- dependency cycle error message の改善
- minigo upstream API の実装

## 結論

初期 default contract は **graceful drain** にする。`task.Deps` は dependency をすべて start した後、1つが失敗しても既に開始した sibling dependency を cancel せず完了まで待つ。drain 後に dependency error を caller に返す。

細かい意味は次の通り。

- sibling task と subprocess は自然終了する。成功した sibling は `task.end status:ok` / `cmd.end status:ok` を出す
- run 全体は最初の dependency failure により error / exit 1 になる
- 複数 failure があっても error 選択は dependency argument 順にする。completion race で error が変わらないようにする
- sibling が終わらなければ run も終わらない。これは fail-fast より遅いが、event stream と process ownership を嘘なく閉じられる
- fail-fast cancellation は初期 default にしない。将来 opt-in policy として検討する場合は、minigo 側に task-local error attribution を壊さない cancellation API が必要である。zuru 側の subprocess tree cancellation は signal handling では利用できるが、dependency failure policy へ安全に組み込むには attribution を保つ interruption boundary が必要である

## 方法

実験コード: `experiments/dependency-failure-semantics/`

再現条件:

- base commit: `d14a2cf`、stack 上の比較は `devin/1797745868-run-end-task-count`
- Go: `go1.27.1 linux/amd64`
- minigo: `v0.1.1-0.20261220011509-43c6e11afebc`
- 実行日: 2026-12-20

実行:

```sh
cd experiments/dependency-failure-semantics
go run .
```

fixture は `FailFast`（`sleep 0.2; exit 7`）と `SlowDep`（4秒級 sleep）を `task.Deps(FailFast, SlowDep)` で並列実行する。shell 経由 sleep と direct `sleep` の両方を見る。harness は zuru の exit code、duration、`task.start/end`、`cmd.end`、run end、zuru 終了後の matching process を JSON で出す。

比較は3段階で行った。

1. base implementation
2. dependency error を process fatal error にせず、全 dependency を await する graceful drain prototype
3. dependency errorで minigo process を kill し、あわせて zuru command context cancellation と Unix process group kill を試した fail-fast prototype

最終 implementation には graceful drain prototype だけを採用した。fail-fast prototype は比較のための throwaway であり、そのまま product implementation にしていない。

## 観測

### base implementation

`task.Deps(FailFast, SlowDep)` の順では、どちらの scenario も約12msで exit 1 になった。`SlowDep` の `task.end` がなく、`cmd.end` もなく、sleep 系 process は zuru 終了後に PPID 1 へ移っていた。

| scenario | duration | SlowDep task.end | cmd.end | zuru終了後 process |
| --- | ---: | --- | --- | --- |
| shell sleep | 約12ms | missing | missing | `sh -c sleep 4.137...` と `sleep 4.137` が残る |
| direct sleep | 約12ms | missing | missing | `sleep 4.239` が残る |

依存が `task.Deps(SlowDep, FailFast)` の順だと、最初に `SlowDep` を await するため偶然4秒待って lifecycle が閉じた。つまり base implementation は明示的な semantics ではなく、dependency argument の await 順によって挙動が変わっていた。

### graceful drain prototype / 採用 implementation

dependency error を runtime task の fatal error として返さず `depState` に保持し、全 dependency を await した。

| scenario | duration | FailFast | SlowDep | cmd.end | zuru終了後 process |
| --- | ---: | --- | --- | --- | --- |
| shell sleep | 約4152ms | task error / cmd error | task ok / cmd ok | 2件とも closed | なし |
| direct sleep | 約4254ms | task error / cmd error | task ok / cmd ok | 2件とも closed | なし |

run 全体は error / exit 1、run-level error kind は `dependency` だった。つまり failure propagation を失わずに、sibling lifecycle と subprocess ownership を閉じられた。

### fail-fast prototype

dependency error を従来通り runtime task error として返し、全 dependency を await し、zuru command context cancellation を追加した。Unix process group kill を入れない段階では、direct sleep は約217msで閉じたが、shell sleep は grandchild が pipe を保持して約4.15秒待った。Unix process group kill を足すと shell/direct とも約216msで閉じ、zuru終了後 process も残らなかった。

しかし error attribution が壊れた。`SlowDep` の `task.end` error message が、自分の cancelled command ではなく `FailFast` の `sleep 0.2; exit 7` error になった。minigo では dependency error を runtime task から返すと process fatal error になり、他の task が error value ではなく nil error boundary を通る場合に fatal error へ上書きされる。zuru 側だけでは「sibling を確実に cancel しつつ、各 task の local error/result attribution を保つ」実装ができなかった。

## 解釈

### graceful drain は現在の技術制約下で一貫した contract にできる

parallel dependency failure の中心問題は、速さではなく ownership である。zuru が start した task/subprocess の lifecycle event を出さずに exit し、process を orphan にするのは agent-first runner として最悪の挙動である。graceful drain は遅い代わりに、event stream と実 process の両方を確実に閉じられる。

また task script は trusted code であり、file write や network access を伴う。failure 後に sibling を kill しても partial write は rollback できず、かえって半端な artifact を残し得る。完了まで待つほうが保守的で説明可能である。この方向は design.md に既に書かれていた conservative policy — 既に開始した dependency は wait する — とも一致する。

### fail-fast は「できる」ではなく「正しくできるか」が問題だった

process group kill と command cancellation を足せば、見た目の速度と orphan 防止は実現できた。しかし minigo process fatal error が sibling task の error attribution を上書きするため、observability contract を壊す。速度のために wrong error attribution を受け入れるのは zuru の中心価値に反する。

正しい fail-fast には少なくとも次が必要である。

- minigo 側で process/task cancellation を fatal error propagation と分離する API
- cancellation された sibling task の local outcome を `cancelled` として attribution できる仕組み
- zuru 側で shell grandchild を含む subprocess tree cancellation（signal handling では main に実装済み。dependency fail-fast policy に再利用できるかは別検証）

これは zuru 側 workaround ではなく upstream design を伴う。初期 default をこれに依存させない。

### main prototype との比較

main の先行 prototype は graceful drain 自体をほぼ同じ shape で実装済みで、さらに signal cancellation 時の subprocess tree termination も入っていた。検証結果はその方向と一致する。一方、prototype は複数 failure の error 選択を明示する regression test を持たず、design 上も argument order までは曖昧だった。こちらでは graceful drain を仕様として固定し、error 選択を dependency argument 順にすることを test と design に残す。fail-fast に必要だった subprocess tree kill は main で部分的に利用可能になったが、script goroutine を task-local attribution を保って止める upstream API はまだない。

### rejected alternatives

- **base implementation のままにする**: fail-first ordering で lifecycle event が欠け、process が orphan になる。
- **await 順を変えるだけ**: slow-first では偶然閉じるが、fail-first では同じ問題が残る。semantics にならない。
- **fail-fast cancellation を default にする**: subprocess tree cancellation に加えて minigo upstream の cancellation/error attribution design が必要。現時点で正しく実装できない。
- **failure 後に新しい dependency を start しない**: 現在の `Deps` は intrinsic に入る前に全部を spawn する。中途半端に start 済み subset だけを対象にすると、呼び出し側から見えない scheduling race が増える。

## 残っていること

- graceful drain 本体は main prototype にもあるため、この change では error 選択の regression test、比較実験、design 明文化を残す。
- fail-fast cancellation を opt-in にする場合は、minigo upstream の cancellation API design を別途検証する。この gap は `TODO.md` に残す。
