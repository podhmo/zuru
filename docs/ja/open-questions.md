# Open questions

未解決の論点だけをここに残す。解決済み entry は [open-questions-archive.md](open-questions-archive.md) に移し、永続的な設計判断だけを [decisions.md](decisions.md) に記録する。現在の要求仕様は [design.md](design.md) に反映する。

## Open questions

- [ ] **bare-binary-release-linking**: release binary の static linking / libc 保障方針が未決。core runtime contract とは独立に、配布 artifact が target environment の libc/dynamic loader に依存してよいか、gorelease/build matrix で static binary を保証するかを決める。証拠: [bare binary exploration run2](../sketch/ja/2026-12-20-bare-binary-exploration-run2.md)。
