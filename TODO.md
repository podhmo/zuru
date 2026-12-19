# TODO

## To Be Implemented

- [ ] **builtin print/println capture の upstream 判断を追随する** — [minigo#1566](https://github.com/podhmo/minigo/issues/1566) で implementation / documentation のどちらを直すか確定したら、zuru の output contract と minigo dependency に反映する。zuru 側では process-wide stderr capture を通常実装にしない。
- [ ] **minigo upstream の output/load/effect hook を追随する** — [minigo#1567](https://github.com/podhmo/minigo/issues/1567) stderr stream、[minigo#1568](https://github.com/podhmo/minigo/issues/1568) output attribution、[minigo#1569](https://github.com/podhmo/minigo/issues/1569) load/init tracing、[minigo#1570](https://github.com/podhmo/minigo/issues/1570) filesystem effect hook の方向が決まったら zuru側の facade/patch/heuristic を置き換える。
