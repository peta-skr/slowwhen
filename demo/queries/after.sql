-- 変更後: 顧客マスタの区分で絞る(結果は変更前と同じ)
SELECT count(*) AS 件数, sum(o.数量 * p.単価) AS 金額
FROM 注文 AS o
JOIN 顧客 AS c ON c.顧客番号 = o.顧客番号
JOIN 日別価格 AS p ON p.商品番号 = o.商品番号 AND p.日付 = o.注文日
WHERE c.区分 = $1
