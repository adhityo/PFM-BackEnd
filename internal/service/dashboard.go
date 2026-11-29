package service

import (
	"context"
	"time"

	"pfm-backend/internal/db/sqlc"
	"pfm-backend/internal/dto"
	"pfm-backend/internal/permission"
	"pfm-backend/internal/platform/auth"
	"pfm-backend/internal/platform/database"
	"pfm-backend/internal/platform/httpx"
)

// Read permissions gating the dashboard sections (generated resources use
// "<table>:read").
const (
	permDepositoPortfolioRead = "deposito_portfolio:read"
	permIndicesRead           = "indices:read"
	permIndicesHistoryRead    = "indices_history:read"
	permStockHistoryRead      = "stock_history:read"
	permMutualFundRead        = "mutual_fund:read"
	permMutualFundHistoryRead = "mutual_fund_history:read"
	permDepositoRead          = "deposito:read"
)

// Dashboard list sizes.
const (
	dashboardTopPortfolios = 5
	dashboardMutualFunds   = 5
	dashboardDepositoRates = 6
)

// DashboardService builds the home page summary (GET /dashboard) in one
// request: each section is computed only when the actor may read its data.
type DashboardService struct {
	tx  *database.TxManager
	now func() time.Time
}

func NewDashboardService(tx *database.TxManager) *DashboardService {
	return &DashboardService{tx: tx, now: time.Now}
}

func (s *DashboardService) Summary(ctx context.Context) (dto.DashboardResponse, error) {
	actor, err := auth.MustActor(ctx)
	if err != nil {
		return dto.DashboardResponse{}, err
	}
	q := s.tx.Queries(ctx)
	today, err := q.DashboardToday(ctx)
	if err != nil {
		return dto.DashboardResponse{}, database.MapError("dashboard today", err)
	}
	out := dto.DashboardResponse{AsOf: httpx.Date(today), GeneratedAt: s.now().UTC()}
	scope := actor.ScopeClientID()
	steps := []struct {
		allowed bool
		run     func() error
	}{
		{actor.Can(permission.PortfolioRead), func() error { return s.funds(ctx, q, scope, &out) }},
		{actor.Can(permDepositoPortfolioRead), func() error { return s.maturities(ctx, q, scope, today, &out) }},
		{actor.Can(permIndicesRead) && actor.Can(permIndicesHistoryRead), func() error { return s.indices(ctx, q, &out) }},
		{actor.Can(permStockHistoryRead), func() error { return s.stockMoves(ctx, q, &out) }},
		{actor.Can(permMutualFundRead), func() error {
			return s.mutualFunds(ctx, q, actor.Can(permMutualFundHistoryRead), &out)
		}},
		{actor.Can(permDepositoRead), func() error { return s.depositoRates(ctx, q, &out) }},
		{true, func() error { return s.dataDates(ctx, q, actor, today, &out) }},
	}
	for _, step := range steps {
		if !step.allowed {
			continue
		}
		if err := step.run(); err != nil {
			return dto.DashboardResponse{}, err
		}
	}
	return out, nil
}

func (s *DashboardService) funds(ctx context.Context, q *sqlc.Queries, scope *int64, out *dto.DashboardResponse) error {
	totals, err := q.DashboardFundTotals(ctx, scope)
	if err != nil {
		return database.MapError("dashboard fund totals", err)
	}
	alloc, err := q.DashboardAllocation(ctx, scope)
	if err != nil {
		return database.MapError("dashboard allocation", err)
	}
	top, err := q.DashboardTopPortfolios(ctx, sqlc.DashboardTopPortfoliosParams{ScopeClientID: scope, RowLimit: dashboardTopPortfolios})
	if err != nil {
		return database.MapError("dashboard top portfolios", err)
	}
	funds := dto.DashboardFundsOf(totals, alloc, top)
	out.Funds = &funds
	return nil
}

func (s *DashboardService) maturities(ctx context.Context, q *sqlc.Queries, scope *int64, today time.Time,
	out *dto.DashboardResponse) error {
	rows, err := q.DashboardOpenPlacements(ctx, scope)
	if err != nil {
		return database.MapError("dashboard placements", err)
	}
	m := dto.DashboardMaturitiesOf(rows, today)
	out.DepositoMaturities = &m
	return nil
}

func (s *DashboardService) indices(ctx context.Context, q *sqlc.Queries, out *dto.DashboardResponse) error {
	indices, err := q.DashboardIndices(ctx, dto.IndexCount)
	if err != nil {
		return database.MapError("dashboard indices", err)
	}
	ids := make([]int64, len(indices))
	for i, ix := range indices {
		ids[i] = ix.ID
	}
	series, err := q.DashboardIndexSeries(ctx, sqlc.DashboardIndexSeriesParams{IndicesIds: ids, Points: dto.MainIndexPoints})
	if err != nil {
		return database.MapError("dashboard index series", err)
	}
	out.Indices = dto.DashboardIndicesOf(indices, series)
	return nil
}

func (s *DashboardService) stockMoves(ctx context.Context, q *sqlc.Queries, out *dto.DashboardResponse) error {
	rows, err := q.DashboardStockMoves(ctx)
	if err != nil {
		return database.MapError("dashboard stock moves", err)
	}
	moves := dto.DashboardStockMovesOf(rows)
	out.StockMoves = &moves
	return nil
}

func (s *DashboardService) mutualFunds(ctx context.Context, q *sqlc.Queries, withSeries bool, out *dto.DashboardResponse) error {
	funds, err := q.DashboardMutualFunds(ctx, dashboardMutualFunds)
	if err != nil {
		return database.MapError("dashboard mutual funds", err)
	}
	var series []sqlc.DashboardNavSeriesRow
	if withSeries && len(funds) > 0 {
		ids := make([]int64, len(funds))
		for i, f := range funds {
			ids[i] = f.ID
		}
		if series, err = q.DashboardNavSeries(ctx, sqlc.DashboardNavSeriesParams{MutualFundIds: ids, Points: dto.OtherIndexPoints}); err != nil {
			return database.MapError("dashboard nav series", err)
		}
	}
	out.MutualFunds = dto.DashboardMutualFundsOf(funds, series)
	return nil
}

func (s *DashboardService) depositoRates(ctx context.Context, q *sqlc.Queries, out *dto.DashboardResponse) error {
	rows, err := q.DashboardDepositoRates(ctx, dashboardDepositoRates)
	if err != nil {
		return database.MapError("dashboard deposito rates", err)
	}
	out.DepositoRates = dto.DashboardDepositoRates(rows)
	return nil
}

// dataDates lists the market data sources the actor may read (none → null).
func (s *DashboardService) dataDates(ctx context.Context, q *sqlc.Queries, actor auth.Actor, today time.Time,
	out *dto.DashboardResponse) error {
	allowed := func(table string) bool { return actor.Can(table + ":read") }
	readable := false
	for _, src := range dto.DataSources {
		readable = readable || allowed(src.Table)
	}
	if !readable {
		return nil
	}
	rows, err := q.DashboardDataDates(ctx)
	if err != nil {
		return database.MapError("dashboard data dates", err)
	}
	out.DataDates = dto.DashboardDataDatesOf(rows, today, allowed)
	return nil
}
