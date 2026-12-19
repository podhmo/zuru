# minigo の開発導入

created: 2026-12-19

zuru は minigo embedding で実装するため、開発時にも `minigo` CLI と `minigo-agent-guide` skill を使う。

## CLI

baseline は minigo v0.1.0 とする。

```sh
go install github.com/podhmo/minigo/cmd/minigo@v0.1.0
minigo version
```

動作確認:

```sh
minigo run ./main.go Main
```

## skill

`skills/minigo-agent-guide/` は upstream `podhmo/minigo` の `skills/minigo-agent-guide/` を v0.1.0 時点でコピーした canonical copy である。agent runtime 側は symlink にする。

- `.agents/skills/minigo-agent-guide`
- `.devin/skills/minigo-agent-guide`

実際に使って不足や誤りが見つかった場合は、この copy を長期的に fork せず upstream への feedback 対象として記録する。詳細な再現手順や調査が必要なものは issue にする。
