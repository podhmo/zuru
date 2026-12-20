# TODO

## To Be Implemented

- [ ] **builtin print/println capture の upstream 判断を追随する** — [minigo#1566](https://github.com/podhmo/minigo/issues/1566) で implementation / documentation のどちらを直すか確定したら、zuru の output contract と minigo dependency に反映する。zuru 側では process-wide stderr capture を通常実装にしない。分類根拠は [minigo observability issue triage の再確認](docs/sketch/ja/2026-12-20-minigo-observability-issue-triage.md)。
- [ ] **output attribution API の upstream 判断を追随する** — [minigo#1568](https://github.com/podhmo/minigo/issues/1568) は embedder-side workaround がなく、zuru の parallel output observability では重要度が高い。upstream API が入ったら `script.output` に task/span attribution を載せ、interim の `task.Log` 専用 contract を見直す。
- [ ] **filesystem effect interception API の upstream 判断を追随する** — [minigo#1570](https://github.com/podhmo/minigo/issues/1570) は trusted dry-run の精度に関係するが、complete coverage は大きい upstream design scope なので即時前提にはしない。upstream hook または file facade が入ったら selected package-level coverage の limitation を縮小する。
