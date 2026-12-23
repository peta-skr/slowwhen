#!/usr/bin/env bash
# CLIを使わず、psqlだけで「区分=4のときだけ遅い」ことを確かめる。
set -euo pipefail
cd "$(dirname "$0")/.."

docker compose up -d --wait db-base db-target >&2

query() { sed "s/\$1/$2/" "demo/queries/$1.sql"; } # SQL名 区分
run() { docker compose exec -T "$1" psql -U postgres -d demo -qAt; } # サービス名

# 1回捨ててから3回測る
times() {
  { echo '\o /dev/null'; echo '\timing on'
    for _ in 1 2 3 4; do query "$2" "$3"; echo ';'; done
  } | run "$1" | awk '/ ms/ { if (n++) printf "%7.0f", $2 }'
}

echo '実行時間(ミリ秒, 3回)'
printf '%-8s | %-22s | %-22s | %-22s\n' 区分 '基準: 変更前SQL' 'A: 比較先DB' 'B: 変更後SQL'
for k in 1 2 3 4 5; do
  printf '%-6s | %s | %s | %s\n' "$k" \
    "$(times db-base before "$k")" "$(times db-target before "$k")" "$(times db-base after "$k")"
done

for c in 'db-target before' 'db-base after'; do
  read -r service sql <<<"$c"
  echo; echo "== 区分=4 の実行計画: $service / $sql.sql"
  { echo 'EXPLAIN (ANALYZE, TIMING OFF, BUFFERS OFF, SUMMARY OFF)'; query "$sql" 4; } | run "$service"
done
