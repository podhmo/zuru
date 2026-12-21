# TODO

## To Be Implemented

- [ ] **minigo filesystem effect hook / file facade に zuru を移行する** — [minigo#1570](https://github.com/podhmo/minigo/issues/1570) で upstream hook/facade が入ったら、returned handle method coverage を zuru facade duplicate なしに取得し、selected package-level patch の削除可否を検証する。raw fd / `SyscallConn` 経由は complete capture 対象にしない。証拠: [file handle effect boundary の比較](docs/sketch/ja/2026-12-20-file-handle-effect-boundary.md)。
- [ ] **parallel dependency failure の opt-in fail-fast cancellation を検討する** — graceful drain は初期 default のままとし、subprocess tree cancellation を dependency failure policy に再利用できるかを検証する。script goroutine を task-local error attribution を保って止める minigo upstream API がない限り default にはしない。証拠: [parallel dependency failure semantics の比較](docs/sketch/ja/2026-12-20-dependency-failure-semantics.md)。
- [ ] **dry-run/replay semantics を canonical surface に明示する** — `task.Output` は dry-run で空文字を返し output-dependent branch が変わり得るが `go doc` になく、command replay が subprocess の filesystem side effect を再生しないことも help にない。writer API reference と CLI help の対応箇所へ追記する。証拠: [bare binary exploration run2](docs/sketch/ja/2026-12-20-bare-binary-exploration-run2.md)。
- [ ] **machine consumer向け event envelope/schema の導線を追加する** — attribution は top-level `task` / `span_id`、terminal event は `run.end`、schema versionは `v` にあるが、help は JSONL であることしか示さない。`zuru help events` 相当または発見可能な online schema reference を用意し、consumer が design.md を事前に知っている前提を外す。証拠: [bare binary exploration run2](docs/sketch/ja/2026-12-20-bare-binary-exploration-run2.md)。

## Roadmap

- **runtime の Go toolchain dependency をなくす** — 現状は実行時に Go source/toolchain へ依存する case が残るため、user-facing contract にはしない。host-bound stdlib の coverage、source-only stdlib package、external module resolution の依存境界を整理し、bare binary でどこまで保証できるかを再検討する。
