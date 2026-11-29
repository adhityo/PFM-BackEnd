-- Ringkasan beranda (GET /dashboard). Portofolio dan penempatan deposito
-- mengikuti scope client aktor; data pasar bersifat global.

-- name: DashboardFundTotals :one
-- Jumlah portofolio dan client yang memilikinya, serta laba/rugi terealisasi.
SELECT count(*)::int AS portfolio_count,
       count(DISTINCT p.client_id)::int AS client_count,
       COALESCE(sum(p.realized_profit_loss), 0)::numeric AS realized_profit_loss
FROM portfolio p
WHERE p.deleted_at IS NULL
  AND (sqlc.narg('scope_client_id')::bigint IS NULL OR p.client_id = sqlc.narg('scope_client_id'));

-- name: DashboardAllocation :many
-- Posisi aktif semua portofolio, dijumlahkan per kelas aset.
SELECT h.asset_class::text AS asset_class, count(*)::int AS holdings,
       COALESCE(sum(h.cost_value), 0)::numeric AS cost_value,
       COALESCE(sum(h.market_value), 0)::numeric AS market_value
FROM portfolio_holding h
JOIN portfolio p ON p.id = h.portfolio_id AND p.deleted_at IS NULL
WHERE (sqlc.narg('scope_client_id')::bigint IS NULL OR p.client_id = sqlc.narg('scope_client_id'))
GROUP BY h.asset_class;

-- name: DashboardTopPortfolios :many
-- Portofolio dengan nilai pasar terbesar. Laba/rugi belum terealisasi tidak
-- menghitung deposito (dinilai pada pokok), sama dengan valuasi portofolio.
SELECT p.uuid, p.portfolio_code, p.portfolio_name, c.client_name,
       COALESCE(sum(h.cost_value), 0)::numeric AS cost_value,
       COALESCE(sum(h.market_value), 0)::numeric AS market_value,
       COALESCE(sum(h.market_value - h.cost_value) FILTER (WHERE h.asset_class <> 'DEPOSITO'), 0)::numeric AS unrealized_profit_loss,
       COALESCE(sum(h.cost_value) FILTER (WHERE h.asset_class <> 'DEPOSITO'), 0)::numeric AS profit_loss_cost
FROM portfolio p
JOIN portfolio_holding h ON h.portfolio_id = p.id
LEFT JOIN client c ON c.id = p.client_id
WHERE p.deleted_at IS NULL
  AND (sqlc.narg('scope_client_id')::bigint IS NULL OR p.client_id = sqlc.narg('scope_client_id'))
GROUP BY p.id, c.client_name
HAVING sum(h.market_value) > 0
ORDER BY sum(h.market_value) DESC, p.portfolio_code
LIMIT sqlc.arg('row_limit');

-- name: DashboardOpenPlacements :many
-- Penempatan deposito terbuka (definisi sama dengan view portfolio_holding:
-- belum di-rollover, belum berakhir, nilai > 0), jatuh tempo terdekat dulu.
SELECT dp.uuid, d.deposito_code, d.deposito_name, COALESCE(b.bank_name, d.bank_name) AS bank_name,
       p.uuid AS portfolio_uuid, p.portfolio_code, p.portfolio_name,
       dp.total_deposito_allocation::numeric AS total_deposito_allocation, dp.net_interest_rate, dp.portfolio_end_date
FROM deposito_portfolio dp
JOIN portfolio p ON p.id = dp.portfolio_id AND p.deleted_at IS NULL
LEFT JOIN deposito d ON d.id = dp.deposito_id
LEFT JOIN bank b ON b.id = d.bank_id
WHERE dp.deleted_at IS NULL AND dp.next_portfolio_id IS NULL
  AND (dp.portfolio_end_date IS NULL OR dp.portfolio_end_date >= CURRENT_DATE)
  AND COALESCE(dp.total_deposito_allocation, 0) > 0
  AND (sqlc.narg('scope_client_id')::bigint IS NULL OR p.client_id = sqlc.narg('scope_client_id'))
ORDER BY dp.portfolio_end_date NULLS LAST, dp.id;

-- name: DashboardToday :one
-- Tanggal acuan jatuh tempo (sama dengan CURRENT_DATE di view portfolio_holding).
SELECT CURRENT_DATE::date;

-- name: DashboardIndices :many
-- Indeks untuk grafik: IHSG/COMPOSITE/JCI dulu, lalu yang punya riwayat.
SELECT i.id, i.uuid, i.indices_code, i.indices_name
FROM indices i
WHERE i.deleted_at IS NULL
ORDER BY (upper(i.indices_code) IN ('IHSG', 'COMPOSITE', 'JCI')) DESC,
         EXISTS (SELECT 1 FROM indices_history h WHERE h.indices_id = i.id AND h.deleted_at IS NULL) DESC,
         i.indices_code
LIMIT sqlc.arg('row_limit');

