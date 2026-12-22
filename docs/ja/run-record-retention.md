# run record retention/deletion policy

## 現在の policy

v0.1.0 では zuru は run record を自動削除しない。保持期間上限と容量上限は zuru 本体では enforce せず、project/operator が explicit に削除する manual retention とする。

理由:

- run record は audit、failure investigation、`--rerun-failed` の入力であり、古さだけでは価値を判定できない
- record には command/script output が verbatim に入り secret を含み得るが、zuru は内容の機密性を自動判定できない
- 実行中 record を誤って消すと failure investigation と `--rerun-failed` を壊す。zuru は現状 record lock を持たない
- background deletion や次回 run 時の暗黙 prune は、agent/operator が参照しようとした record を予告なく消す

自動削除しないことは容量無制限を推奨する意味ではない。project 側で retention rule がない場合の初期値として、30日経過した complete record から削除し、`.zuru/runs` が512 MiBを超えたら削除間隔や対象を見直すことを推奨する。これは運用目安であり zuru が enforce する上限ではない。

## 保存場所と使用量

run record は Taskfile directory 配下の `.zuru/runs/<run_id>.jsonl` にある。使用量の確認例:

```sh
du -sh .zuru/runs
find .zuru/runs -type f -name '*.jsonl' | wc -l
```

大きい record の確認例:

```sh
find .zuru/runs -type f -name '*.jsonl' -printf '%s %p\n' | sort -nr | head
```

`.zuru/runs/.gitignore` は zuru が管理する retention 対象ではないので削除しない。

## 安全な削除手順

zuru は record lock を持たない。削除前に、その Taskfile directory を使う `zuru run` / `zuru run --rerun-failed` / `zuru show` が動いていないことを operator が確認する。`show` は read-only だが、削除と競合すると読み取り途中の file が消え得る。

自動削除の対象にしてよいのは terminal `run.end` を含む complete record だけである。terminal `run.end` を含まない record は実行中か crash/interruption の evidence なので、age だけで消さない。実行中でないことを個別に確認した上で、調査が不要なら手動削除してよい。

30日より古い complete record を消す例:

```sh
find .zuru/runs -type f -name '*.jsonl' -mtime +30 -print0 |
while IFS= read -r -d '' f; do
  if grep -q '"type":"run.end"' "$f"; then
    rm -- "$f"
  fi
done
```

この手順は complete/incomplete の区別をするが、実行中 process の有無は分からない。したがって並行実行があり得る CI/workspace では、run 実行中に prune job を同時実行しない。

`--rerun-failed` の入力に使いたい record、incident investigation 中の record、release audit に必要な record は retention rule から除外する。zuru は record の重要度を推測しない。

## 将来の prune surface に対する gate

将来 zuru が prune surface を持つ場合も、background/implicit deletion ではなく explicit command とする。少なくとも次を満たすまでは実装しない。

- complete record と incomplete/active candidate を区別できる
- dry-run/list mode で削除対象と bytes を事前表示できる
- `.gitignore` と non-record file を対象外にできる
- age/count/bytes の条件を operator が明示できる
- `--rerun-failed` で参照される予定の record を消す場合は operator の責務であることを警告できる
