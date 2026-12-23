# 段階ごとの読み方

機能を1つずつ足した6つのブランチがある。どれも単体で動く。1つ前との差分が、その機能のために必要な変更のすべて。

| ブランチ | 足したこと | 読む場所 | 合格条件 |
|---|---|---|---|
| `part1-reproduce` | 特定の値だけ遅くなる例(CLIなし) | `demo/` | |
| `part2-run-safely` | SQLを安全に1回ずつ実行し、時間を並べる | `main.go` `internal/sqlcheck` `internal/pg` | 4, 5 |
| `part3-judge` | 何度も測り、遅化した値だけに印をつける | `internal/judge` `internal/compare` `internal/report` | 1, 2 |
| `part4-cause` | 実行計画から、見積りが外れた箇所を示す | `internal/plan` | 3 |
| `part5-precise-cause` | 並列実行や打ち切りでも、正しく示す | `internal/plan` | |
| `part6-demo` | コマンド1つのデモ、CSVでの値の指定、遅化した値だけの表示、近いツールとの比較 | `Dockerfile` `demo/run.sh` `main.go` `docs/comparison.md` | 6 |

合格条件の番号は次のとおり。1. 特定の値だけを報告する 2. ばらつきを遅化としない 3. 見積りが外れた箇所を示す 4. SELECTだけを読み取り専用で実行する 5. 長いSQLを打ち切る 6. コマンド1つでデモを試せる

## 進め方

```sh
git switch part2-run-safely
git diff origin/part1-reproduce origin/part2-run-safely   # 足した分だけを見る
```

各ブランチのREADMEに、その段階での動かし方がある。テストはpart2から `docker compose run --rm test` で動く。`acceptance_test.go` を先に読むと、その段階で何ができればよいのかが分かる。

## 段階ごとの見どころ

**part1。** `./demo/reproduce.sh` を実行し、区分=4の計画で見積り(`rows=`)と実際(`actual rows=`)を見比べる。CLIにやらせたいのは、この作業。

**part2。** `internal/pg/pg.go` の `readOnly` が中心。読み取り専用と時間制限を、どのSQLにも必ずかける。ここでは1回しか測らないので、同じSQLどうしを比べても時間は毎回変わる。その揺れがpart3の課題になる。

**part3。** `internal/judge/judge.go` の `Suspect` と `Confirm` が中心。`judge_test.go` の `detect` から `rule.Confirm` の条件を外して `docker compose run --rm test go test ./internal/judge` を動かすと、中央値だけで判定したときにどれだけ間違えるかが分かる。

**part4。** `internal/plan/cause.go` の `find` が中心。計画を下からたどり、下のノードで挙げた分を差し引く。

**part5。** `internal/plan/live_test.go` に足した例の多くは、part4の方法では間違える計画。`git diff origin/part4-cause origin/part5-precise-cause -- internal/plan` で、例と直し方を見比べる。

**part6。** `demo/run.sh` と `demo/check.sh` を読むと、使い方と確かめ方が分かる。
