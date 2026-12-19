# composition model と cache policy の整理

created: 2026-12-19

## 目的

open questions `in-process-namespace-api` と `cache-invalidation-policy` を、既存 experiment の証拠から初期設計として決着させる。

確認したいことは次の2つである。

- subdirectory task composition に in-process namespace API が初期実装で必要か
- up-to-date 判定や output cache を zuru の core value に入れるべきか

非目標:

- in-process namespace API の final syntax
- nested zuru JSONL forwarding protocol の実装
- content-hash cache の詳細設計
- remote cache / distributed cache

## 結論

### composition model

初期の正式 composition model は次の3つに限定する。in-process namespace API は初期実装に入れない。

1. reusable logic は same-module subpackage として普通に Go import する
2. independent な subdirectory task set は `zuru run -f subdir/Taskfile.go` で直接実行する
3. root task から subdirectory task へ delegate する場合は recursive zuru subprocess を escape hatch にする

cross-directory explicit file list は採用しない。nested module を root engine で実行する partial success も利用しない。

in-process namespace API は event span、cancellation、dedup を統合できる可能性がある。しかし engine-per-directory ownership、module boundary、task identity、run-scoped binding、session reuse の設計を同時に必要とする。foundation/dependency runtime より先に入れると core model が過剰になる。初期実装では採用せず、recursive subprocess の運用で足りない点が具体化してから再検討する。

recursive subprocess では child zuru の JSONL event は parent から見ると command output text である。agent は `cmd.stdout` の `text` を JSONL として二段階 decode できる。初期版は nested event forwarding を保証しない。将来 forwarding protocol を入れる場合は、child `run_id` / `span_id` を parent span にどう接続するかを additive schema change として設計する。

### cache policy

output cache や content-hash based invalidation は zuru の core value に入れない。初期版で持つのは explicit な `task.Target` による mtime ベースの helper までである。

理由は次の通り。

- zuru の中心的価値は agent-first な実行観測であって、build cache correctness ではない
- correct cache には input declaration、content hash、env/cwd dependency、tool version、command failure、partial write、fake replay との整合が必要である
- observability contract が安定する前に cache を入れると、「何が実行されなかったか」の説明がさらに難しくなる
- replay fixture は過去 output の再現、cache は再実行の省略であり、semantics が違う。混ぜると test reproducibility と実効率のどちらも曖昧になる

将来 cache を入れる場合は、command/task の logical key、input declaration、env/cwd dependency、replay fixture との関係を別途設計する。初期の dry-run/trace/replay は cache がない前提で correctness を確保する。

## 方法

このレポートは新しい実行 experiment ではなく、既存 experiment の設計整理である。

主な証拠:

- [subdirectory task の呼び方](2026-12-19-subdirectory-tasks.md) — same-module import、same-module subdirectory named file、nested module、cross-directory file list、separate engine の挙動
- [engine/session lifecycle の検証](2026-12-19-engine-session-lifecycle.md) — per-run engine、session ownership、run-scoped binding、 cancellation 後 non-reuse
- [command fake/spy/trace の検証](2026-12-19-command-fake-trace.md) — replay が control flow 再現用 fixture であること
- [parallel command replay key と secret policy の検証](2026-12-19-parallel-command-replay-key.md) — command identity、env/stdin digest、secret policy

再現条件は各レポートに記載されている。判断日は 2026-12-19、minigo baseline は v0.1.0 である。

## 観測

既存 experiment から次の事実を使う。

| evidence | 観測 | この判断への意味 |
| --- | --- | --- |
| subdirectory task | same-module subdirectory named file は実行できるが、nested module import は root engine context では失敗する。nested module 側 engine では成功する | module boundary をまたぐ composition は engine ownership の問題になる |
| subdirectory task | cross-directory file list は拒否される | root+subdir を一つの package に混ぜる近道はない |
| engine/session lifecycle | run-scoped host binding は inherited session に漏れ得る。cancelled session/package state は reuse できない | in-process namespace は engine/session lifecycle を先に固定する必要がある |
| command replay | replay fixture は output-dependent branch の再現に使う | replay は cache ではなく test reproducibility の仕組みである |
| parallel replay key | command identity は env/stdin を含む | cache key にはさらに input declaration、cwd、tool version、partial failure semantics が必要で、replay key より広い |

## 解釈

### in-process namespace API を外しても初期価値は成立する

zuru の初期価値は、1つの Taskfile を explicit scope で実行し、structured event stream を得ることにある。subdirectory task は direct `-f` と recursive subprocess で実行可能であり、foundation をブロックしない。in-process API は便利だが、これを入れると task discovery、dependency dedup、cancellation ownership、event span、module context を同時に設計しなければならない。agent-first runner の core が未実装な段階では、設計リスクのほうが大きい。

recursive subprocess の弱さは observability の二重化である。しかし JSONL を output contract にしている以上、child output を単なる text として失うわけではない。consumer が二段階 decode すれば情報は残る。初期はこれを許容し、forwarding protocol は後続にする。

### cache は後続機能にする

mtime ベースの `task.Target` は script が explicit に呼ぶ判定 helper であり、zuru が自動で task execution を省略する cache ではない。この違いが重要である。explicit helper なら control flow も event も script の一部として説明できる。automatic cache を入れると、zuru が task body を実行しない判断自体を observability contract に含める必要がある。

また fake replay は「実行しないが過去の output を返す」ため cache に似るが、目的が違う。replay は test reproducibility、cache は実効率である。fixture の unmatched command は strict error にする一方、cache miss は通常動作なので、同じ key design をそのまま共有できない。

### rejected alternatives

- **in-process namespace API を初期正式 model にする**: engine/session lifecycle と module boundary の設計が先行しすぎる。
- **cross-directory file list を使う**: minigo/Go の file-list rule に反する。
- **nested module を root engine で実行する**: import が無い case だけ動く partial success になる。
- **automatic output cache を core value にする**: observability contract と fake replay semantics が未安定なうちに correctness リスクを増やす。
- **replay fixture を cache として使う**: unmatched command は strict error であり、cache miss と意味が違う。

## 残っていること

- recursive zuru subprocess の delegation pattern を CLI help / docs に書く。`TODO.md` に追加する。
- nested event forwarding protocol は unresolved の future work である。必要になったら parent/child span correlation の open question を新たに立てる。
- `task.Target` は explicit mtime helper として実装するが、automatic cache は初期 scope に入れない。
- 将来 cache を検討する場合は、input declaration、content hash、env/cwd dependency、tool version、fake replay との整合を別 experiment で検証する。
