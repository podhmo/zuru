# TODO

## To Be Implemented

- [ ] **minigo filesystem effect hook / file facade に zuru を移行する** — [minigo#1570](https://github.com/podhmo/minigo/issues/1570) で upstream hook/facade が入ったら、returned handle method coverage を zuru facade duplicate なしに取得し、selected package-level patch の削除可否を検証する。raw fd / `SyscallConn` 経由は complete capture 対象にしない。証拠: [file handle effect boundary の比較](docs/sketch/ja/2026-12-20-file-handle-effect-boundary.md)。
- [ ] **E1 agent adapter を実装する** — measurement protocol に従って case prompt、workspace、oracle validation、provider reported token usage、context injection bytes、attempts を記録する generic adapter interface を作る。zuru-mcp-adoption と runtime contract の判断入力に使う。証拠: [agent measurement protocol](docs/sketch/ja/2026-12-22-agent-evaluation-protocol.md)、[open questions investigation](docs/sketch/ja/2026-12-22-open-questions-investigation.md)。

## Roadmap

- **runtime の Go toolchain dependency をなくす** — 現状は実行時に Go source/toolchain へ依存する case が残るため、user-facing contract にはしない。host-bound stdlib の coverage、source-only stdlib package、external module resolution の依存境界を整理し、bare binary でどこまで保証できるかを再検討する。短期 contract と配布形態は open question で決める。
- **同じ module 内の subdirectory delegation を in-process に寄せる** — static import を正式な委譲方法にできるかは E4 と open question の決着待ち。module をまたぐ場合や process isolation が必要な場合は recursive zuru subprocess を普通の command として残す。
- **dependency graph を product surface にする** — `task.Deps` / `task.SerialDeps` を graph 作成モードと実行モードに分け、`zuru graph` で actual args を含む依存構造と循環を得る案を検討する。E5 と open question の決着待ち。
- **`zuru mcp` を検討する** — task を tool、doc comment を説明文、引数を params schema に対応付ける。`--task-json` と event schema single source が前提になり、採用可否は E1 の効果測定後に決める。
- **task timeout を検討する** — long-running command/task の timeout surface と cancellation semantics を parallel dependency failure policy と一貫させる。
