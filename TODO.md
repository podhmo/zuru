# TODO

## To Be Implemented

- [ ] **foundation を実装する** — `cmd/zuru`、`internal/events`、最小 runner、`task` stub package を作り、`list` / `run` / lifecycle event を成立させる。設計は [docs/ja/design.md](docs/ja/design.md) の §16 の stage 1。
- [ ] **effect boundary を実装する** — script output、`task.Sh` / `Run` / `Output`、direct `os/exec` interception を JSONL event に接続する。設計は [docs/ja/design.md](docs/ja/design.md) の §10。
- [ ] **dependency runtime を実装する** — `Deps` / `SerialDeps` / `F`、dedup、cycle 検出、dependency graph events を実装する。設計は [docs/ja/design.md](docs/ja/design.md) の §11。
- [ ] **dry-run を実装する** — os mutator と observed command の skipped effect を通常 run と同じ JSONL schema で出す。設計は [docs/ja/design.md](docs/ja/design.md) の §12。
- [ ] **hardening を実装する** — cancellation、structured error、module-less execution、version metadata、integration tests を整える。設計は [docs/ja/design.md](docs/ja/design.md) の §15。
