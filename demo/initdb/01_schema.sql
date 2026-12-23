-- 再現用の自作テーブル。
-- autovacuum が途中で統計を更新すると再現条件が変わるため、表ごとに止めている。
CREATE TABLE 顧客 (
    顧客番号 int  PRIMARY KEY,
    区分     int  NOT NULL,   -- 1:個人 2:法人 3:代理店 4:大口 5:社内
    名称     text NOT NULL
) WITH (autovacuum_enabled = off);

CREATE TABLE 注文 (
    注文番号 int  PRIMARY KEY,
    顧客番号 int  NOT NULL,
    区分     int  NOT NULL,   -- 注文時点の顧客区分の写し
    商品番号 int  NOT NULL,
    注文日   date NOT NULL,
    数量     int  NOT NULL
) WITH (autovacuum_enabled = off);

CREATE TABLE 日別価格 (
    商品番号 int  NOT NULL,
    日付     date NOT NULL,
    単価     int  NOT NULL
) WITH (autovacuum_enabled = off);
