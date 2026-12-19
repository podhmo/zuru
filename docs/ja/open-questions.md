# Open questions

## Open questions

- [ ] **in-process-namespace-api**: subdirectory task を root task から in-process で呼ぶ API が必要か。recursive zuru subprocess、engine-per-directory namespace、same-module package import のどこまでを zuru の正式な composition model にするか。dependency dedup、event span、cancellation、module boundary を決めてから判断する。証拠: [subdirectory task の呼び方](../sketch/ja/2026-12-19-subdirectory-tasks.md)。
- [ ] **parallel-command-replay-key**: 並列 command の fake replay key をどう決めるか。argv+dir+occurrence、stdin/env を含む key、explicit fake label のどれが必要か。証拠: [command fake/spy/trace の検証](../sketch/ja/2026-12-19-command-fake-trace.md)。
- [ ] **command-trace-secret-policy**: record fixture に captured stdout/stderr を保存するときの redaction / retention policy。通常 output には出さないが、fixture には control flow 再現のため output が必要。証拠: [command fake/spy/trace の検証](../sketch/ja/2026-12-19-command-fake-trace.md)。
- [ ] **load-trace-host-classification**: host-bound import の materialization、host-internal source load (`io/fs` など) の分類、lazy import の trigger task attribution、必要になった場合の init event を、minigo public API だけで正確に扱えるか。heuristic/run-level event で足りるか、minigo upstream に logical load/init tracing hook が必要か。証拠: [load trace の検証](../sketch/ja/2026-12-19-load-trace.md)、[minigo InitMode の検証](../sketch/ja/2026-12-19-init-mode.md)。`WithInitMode` は制御 option であり tracing hook ではない。
- [ ] **engine-session-lifecycle**: parallel task execution、repeated runs、cancellation を one engine / one session / per-run engine のどれで支えるか。minigo の package state、init cache、asset cache、owner session、cancellation scope が競合しないかを実験する。
- [ ] **task-args-cli-shape**: CLI args を typed Go function params にどう対応づけるか。positional args、named params、default values、slices、bool、error message、unknown argument の扱いを決める。minigo の host/script conversion 限界を含めて検証する。
- [ ] **output-interception-surface**: `print` / `fmt` / `os.Stdout` / `os.Stderr` / direct `os/exec` / file mutation をどこまで漏れなく event 化できるか。minigo host binding facade と zuru proxy の境界を fixture ベースで検証する。
- [ ] **error-taxonomy-exit-codes**: script parse error、compile/runtime trap、task error、command failure、cancellation、replay mismatch、zuru internal error を JSONL error object と exit status にどう写像するか。agent が retry 可否と失敗箇所を判断できる contract が必要。
- [ ] **taskfile-go-tooling**: `//go:build task`、module layout、editor/gopls、`go test`、import resolution の UX を確認する。Taskfile が普通の Go source として快適に扱えない場合、file naming や package layout を再検討する。
- [ ] **cache-invalidation-policy**: up-to-date 判定や output cache を zuru の core value に入れるか、後続機能に留めるか。入れる場合、input declaration、content hash、env/cwd dependency、fake replay との整合を設計する。