-- name: DashboardIndexSeries :many
-- `points` nilai penutupan terakhir per indeks.
SELECT s.indices_id::bigint AS indices_id, s.closing_date::date AS closing_date, s.closing_value::numeric AS closing_value
FROM (SELECT h.indices_id, h.closing_date, h.closing_value,
             row_number() OVER (PARTITION BY h.indices_id ORDER BY h.closing_date DESC, h.id DESC) AS rn
      FROM indices_history h
      WHERE h.indices_id = ANY(sqlc.arg('indices_ids')::bigint[]) AND h.deleted_at IS NULL AND h.closing_value IS NOT NULL) s
WHERE s.rn <= sqlc.arg('points')::int
ORDER BY s.indices_id, s.closing_date;

-- name: DashboardStockMoves :many
-- Perubahan harga penutupan tanggal bursa terakhir terhadap penutupan
-- sebelumnya per saham (riwayat 30 hari terakhir), naik terbesar dulu.
WITH latest AS (
    SELECT max(h.closing_date) AS d FROM stock_history h WHERE h.deleted_at IS NULL AND h.closing_price > 0
), ranked AS (
    SELECT h.stock_id, h.closing_date, h.closing_price,
           row_number() OVER (PARTITION BY h.stock_id ORDER BY h.closing_date DESC, h.id DESC) AS rn
    FROM stock_history h, latest
    WHERE h.deleted_at IS NULL AND h.closing_price > 0
      AND h.closing_date <= latest.d AND h.closing_date > latest.d - 30
)
SELECT s.uuid, s.stock_code, s.stock_name,
       cur.closing_date::date AS closing_date, cur.closing_price::numeric AS closing_price,
       prev.closing_date::date AS previous_date, prev.closing_price::numeric AS previous_price,
       round((cur.closing_price - prev.closing_price) / prev.closing_price * 100, 4)::numeric AS change_pct
FROM ranked cur
JOIN ranked prev ON prev.stock_id = cur.stock_id AND prev.rn = 2
JOIN stock s ON s.id = cur.stock_id AND s.deleted_at IS NULL
CROSS JOIN latest
WHERE cur.rn = 1 AND cur.closing_date = latest.d
ORDER BY change_pct DESC, s.stock_code;

-- name: DashboardMutualFunds :many
-- Reksa dana dengan dana kelolaan terbesar.
SELECT m.id, m.uuid, m.mutual_fund_code, m.mutual_fund_name, im.investment_manager_name,
       m.total_fund_value, m.net_asset_value, m.latest_update_date
FROM mutual_fund m
LEFT JOIN investment_manager im ON im.id = m.investment_manager_id
WHERE m.deleted_at IS NULL
ORDER BY m.total_fund_value DESC NULLS LAST, m.mutual_fund_code
LIMIT sqlc.arg('row_limit');

-- name: DashboardNavSeries :many
-- `points` NAV terakhir per reksa dana.
SELECT s.mutual_fund_id::bigint AS mutual_fund_id, s.closing_date::date AS closing_date, s.net_asset_value::numeric AS net_asset_value
FROM (SELECT h.mutual_fund_id, h.closing_date, h.net_asset_value,
             row_number() OVER (PARTITION BY h.mutual_fund_id ORDER BY h.closing_date DESC, h.id DESC) AS rn
      FROM mutual_fund_history h
      WHERE h.mutual_fund_id = ANY(sqlc.arg('mutual_fund_ids')::bigint[]) AND h.deleted_at IS NULL AND h.net_asset_value IS NOT NULL) s
WHERE s.rn <= sqlc.arg('points')::int
ORDER BY s.mutual_fund_id, s.closing_date;

-- name: DashboardDepositoRates :many
-- Produk deposito dengan suku bunga terakhir tertinggi.
SELECT d.uuid, d.deposito_code, d.deposito_name, COALESCE(b.bank_name, d.bank_name) AS bank_name, d.tenor,
       d.latest_interest_rate::numeric AS latest_interest_rate
FROM deposito d
LEFT JOIN bank b ON b.id = d.bank_id
WHERE d.deleted_at IS NULL AND d.latest_interest_rate IS NOT NULL
ORDER BY d.latest_interest_rate DESC, d.deposito_code
LIMIT sqlc.arg('row_limit');

-- name: DashboardDataDates :many
-- Tanggal data pasar terbaru per sumber (bahan valuasi); sumber tanpa data
-- tidak muncul.
SELECT 'stock_history'::text AS source, max(h.closing_date)::date AS latest_date
FROM stock_history h WHERE h.deleted_at IS NULL HAVING max(h.closing_date) IS NOT NULL
UNION ALL
SELECT 'indices_history', max(h.closing_date)::date
FROM indices_history h WHERE h.deleted_at IS NULL HAVING max(h.closing_date) IS NOT NULL
UNION ALL
SELECT 'mutual_fund_history', max(h.closing_date)::date
FROM mutual_fund_history h WHERE h.deleted_at IS NULL HAVING max(h.closing_date) IS NOT NULL
UNION ALL
SELECT 'deposito_interest_history', max(h.created_at)::date
FROM deposito_interest_history h WHERE h.deleted_at IS NULL HAVING max(h.created_at) IS NOT NULL;
