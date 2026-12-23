-- 乱数は使わず、剰余で散らす。誰がいつ実行しても同じデータになる。

-- 顧客 50,000件。区分4(大口)は3件だけ。
INSERT INTO 顧客
SELECT n,
       CASE WHEN n <= 3          THEN 4
            WHEN n % 100 < 70    THEN 1
            WHEN n % 100 < 85    THEN 2
            WHEN n % 100 < 95    THEN 3
            ELSE 5 END,
       '顧客' || n
FROM generate_series(1, 50000) AS n;

-- 日別価格 120,000件(2,000商品 x 60日)。索引は商品番号だけ。
-- ORDER BY で物理的な並びを固定する。ないと並びが実行ごとに変わり、計画も変わる。
INSERT INTO 日別価格
SELECT p, date '2024-01-01' + d, 100 + (p * 7 + d) % 900
FROM generate_series(1, 2000) AS p, generate_series(0, 59) AS d
ORDER BY p, d;

-- 区分4以外の注文 450,000件。1顧客あたり約9件で、偏りはない。
INSERT INTO 注文
SELECT n, c.顧客番号, c.区分,
       1 + (n::bigint * 7919 % 2000)::int,
       date '2024-01-01' + (n::bigint * 104729 % 60)::int,
       1 + n % 5
FROM generate_series(1, 450000) AS n
JOIN 顧客 AS c ON c.顧客番号 = 4 + n % 49997
ORDER BY n;

CREATE INDEX ON 注文 (顧客番号);
CREATE INDEX ON 注文 (区分);
CREATE INDEX ON 日別価格 (商品番号);

VACUUM ANALYZE 顧客, 注文, 日別価格;
