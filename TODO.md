# TODO

## To Be Implemented

- [ ] **examples と zuru-agent-guide を最小差分で更新する** — [drift baseline](docs/sketch/ja/2026-12-22-examples-agent-guide-drift.md) を ponytail 観点でレビューし、run record side effect、canonical help、Go toolchain prerequisite、failure inspection/retry scope、secret/retention の食い違いだけを `examples/` と `skills/zuru-agent-guide/` に反映する。examples は網羅 catalog ではなく learning goal から題材を選び、詳細説明は canonical surface へ委譲する。agent-guide は `zuru help` / `go doc` が canonical surface なので、追記だけでなく重複説明の削除・縮小も対象にする。元 issue: [#111](https://github.com/podhmo/zuru/issues/111)。
- [ ] **`zuru help --long` の literal `\n` を直す** — execution model section で `zuru help events ... as JSON\n  zuru list ...` が1行に表示される。canonical help は agent-guide の縮小先なので、改行を直してから重複説明を減らす。証拠: [long help text](cmd/zuru/main.go)。
- [ ] **`d-subprocess-stderr` case の hidden oracle ambiguity を直して再測定する** — prompt は `generated.txt` を生成することだけを要求するが、oracle は内容完全一致 `generated` を要求する。`generated ready` log は初期 Taskfile にある既存挙動だが、exact content は prompt から導けない。prompt に exact content/log 保持を明示するか、oracle を存在と既存 check 保持だけに緩め、修正後の case set revision で full matrix を再測定し、新旧 measurement を混ぜない。証拠: [E1 full matrix measurement](docs/sketch/ja/2026-12-22-e1-full-matrix.md)。
- [ ] **E1 adapter の retry observability を追加する** — transient 429/5xx、Retry-After wait、retry count を episode metrics または adapter diagnostics に残し、rate limit が measurement time/token に混入したかを rows から判定できるようにする。証拠: [E1 full matrix measurement](docs/sketch/ja/2026-12-22-e1-full-matrix.md)。
- [ ] **minigo filesystem effect hook / file facade に zuru を移行する** — [minigo#1570](https://github.com/podhmo/minigo/issues/1570) で upstream hook/facade が入ったら、returned handle method coverage を zuru facade duplicate なしに取得し、selected package-level patch の削除可否を検証する。raw fd / `SyscallConn` 経由は complete capture 対象にしない。証拠: [file handle effect boundary の比較](docs/sketch/ja/2026-12-20-file-handle-effect-boundary.md)。

## Roadmap

- **runtime の Go toolchain dependency をなくす** — 現状は実行時に Go source/toolchain へ依存する case が残るため、user-facing contract にはしない。host-bound stdlib の coverage、source-only stdlib package、external module resolution の依存境界を整理し、bare binary でどこまで保証できるかを再検討する。短期 contract と配布形態は open question で決める。
- **同じ module 内の subdirectory delegation を in-process に寄せる** — static import を正式な委譲方法にできるかは E4 と open question の決着待ち。module をまたぐ場合や process isolation が必要な場合は recursive zuru subprocess を普通の command として残す。
- **dependency graph を product surface にする** — `task.Deps` / `task.SerialDeps` を graph 作成モードと実行モードに分け、`zuru graph` で actual args を含む依存構造と循環を得る案を検討する。E5 と open question の決着待ち。
- **`zuru mcp` を検討する** — task を tool、doc comment を説明文、引数を params schema に対応付ける。`--task-json` と event schema single source が前提になり、採用可否は E1 の効果測定後に決める。
- **task timeout を検討する** — long-running command/task の timeout surface と cancellation semantics を parallel dependency failure policy と一貫させる。
