# Open questions

## Open questions

- [ ] **in-process-namespace-api**: subdirectory task を root task から in-process で呼ぶ API が必要か。recursive zuru subprocess、engine-per-directory namespace、same-module package import のどこまでを zuru の正式な composition model にするか。dependency dedup、event span、cancellation、module boundary を決めてから判断する。証拠: [subdirectory task の呼び方](../sketch/ja/2026-12-19-subdirectory-tasks.md)。
- [ ] **parallel-command-replay-key**: 並列 command の fake replay key をどう決めるか。argv+dir+occurrence、stdin/env を含む key、explicit fake label のどれが必要か。証拠: [command fake/spy/trace の検証](../sketch/ja/2026-12-19-command-fake-trace.md)。
- [ ] **command-trace-secret-policy**: record fixture に captured stdout/stderr を保存するときの redaction / retention policy。通常 output には出さないが、fixture には control flow 再現のため output が必要。証拠: [command fake/spy/trace の検証](../sketch/ja/2026-12-19-command-fake-trace.md)。
- [ ] **load-trace-host-classification**: host-bound import の materialization、host-internal source load (`io/fs` など) の分類、lazy import の trigger task attribution、必要になった場合の init event を、minigo public API だけで正確に扱えるか。heuristic/run-level event で足りるか、minigo upstream に logical load/init tracing hook が必要か。証拠: [load trace の検証](../sketch/ja/2026-12-19-load-trace.md)、[minigo InitMode の検証](../sketch/ja/2026-12-19-init-mode.md)。`WithInitMode` は制御 option であり tracing hook ではない。
