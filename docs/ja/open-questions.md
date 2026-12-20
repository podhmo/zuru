# Open questions

未解決の論点だけをここに残す。解決済み entry は [open-questions-archive.md](open-questions-archive.md) に移し、永続的な設計判断だけを [decisions.md](decisions.md) に記録する。現在の要求仕様は [design.md](design.md) に反映する。

## Open questions

- [ ] **nested-zuru-event-forwarding**: recursive zuru subprocess の child JSONL event を parent event stream に correlation する必要があるか。必要なら parent/child `run_id` / `span_id`、failure propagation、schema versioning を additive change として設計する。証拠: [composition model と cache policy の整理](../sketch/ja/2026-12-19-composition-cache-policy.md)。
- [ ] **lazy-load-init-attribution**: lazy import の trigger task attribution、parallel load cost attribution、package init duration/failure event は debugging 精度を上げる改善候補だが、現在の zuru contract は run-level load trace で足りており foundation blocker ではない。実害が具体化した場合に、minigo upstream の logical lifecycle event、context propagation、resolver metadata のどの shape がよいかを決める。upstream feedback は [minigo#1569](https://github.com/podhmo/minigo/issues/1569)。証拠: [logical load trace の host/user/internal 分類の検証](../sketch/ja/2026-12-19-load-classification.md)、[minigo observability issue triage の再確認](../sketch/ja/2026-12-20-minigo-observability-issue-triage.md)。
- [ ] **file-handle-effect-coverage**: `os.File` returned handle の `WriteString` / `WriteAt` / `Sync` などや file descriptor 経由 mutation は、trusted dry-run の精度を上げるうえで重要である。ただし complete coverage は upstream の責務範囲を大きく広げるため、現行 selected coverage を foundation blocker にはしない。zuru facade、minigo upstream hook、complete object facade のどこに実装するかを決める。upstream feedback は [minigo#1570](https://github.com/podhmo/minigo/issues/1570)。証拠: [file effect coverage policy の検証](../sketch/ja/2026-12-19-file-effect-coverage.md)、[minigo observability issue triage の再確認](../sketch/ja/2026-12-20-minigo-observability-issue-triage.md)。
