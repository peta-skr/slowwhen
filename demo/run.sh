#!/bin/sh
# docker compose run --rm demo から呼ばれる。
# slowwhen は遅化を見つけると1を返すので、このデモではどちらも1が正しい。
base=postgres://postgres:demo@db-base/demo
target=postgres://postgres:demo@db-target/demo

compare() {
  title=$1; shift
  printf '\n==== %s\n\n' "$title"
  slowwhen "$@" --param 区分=1,2,3,4,5
  code=$?
  [ "$code" -eq 1 ] || { echo "想定と違う終了コード: $code" >&2; exit 1; }
}

compare '例1: 2つのDBを比べる(比較先は、一括取り込み後に統計を取り直していない)' \
  --db "$base" --target-db "$target" --sql /demo/queries/before.sql

compare '例2: 変更前後のSQLを比べる(区分の絞り込みを、注文から顧客マスタへ移した)' \
  --db "$base" --sql /demo/queries/before.sql --target-sql /demo/queries/after.sql
