# TODO

## To Be Implemented

- [ ] **builtin print/println capture の upstream 判断を追随する** — [minigo#1566](https://github.com/podhmo/minigo/issues/1566) で implementation / documentation のどちらを直すか確定したら、zuru の output contract と minigo dependency に反映する。zuru 側では process-wide stderr capture を通常実装にしない。分類根拠は [minigo observability issue triage の再確認](docs/sketch/ja/2026-12-20-minigo-observability-issue-triage.md)。
- [ ] **engine-controlled stderr API の upstream 判断を追随する** — [minigo#1567](https://github.com/podhmo/minigo/issues/1567) に stderr JSONL capture の zuru use case を説明した。upstream API が入ったら interim facade を置き換え、入らない場合は facade limitation を明示する。
- [ ] **output attribution API の upstream 判断を追随する** — [minigo#1568](https://github.com/podhmo/minigo/issues/1568) に parallel ordinary output attribution の zuru use case を説明した。upstream API が入ったら `script.output` に task/span attribution を載せ、interim の `task.Log` 専用 contract を見直す。
- [ ] **logical load/init tracing API の upstream 判断を追随する** — [minigo#1569](https://github.com/podhmo/minigo/issues/1569) に lazy load trigger/init lifecycle observability の zuru use case を説明した。upstream hook が入ったら resolver heuristic の attribution gap を置き換える。
- [ ] **filesystem effect interception API の upstream 判断を追随する** — [minigo#1570](https://github.com/podhmo/minigo/issues/1570) に trusted dry-run/effect observability の zuru use case を説明した。upstream hook または file facade が入ったら selected package-level coverage の limitation を縮小する。
