# in-process delegation boundary の検証

## 目的

E4 として、static import による in-process delegation の前提を確認する。

- non-main package の Taskfile を zuru が直接実行できるか
- minigo の virtual cwd を task 単位の lifetime で使えるか

非目標:

- in-process delegation API を実装すること
- zuru の cwd semantics を変更すること
- parallel task racing の網羅的な stress test

## 結論

non-main package の Taskfileは、zuru の explicit file-list execution で直接実行できた。`package worker` にした `Taskfile.go` でも `zuru run -f worker/Taskfile.go Build` は exit code 0 で、`Build` の `task.end` は `status:"ok"` だった。

一方、minigo の virtual cwd は task 単位の lifetime を持たない。script が `os.Chdir("worker")` で virtual cwd を変更すると、その後の同じ session の invocation でも cwd は worker のままだった。`Engine.NewSession()` も親の現在の cwd を copy するため、worker cwd が残った。したがって zuru が same session / shared package state / dependency dedup を保つ現在の execution model では、task ごとの automatic virtual cwd は現行 minigo API だけでは実現できない。

不確実性: 今回確認したのは sequential invocation の persistence と session fork の挙動である。parallel race そのものは再現していないが、cwd が session 共有 state として残る以上、parallel task ごとの独立 cwd にはならない。

## 方法

実験コード: `experiments/inprocess-delegation-boundary/`

再現条件:

- Go: `go1.27.1 linux/amd64`
- minigo: `v0.1.1-0.20261221170302-e79747287de2`
- zuru: このブランチから build した binary
- 実行日: 2026-12-22

実行:

```sh
go build -o /tmp/zuru-current ./cmd/zuru
(cd experiments/inprocess-delegation-boundary && go run . /tmp/zuru-current)
```

harness は2系統ある。

1. zuru direct execution: 一時 directory に `package worker` の `Taskfile.go` を作り、`zuru run -f <file> Build` を実行する
2. minigo embedding: `WithWorkingDir(root)` を持つ engine で、`Getwd`、`ChdirAndGetwd("worker")`、再度 `Getwd`、さらに `NewSession()` 後の `Getwd` を順に呼ぶ

## 観測

実験 program の出力:

```json
{
  "direct_non_main_exit_code": 0,
  "direct_non_main_task_succeeded": true,
  "virtual_cwd_initial_is_root": true,
  "virtual_cwd_changed_to_worker": true,
  "virtual_cwd_persists_after_call": true,
  "new_session_cwd_resets_to_root": false
}
```

minigo API 側でも `WithWorkingDir` は engine construction option、`Engine.WorkingDir` は現在値の getter である。`NewSession` は package state isolate のための API であり、cwd を construction 時の値へ巻き戻す API ではない。

## 解釈

non-main package の direct execution は、少なくとも zuru の named file-list execution では成立する。これは subdirectory worker package を `package main` にしなくても単体実行できることを意味する。ただし explicit file-list execution は Go の importable package execution と同じ contract ではなく、build tag 無視や file-set 指定の semantics を含む。

virtual cwd については、minigo は host process を汚染しない engine 単位の virtual cwd を持つが、task invocation 単位の scope ではない。`os.Chdir` は engine/session が共有する cwd state を動かし、呼び出し終了で自動 restore されない。`NewSession` も親の cwd を copy するため、session fork を task boundary の cleanup に使えない。zuru は dependency dedup と package state を同じ session で共有する設計なので、task ごとに新しい engine/session を使う回避策は dependency model を壊す。

したがって、in-process delegation で worker package の task を worker directory の cwd で実行したい場合は、少なくとも次のどれかが必要である。

- minigo upstream に task/call scoped な virtual cwd API または cwd snapshot/restore API を作る
- zuru 側で task origin directory を intrinsic が理解し、command/file effect の path resolution だけを task 単位で切り替える
- API 側で relative path anchor を明示させ、cwd 切り替え自体を要求しない

parallel execution では shared cwd の save/restore を host が行っても race を避けられないため、sequential な workaround を採るべきではない。

## 残っていること

- open question `static-subdirectory-task-delegation` は未決のまま残す。今回の結果で、non-main direct execution は可能だが、task 単位 virtual cwd は現行 minigo API の範囲外であることが分かった。
- in-process delegation を採る場合は、upstream scoped cwd API、zuru intrinsic の origin-aware path resolution、explicit anchor API のどれを正式 surface にするかを決める必要がある。
- 決定前なので implementation TODO は追加しない。E4 の検証 task はこの report と experiment で完了とする。
