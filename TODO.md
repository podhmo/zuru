# TODO

## To Be Implemented

- [x] **minigo main の slice backing API 変更に追随する** — compact byte-slice backing により `runtime.Slice` の element representation が exported field ではなくなり、zuru が upstream main と compile できない。`runtime.NewSlice` / `Elem` / `Bytes` の public API へ移行し、dependency を upstream main pseudo-version に更新する。
- [ ] **minigo filesystem effect hook / file facade に zuru を移行する** — [minigo#1570](https://github.com/podhmo/minigo/issues/1570) で upstream hook/facade が入ったら、returned handle method coverage を zuru facade duplicate なしに取得し、selected package-level patch の削除可否を検証する。raw fd / `SyscallConn` 経由は complete capture 対象にしない。証拠: [file handle effect boundary の比較](docs/sketch/ja/2026-12-20-file-handle-effect-boundary.md)。
- [ ] **parallel dependency failure の opt-in fail-fast cancellation を検討する** — graceful drain は初期 default のままとし、subprocess tree cancellation を dependency failure policy に再利用できるかを検証する。script goroutine を task-local error attribution を保って止める minigo upstream API がない限り default にはしない。証拠: [parallel dependency failure semantics の比較](docs/sketch/ja/2026-12-20-dependency-failure-semantics.md)。
- [x] **dry-run/replay semantics を canonical surface に明示する** — `task.Output` は dry-run で空文字を返し output-dependent branch が変わり得るが `go doc` になく、command replay が subprocess の filesystem side effect を再生しないことも help にない。writer API reference と CLI help の対応箇所へ追記する。証拠: [bare binary exploration run2](docs/sketch/ja/2026-12-20-bare-binary-exploration-run2.md)。
- [ ] **machine consumer向け event schema の single source を作る** — Go の event/task parameter 型から JSON Schema を生成し、`zuru help events`、schema validation test、ドキュメントを同じ情報源から作る。`task.info.params` も JSON Schema で出し、consumer が design.md を事前に知っている前提を外す。証拠: [bare binary exploration run2](docs/sketch/ja/2026-12-20-bare-binary-exploration-run2.md)、[roadmap issue #69](https://github.com/podhmo/zuru/issues/69)。
- [x] **run store と問い合わせ surface を作る** — stdout output format を保存済み run record の projection として整理し、失敗時だけの diagnostic log mirror の特例をなくす。証拠: [roadmap issue #69](https://github.com/podhmo/zuru/issues/69)。
  - [x] **run record を保存する** — 毎回の run を `.zuru/runs/<run_id>.jsonl` に全量保存する。
  - [x] **`zuru show` を追加する** — `zuru show [run_id|last] [--task X] [--failed]` で失敗 span と関連出力だけを取り出せるようにする。
  - [x] **`run.end` に failure digest を追加する** — 失敗した task/command の `span_id` と stderr 末尾数行を入れる。
  - [x] **output format を projection として整理する** — jsonl / text / quiet の違いを記録内容ではなく見せ方の違いに揃える。
- [x] **失敗分だけを再実行する** — `zuru run --rerun-failed last` を追加し、event に出ている dedup key と `task.F` の bound args から invocation を復元できるかを検証しながら実装する。証拠: [roadmap issue #69](https://github.com/podhmo/zuru/issues/69)。
- [ ] **zuru 自体を dogfooding する** — リポジトリ直下に Taskfile.go を置き、テスト、experiments、examples 検証、release を zuru 自身で回せるようにする。証拠: [roadmap issue #69](https://github.com/podhmo/zuru/issues/69)。
- [ ] **roadmap evaluation experiments を用意する** — run store、MCP、runtime distribution、graph surface の判断を手作業ではなく繰り返せる計測にする。証拠: [roadmap issue #69](https://github.com/podhmo/zuru/issues/69)。
  - [ ] **E1: agent evaluation set を作る** — 既存の A–I 課題 matrix をエージェントに解かせ、成功率、消費トークン、成功までの試行回数を測る。
  - [ ] **E2: embedded stdlib を見積もる** — 実際に使われる source-only stdlib package の集合と埋め込み時のバイナリサイズを測る。
  - [ ] **E3: run 出力量を計測する** — 代表的な run について全量 JSONL、要約、`show --failed` のバイト数とトークン数を比較する。
  - [ ] **E4: in-process delegation の前提を検証する** — minigo で task 単位の virtual cwd が実現できるか、non-main package の Taskfile を直接実行できるかを確認する。
  - [ ] **E5: graph 作成モードの成立度を測る** — `examples/` の Taskfile で「依存は先頭で宣言」規約がどれだけ自然に満たされるか、graph 作成モードで見落とす依存を確認する。
- [ ] **repository maintenance を roadmap scale に合わせる** — 機能追加前に test、experiment、upstream compatibility、design document の管理コストを下げる。証拠: [roadmap issue #69](https://github.com/podhmo/zuru/issues/69)。
  - [ ] **`cmd/zuru/main_test.go` を分割する** — 約3300行の test を領域ごとの contract test に分け、event schema validation と組み合わせる。
  - [ ] **`experiments/` に lifecycle を設ける** — active / promoted / archived を決め、archived になったものは sketch へのリンクだけ残して削除する。
  - [x] **minigo main への nightly compatibility test を用意する** — upstream の破壊的変更を早く検知する。
  - [x] **`design.md` の仕様と時点状態を分離する** — 仕様の中身（契約）を残し、interim 実装や upstream 待ちの状態は decisions.md または TODO.md へ移す。

## Roadmap

- **runtime の Go toolchain dependency をなくす** — 現状は実行時に Go source/toolchain へ依存する case が残るため、user-facing contract にはしない。host-bound stdlib の coverage、source-only stdlib package、external module resolution の依存境界を整理し、bare binary でどこまで保証できるかを再検討する。短期 contract と配布形態は open question で決める。
- **同じ module 内の subdirectory delegation を in-process に寄せる** — static import を正式な委譲方法にできるかは E4 と open question の決着待ち。module をまたぐ場合や process isolation が必要な場合は recursive zuru subprocess を普通の command として残す。
- **dependency graph を product surface にする** — `task.Deps` / `task.SerialDeps` を graph 作成モードと実行モードに分け、`zuru graph` で actual args を含む依存構造と循環を得る案を検討する。E5 と open question の決着待ち。
- **`zuru mcp` を検討する** — task を tool、doc comment を説明文、引数を params schema に対応付ける。`--task-json` と event schema single source が前提になり、採用可否は E1 の効果測定後に決める。
- **task timeout を検討する** — long-running command/task の timeout surface と cancellation semantics を parallel dependency failure policy と一貫させる。
