# command fake/spy/trace の検証

created: 2026-12-19

## 目的

zuru の command execution layer に fake を埋め込み、実コマンド実行から spy/trace を生成し、その trace を使って script の結合結果を replay test できるか確認する。

確認したいことは次の3つである。

- `task.Output` 相当の intrinsic から command trace を記録できるか
- direct `os/exec` も observed command proxy で記録できるか
- replay 時に captured stdout によって script の分岐や文字列結合が再現できるか

非目標:

- zuru 本体の complete な `exec.Cmd` 互換 implementation
- env/stdin/cancel を含む final trace schema
- 並列実行の deterministic replay
- filesystem effect の replay

## 結論

基本方針は実現できそうである。experiment では次を確認した。

- embedded controller が `task.Output` の subprocess を record できる
- `exec.Command` を差し替えた observed command proxy が direct `os/exec` も record できる
- record した JSONL trace だけを使い、実行対象 binary を削除した後でも同じ script output を replay できる
- captured stdout に依存した文字列結合と branch が replay でも同じ結果になった
- replay input に無い command は strict failure にできる

一方で、fake/replay は単なる dry-run ではない。captured stdout は script の control flow に影響するため、trace fixture には stdout/stderr/exit code を保存する必要がある。通常の外部 output stream には出さないが、explicit な record mode / fixture には保存する、という分離が必要である。

## 方法

実験コード: `experiments/command-fake-trace/`

再現条件:

- zuru branch: `devin/1797677990-initial-design`
- minigo: `v0.1.0`
- Go: `go1.27.1 linux/amd64`
- 実行日: 2026-12-19

実行:

```sh
cd experiments/command-fake-trace
go run .
```

fixture の script は次の3つの command を実行する。

1. `task.Output("./fake-tool", "one")`
2. `task.Output("./fake-tool", "two")`
3. direct `exec.Command("./fake-tool", "direct")` + `cmd.Output` ではなく `cmd.Run` / `cmd.Stdout = os.Stdout`

script は 1つ目と2つ目の captured stdout を結合し、1つ目の値で分岐する。record 後に `fake-tool` を削除して replay し、実 binary なしで同じ output が得られることを確認した。

## 観測

| mode | result | commands | output |
| --- | --- | ---: | --- |
| record | success | 3 | `combined:one+two`, `branch:one`, `direct` |
| replay-after-deleting-executable | success | 3 | record と同一 |
| replay-unmatched-command | strict failure | 0 | `no recorded command for "./fake-tool one" dir "."` |

harness は全 assertion を満たし exit code 0 だった。

trace は command ごとに argv、dir、stdout、stderr、exit_code を持つ JSONL だった。replay 側は argv+dir を key にし、同じ key が複数回ある場合は occurrence 順に consume した。

## 解釈

### fake を command execution layer に埋め込める

`task.Output` のような helper intrinsic は host 側 controller を直接呼ぶため、record/replay を自然に埋め込める。direct `os/exec` も `exec.Command` binding を observed command factory に差し替えることで、少なくとも `Run` / `Output` / `CombinedOutput` と `Stdout` / `Stderr` field assignment の範囲では同じ controller に接続できた。

この結果は、fake を外部 wrapper script や PATH hack ではなく zuru 本体に実装する方針と一致する。外部 wrapper では direct `os/exec` を網羅しにくく、dry-run/trace の attribution も失われやすい。

### spy/trace は captured output を保存する必要がある

dry-run では command を実行しないので captured stdout を返せない。しかし replay test では、script が command output に依存する branch を通る必要がある。今回も `first == "one"` の分岐と `first + "+" + second` の結合を再現するために stdout が必要だった。

したがって data の扱いは次のように分けるべきである。

- 通常 run の external output: captured stdout は event 化しない
- explicit record mode / fixture: captured stdout/stderr/exit code を保存する
- replay mode: fixture から返す

### strict replay が必要

command error は script が ignore できる。しかし trace に無い command は command failure ではなく test infrastructure failure なので、script error return だけにすると見落とされる。experiment では unmatched command を host 側 fatal error として扱い、`Task` 実行を失敗させた。

zuru 本体でも unmatched command、fixture schema error、未 consume event の扱いは strict mode で明確に失敗させる必要がある。特に task test が agent によって実行される場合、「成功したふり」をしないことが重要である。

### 残る uncertainty

- 並列実行では command 順序が安定しない。argv+dir ごとの occurrence queue にすれば異種 command の順序には耐えられるが、同一 key の並行 command が異なる output を持つ場合は区別できない。stdin、env override、task span、または explicit fake key が必要になりそうである。
- 今回の proxy は `Run` / `Output` / `CombinedOutput` と主要 field のみ。`Start` / `Wait` / stdin pipe / process state までは検証していない。
- 実 trace schema では dir の正規化、env の扱い、secret redaction、fixture versioning が必要である。

### rejected alternatives

- **dry-run を replay に使う**: output に依存する branch を再現できない。
- **PATH 上の fake command を使う**: direct `os/exec` の観測・ attribution が弱く、zuru の JSONL event stream と分離される。
- **stdout を常に event 化する**: secret 漏洩面を増やす。通常 output と explicit fixture を分けるほうがよい。

## 残っていること

- zuru 本体の observed command design に record/replay mode を組み込む。`TODO.md` の effect boundary / hardening に関連する。
- trace fixture schema、unmatched/unconsumed event の strict failure、並列実行時の key 設計を詰める。
- `Start` / `Wait` / stdin / env を含む proxy surface を追加検証する。
