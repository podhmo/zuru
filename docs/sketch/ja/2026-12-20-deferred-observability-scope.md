# deferred observability scope の決定

created: 2026-12-20

## 目的

残りの open questions `nested-zuru-event-forwarding` と `lazy-load-init-attribution` を、既存 experiment と upstream issue triage の証拠から決着させる。新しい implementation を行わず、初期 contract に入れるか、将来必要になった場合の shape を決める。

非目標:

- nested event forwarding protocol の実装
- minigo logical load/init tracing hook の実装
- upstream issue の scope 拡大

## 結論

### nested zuru event forwarding

初期 contract には入れない。recursive zuru subprocess の child JSONL は parent から `cmd.stdout` の text として見え、agent は二段階 decode できる。これで observability の情報は失われないため、foundation blocker ではない。

将来 forwarding が必要になった場合は、parent stream に child event を無修正で混入するのではなく、parent/child `run_id` と parent span を保持する additive envelope/correlation schema にする。failure propagation は command exit status と decoded child `run.end` を join する形を優先し、初期版では設計しない。

### lazy load / init attribution

現時点では upstream implementation を要求しない。run-level `load.entry` / `load.package` は load scope の透明化として足りており、trigger task 単位の cost attribution や package init duration event は debugging 精度の改善候補に留める。

実害が具体化した場合の preferred shape は minigo upstream の **logical lifecycle event hook** とする。raw resolver metadata だけでは host-bound import、host-internal materialization、lazy trigger、init execution を一貫して表せない。context propagation は trigger attribution を正しく行うための内部前提として必要だが、embedder-facing contract は resolver wrapper の詳細ではなく logical lifecycle event にする。upstream feedback は [minigo#1569](https://github.com/podhmo/minigo/issues/1569)。

## 方法

このレポートは新しい実行 experiment ではなく、既存 experiment の scope 決定である。

主な証拠:

- [composition model と cache policy の整理](2026-12-19-composition-cache-policy.md)
- [logical load trace の host/user/internal 分類の検証](2026-12-19-load-classification.md)
- [minigo observability issue triage の再確認](2026-12-20-minigo-observability-issue-triage.md)

## 観測

既存 evidence から次を使う。

| evidence | 観測 | この判断への意味 |
| --- | --- | --- |
| composition model | child zuru JSONL は parent から command output text に見え、二段階 decode できる | forwarding がなくても情報自体は残る |
| engine/session lifecycle | in-process composition は engine/session ownership、cancellation、run-scoped binding を複雑にする | nested subprocess は初期 composition model として妥当 |
| load classification | run-level classification は prototype として成立するが、lazy trigger attribution は resolver wrapper から復元できない | trigger attribution には upstream support が必要 |
| observability triage | #1569 は debugging 精度改善であり foundation blocker ではないと分類済み | 現時点では defer が妥当 |

## 解釈

### nested forwarding は便利だが初期要件ではない

recursive subprocess model の弱さは event stream の二重化である。ただし zuru は JSONL を output contract にしているため、child stream は不透明な人間向け text ではない。agent consumer は `cmd.stdout` を JSONL として decode し、child `run_id` / `run.end` / error object を読める。parent/child span の自動 join は便利だが、初期 consumer が必須とする invariant ではない。

無修正 forwarding は event ordering、span id namespace、run_id ownership、schema version、failure propagation を曖昧にする。必要になるまで入れないほうが contract を小さく保てる。

### lazy attribution は upstream の logical lifecycle が必要

zuru の resolver wrapper prototype は raw resolver operation を observe できるが、logical な package lifecycleそのものではない。host-bound import、host-internal source load、cache hit、lazy materialization、package init を同じ座標で説明できないため、zuru 側 heuristic を増やしても attribution は安定しない。

一方、現行 zuru contract は「どの file/package が load されたか」を run-level で見せるところまでで足りる。trigger task 単位の cost attribution は parallel debugging では有用だが、実害が具体化していない。したがって upstream issue を残しつつ、今は実装しない。

### rejected alternatives

- **nested forwarding を初期 schema に入れる**: run/span ownership と failure propagation を未検証のまま固定する。
- **child JSONLを単に parent eventへ混入する**: `run_id` と span namespace が衝突し、consumer が child boundaryを失う。
- **resolver metadataの強化だけで lazy attributionを実装する**: host-bound/internal/init lifecycle を表せず、zuru heuristic が upstream internalsに依存する。
- **lazy/init tracingを今の foundation blockerにする**: 現行 run-level traceで初期用途を満たし、実害がないまま upstream scopeを広げることになる。

## 残っていること

- 両方の決定を design/open questions ledger に反映する。
- nested forwarding が必要になったら、child boundary を持つ additive envelope/correlation schemaを別 experimentで比較する。
- lazy load/init の実害が具体化したら、[minigo#1569](https://github.com/podhmo/minigo/issues/1569) の logical lifecycle event shape を upstream で詰める。
