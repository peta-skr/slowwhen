-- 統計を取ったあとに、大口顧客3件の注文 48,000件をまとめて取り込む。
INSERT INTO 注文
SELECT 450000 + n, 1 + n % 3, 4,
       1 + (n::bigint * 7919 % 2000)::int,
       date '2024-01-01' + (n::bigint * 104729 % 60)::int,
       1 + n % 5
FROM generate_series(1, 48000) AS n;

-- ANALYZEなしのVACUUM。列の統計は古いまま残る。
VACUUM 注文;
