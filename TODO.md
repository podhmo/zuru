# TODO

## To Be Implemented

- [x] **foundation を実装する** — `cmd/zuru`、`internal/events`、最小 runner、`task` stub package を作り、`list` / `run` / lifecycle event を成立させる。`run` は `GoCompatibleInit`、`list` は execution を伴わない parse にする。設計は [docs/ja/design.md](docs/ja/design.md) の §17 の stage 1。
- [-] **engine/session lifecycle を実装する** — per-run engine、run 内で共有する1つの session state、same-process dependency execution、cancelled engine/session non-reuse、将来 `NewSession` を使う場合の run-scoped binding rebind を runner に入れる。設計は [docs/ja/design.md](docs/ja/design.md) §11.1、検証は [engine/session lifecycle の検証](docs/sketch/ja/2026-12-19-engine-session-lifecycle.md)。
- [x] **load trace を実装する** — entry file set、declared imports、materialized source package、host/internal classification を `load.entry` / `load.package` event として出す。設計は [docs/ja/design.md](docs/ja/design.md) の §6.2、検証は [docs/sketch/ja/2026-12-19-load-trace.md](docs/sketch/ja/2026-12-19-load-trace.md) と [docs/sketch/ja/2026-12-19-init-mode.md](docs/sketch/ja/2026-12-19-init-mode.md)。
- [x] **effect boundary を実装する** — script output、`task.Sh` / `Run` / `Output`、`exec.Command` / `exec.CommandContext` の observed factory、embedded command controller を JSONL event に接続する。stdout は `WithOutput` emitter、stderr は `os.Stderr` facade で集約し、builtin `print` / `println` は upstream 解決まで保証外にする。設計は [docs/ja/design.md](docs/ja/design.md) の §10、検証は [docs/sketch/ja/2026-12-19-output-interception-surface.md](docs/sketch/ja/2026-12-19-output-interception-surface.md)。
- [ ] **builtin print/println capture の upstream 判断を追随する** — [minigo#1566](https://github.com/podhmo/minigo/issues/1566) で implementation / documentation のどちらを直すか確定したら、zuru の output contract と minigo dependency に反映する。zuru 側では process-wide stderr capture を通常実装にしない。
- [ ] **exec.Cmd proxy surface を追加検証する** — `Process` / `ProcessState` / stdin/stdout/stderr pipe、in-flight cancellation、`ExtraFiles`、platform-specific fields のうち初期版で扱う surface を fixture で確定する。現在の検証は [docs/sketch/ja/2026-12-19-output-interception-surface.md](docs/sketch/ja/2026-12-19-output-interception-surface.md)。
- [x] **dependency runtime を実装する** — `Deps` / `SerialDeps` / `F`、dedup、cycle 検出、dependency graph events を実装する。設計は [docs/ja/design.md](docs/ja/design.md) の §11。
- [x] **concurrent event の seq 順序を修正する** — emitter が lock 取得前に seq を採番していたため、dependency 並行実行で JSONL 上の seq が逆行しうる。seq 採番を write lock 内へ移す。
- [x] **dry-run を実装する** — os mutator と observed command の skipped effect を通常 run と同じ JSONL schema で出す。設計は [docs/ja/design.md](docs/ja/design.md) の §12。
- [-] **hardening を実装する** — structured error、module-less execution、version metadata、command record/replay、integration tests を整える。cancellation は別項目で landed。設計は [docs/ja/design.md](docs/ja/design.md) の §17。
- [x] **cancellation を実装する** — SIGINT/SIGTERM を run cancellation に変換し、observed command は zuru context と script context のどちらの cancel でも終了する。cancelled でも `cmd.end` / `task.end` / `run.end` を `cancelled` status で閉じる。
- [x] **command record/replay を実装する** — `--record-commands` は argv/dir/stdout/stderr/exit code を versioned JSONL fixture に書き、`--replay-commands` は argv+dir+occurrence で返す。fixture に無い command は `kind:"replay"` の strict error にする。parallel same-key ordering、stdin/env key、redaction policy は open question のまま。
- [x] **command fake/spy/trace の実現方式を検証する** — zuru の command execution layer に fake を埋め込み、record した trace で script の結合結果を replay できるか実験する。結果は `experiments/command-fake-trace/` と `docs/sketch/ja/` に残す。
- [x] **subdirectory task の呼び方を調査する** — minigo の file/package loading で何ができるかを整理し、subdirectory 側 task を呼ぶ方式の候補と弊害を比較する。結果は `experiments/` と `docs/sketch/ja/` に残す。
- [ ] **minigo-agent-guide skill の feedback を集める** — zuru 開発で guide skill を使いながら、不足や誤りを upstream への feedback として記録する。CLI と skill の導入は [PR #4](https://github.com/podhmo/zuru/pull/4) で済。
