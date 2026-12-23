#!/usr/bin/env bash
# 合格条件6: 何もない状態から、コマンド1つでデモが動くことを確かめる。
# 普段のデモとは別のプロジェクト名を使い、終わったら消す。
set -euo pipefail
cd "$(dirname "$0")/.."

export COMPOSE_PROJECT_NAME=slowwhen-check
trap 'docker compose --profile "*" down -v --rmi local >/dev/null 2>&1' EXIT

out=$(docker compose run --rm demo 2>/dev/null)
echo "$out"

expect() { grep -qF -- "$1" <<<"$out" || { echo "NG: 出力に「$1」がない" >&2; exit 1; }; }
[ "$(grep -c '← 遅化' <<<"$out")" -eq 2 ] || { echo 'NG: 遅化が2件(例1と例2で1件ずつ)ではない' >&2; exit 1; }
[ "$(grep -c '^区分=4 .*← 遅化' <<<"$out")" -eq 2 ] || { echo 'NG: 区分=4以外を遅化と報告した' >&2; exit 1; }
expect '原因候補: 注文の読み取り'
expect '原因候補: 顧客と注文の結合'
echo 'OK'
