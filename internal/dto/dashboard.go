package dto

import (
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"pfm-backend/internal/db/sqlc"
	"pfm-backend/internal/platform/httpx"
)

// DashboardResponse is GET /dashboard: the home page summary. Each section is
// null when the actor may not read its data; a readable section without data
// is an empty object/list. Portfolios and placements follow the actor's client
// scope; market data is global.
type DashboardResponse struct {
	// AsOf is the reference date of maturities and data age (database CURRENT_DATE,
	// the same date portfolio_holding uses for open placements).
	AsOf               httpx.Date              `json:"as_of"`
	GeneratedAt        time.Time               `json:"generated_at"`
	Funds              *DashboardFunds         `json:"funds"`
	DepositoMaturities *DashboardMaturities    `json:"deposito_maturities"`
	Indices            []DashboardIndex        `json:"indices"`
	StockMoves         *DashboardStockMoves    `json:"stock_moves"`
	MutualFunds        []DashboardMutualFund   `json:"mutual_funds"`
	DepositoRates      []DashboardDepositoRate `json:"deposito_rates"`
	DataDates          []DashboardDataDate     `json:"data_dates"`
}

// DashboardFunds is the combined valuation of every portfolio in scope.
type DashboardFunds struct {
	PortfolioCount       int                  `json:"portfolio_count"`
	ClientCount          int                  `json:"client_count"` // clients owning those portfolios
	HoldingCount         int                  `json:"holding_count"`
	CostValue            decimal.Decimal      `json:"cost_value"`
	MarketValue          decimal.Decimal      `json:"market_value"`
	UnrealizedProfitLoss decimal.Decimal      `json:"unrealized_profit_loss"`
	UnrealizedReturnPct  *decimal.Decimal     `json:"unrealized_return_pct"`
	RealizedProfitLoss   decimal.Decimal      `json:"realized_profit_loss"`
	TotalProfitLoss      decimal.Decimal      `json:"total_profit_loss"`
	Allocation           []AssetAllocation    `json:"allocation"`
	TopPortfolios        []DashboardPortfolio `json:"top_portfolios"`
}

// DashboardPortfolio is one of the largest portfolios by market value.
type DashboardPortfolio struct {
	UUID                 uuid.UUID        `json:"uuid"`
	PortfolioCode        *string          `json:"portfolio_code"`
	PortfolioName        *string          `json:"portfolio_name"`
	ClientName           *string          `json:"client_name"`
	MarketValue          decimal.Decimal  `json:"market_value"`
	UnrealizedProfitLoss decimal.Decimal  `json:"unrealized_profit_loss"`
	UnrealizedReturnPct  *decimal.Decimal `json:"unrealized_return_pct"`
	WeightPct            decimal.Decimal  `json:"weight_pct"` // share of the total market value
}

// DashboardFundsOf combines the per-asset-class rows, portfolio totals and the
// largest portfolios (sqlc Dashboard* queries) like PortfolioValuation does
// for one portfolio.
func DashboardFundsOf(totals sqlc.DashboardFundTotalsRow, alloc []sqlc.DashboardAllocationRow,
	top []sqlc.DashboardTopPortfoliosRow) DashboardFunds {
	rows := make([]sqlc.PortfolioAllocationsRow, len(alloc))
	for i, a := range alloc {
		rows[i] = sqlc.PortfolioAllocationsRow{AssetClass: a.AssetClass, Holdings: a.Holdings, CostValue: a.CostValue, MarketValue: a.MarketValue}
	}
	realized := totals.RealizedProfitLoss
	v, allocation := Valuate(sqlc.GetPortfolioByUUIDRow{RealizedProfitLoss: &realized}, rows)
	out := DashboardFunds{
		PortfolioCount: int(totals.PortfolioCount), ClientCount: int(totals.ClientCount), HoldingCount: v.HoldingCount,
		CostValue: v.CostValue, MarketValue: v.MarketValue, UnrealizedProfitLoss: v.UnrealizedProfitLoss,
		UnrealizedReturnPct: v.UnrealizedReturnPct, RealizedProfitLoss: v.RealizedProfitLoss, TotalProfitLoss: v.TotalProfitLoss,
		Allocation: allocation, TopPortfolios: make([]DashboardPortfolio, len(top)),
	}
	for i, p := range top {
		out.TopPortfolios[i] = DashboardPortfolio{UUID: p.Uuid, PortfolioCode: p.PortfolioCode, PortfolioName: p.PortfolioName,
			ClientName: p.ClientName, MarketValue: p.MarketValue, UnrealizedProfitLoss: p.UnrealizedProfitLoss,
			UnrealizedReturnPct: pct(p.UnrealizedProfitLoss, p.ProfitLossCost), WeightPct: decimal.Zero}
		if w := pct(p.MarketValue, v.MarketValue); w != nil {
			out.TopPortfolios[i].WeightPct = *w
		}
	}
	return out
}

// ---------------------------------------------------------------- deposito

// Maturity windows of the dashboard, in days from AsOf.
const (
	MaturityWeeks    = 13 // ~90 days of weekly buckets
	MaturityListDays = 90
	MaturityListSize = 10
)

// DashboardAmount is a count of placements and their total allocation.
type DashboardAmount struct {
	Count int             `json:"count"`
	Value decimal.Decimal `json:"value"`
}

func (a *DashboardAmount) add(v decimal.Decimal) {
	a.Count++
	a.Value = a.Value.Add(v)
}

// DashboardWeek is the placements maturing in the 7 days from WeekStart.
type DashboardWeek struct {
	WeekStart httpx.Date `json:"week_start"`
	DashboardAmount
}

// DashboardPlacement is an open deposito placement maturing soon.
type DashboardPlacement struct {
	UUID                    uuid.UUID        `json:"uuid"`
	DepositoCode            *string          `json:"deposito_code"`
	DepositoName            *string          `json:"deposito_name"`
	BankName                *string          `json:"bank_name"`
	PortfolioUUID           uuid.UUID        `json:"portfolio_uuid"`
	PortfolioCode           *string          `json:"portfolio_code"`
	PortfolioName           *string          `json:"portfolio_name"`
	TotalDepositoAllocation decimal.Decimal  `json:"total_deposito_allocation"`
	NetInterestRate         *decimal.Decimal `json:"net_interest_rate"`
	PortfolioEndDate        httpx.Date       `json:"portfolio_end_date"`
	DaysLeft                int              `json:"days_left"`
}

// DashboardMaturities summarizes open placements (not rolled over, not ended)
// by how soon they mature.
type DashboardMaturities struct {
	Open     DashboardAmount      `json:"open"`
	Due7     DashboardAmount      `json:"due_7"`
	Due30    DashboardAmount      `json:"due_30"`
	Due90    DashboardAmount      `json:"due_90"`
	Weekly   []DashboardWeek      `json:"weekly"`
	Upcoming []DashboardPlacement `json:"upcoming"` // soonest first, within MaturityListDays
}

// daysBetween counts calendar days from a to b (DATE values, UTC midnight).
func daysBetween(a, b time.Time) int {
	return int(b.Sub(a).Hours() / 24)
}

// DashboardMaturitiesOf groups open placements (sorted by end date) relative to today.
func DashboardMaturitiesOf(rows []sqlc.DashboardOpenPlacementsRow, today time.Time) DashboardMaturities {
	out := DashboardMaturities{Weekly: make([]DashboardWeek, MaturityWeeks), Upcoming: []DashboardPlacement{}}
	for i := range out.Weekly {
		out.Weekly[i].WeekStart = httpx.Date(today.AddDate(0, 0, 7*i))
	}
	for _, r := range rows {
		out.Open.add(r.TotalDepositoAllocation)
		if r.PortfolioEndDate == nil {
			continue
		}
		days := daysBetween(today, *r.PortfolioEndDate)
		for _, w := range []struct {
			limit int
			acc   *DashboardAmount
		}{{7, &out.Due7}, {30, &out.Due30}, {90, &out.Due90}} {
			if days <= w.limit {
				w.acc.add(r.TotalDepositoAllocation)
			}
		}
		if week := days / 7; week < MaturityWeeks {
			out.Weekly[week].add(r.TotalDepositoAllocation)
		}
		if days <= MaturityListDays && len(out.Upcoming) < MaturityListSize {
			out.Upcoming = append(out.Upcoming, DashboardPlacement{UUID: r.Uuid, DepositoCode: r.DepositoCode,
				DepositoName: r.DepositoName, BankName: r.BankName, PortfolioUUID: r.PortfolioUuid,
				PortfolioCode: r.PortfolioCode, PortfolioName: r.PortfolioName,
				TotalDepositoAllocation: r.TotalDepositoAllocation, NetInterestRate: r.NetInterestRate,
				PortfolioEndDate: httpx.Date(*r.PortfolioEndDate), DaysLeft: days})
		}
	}
	return out
}

// ---------------------------------------------------------------- deret waktu

// DashboardPoint is one closing value of a series.
type DashboardPoint struct {
	Date  httpx.Date      `json:"date"`
	Value decimal.Decimal `json:"value"`
}

// SeriesChange describes the end of a series (oldest point first).
type SeriesChange struct {
	LastValue       *decimal.Decimal `json:"last_value"`
	LastDate        *httpx.Date      `json:"last_date"`
	DayChangePct    *decimal.Decimal `json:"day_change_pct"`    // last vs previous point
	PeriodChangePct *decimal.Decimal `json:"period_change_pct"` // last vs first point
}

func seriesChange(points []DashboardPoint) SeriesChange {
	if len(points) == 0 {
		return SeriesChange{}
	}
	first, last := points[0], points[len(points)-1]
	out := SeriesChange{LastValue: &last.Value, LastDate: &last.Date}
	if len(points) > 1 {
		prev := points[len(points)-2]
		out.DayChangePct = pct(last.Value.Sub(prev.Value), prev.Value)
		out.PeriodChangePct = pct(last.Value.Sub(first.Value), first.Value)
	}
	return out
}

// lastPoints keeps the newest n points of an ascending series.
func lastPoints(points []DashboardPoint, n int) []DashboardPoint {
	if len(points) > n {
		return points[len(points)-n:]
	}
	return points
}

// Series lengths of the dashboard charts.
const (
	MainIndexPoints  = 100 // first index: the large chart
	OtherIndexPoints = 30  // other indices and mutual funds: sparklines
	IndexCount       = 4
)

// DashboardIndex is a market index with its recent closing values.
type DashboardIndex struct {
	UUID        uuid.UUID `json:"uuid"`
	IndicesCode *string   `json:"indices_code"`
	IndicesName *string   `json:"indices_name"`
	SeriesChange
	Series []DashboardPoint `json:"series"`
}

// DashboardIndicesOf attaches the series to each index; the first index (the
// main chart) keeps MainIndexPoints points, the others OtherIndexPoints.
func DashboardIndicesOf(indices []sqlc.DashboardIndicesRow, series []sqlc.DashboardIndexSeriesRow) []DashboardIndex {
	byIndex := map[int64][]DashboardPoint{}
	for _, s := range series {
		byIndex[s.IndicesID] = append(byIndex[s.IndicesID], DashboardPoint{Date: httpx.Date(s.ClosingDate), Value: s.ClosingValue})
	}
	out := make([]DashboardIndex, len(indices))
	for i, ix := range indices {
		n := OtherIndexPoints
		if i == 0 {
			n = MainIndexPoints
		}
		points := lastPoints(byIndex[ix.ID], n)
		if points == nil {
			points = []DashboardPoint{}
		}
		out[i] = DashboardIndex{UUID: ix.Uuid, IndicesCode: ix.IndicesCode, IndicesName: ix.IndicesName,
			SeriesChange: seriesChange(points), Series: points}
	}
	return out
}

// DashboardMutualFund is a mutual fund with its recent NAV.
type DashboardMutualFund struct {
	UUID                  uuid.UUID        `json:"uuid"`
	MutualFundCode        *string          `json:"mutual_fund_code"`
	MutualFundName        *string          `json:"mutual_fund_name"`
	InvestmentManagerName *string          `json:"investment_manager_name"`
	TotalFundValue        *decimal.Decimal `json:"total_fund_value"`
	SeriesChange
	Series []DashboardPoint `json:"series"` // empty without mutual_fund_history:read
}

// DashboardMutualFundsOf attaches NAV series; without series the last NAV
// comes from the mutual fund row itself.
func DashboardMutualFundsOf(funds []sqlc.DashboardMutualFundsRow, series []sqlc.DashboardNavSeriesRow) []DashboardMutualFund {
	byFund := map[int64][]DashboardPoint{}
	for _, s := range series {
		byFund[s.MutualFundID] = append(byFund[s.MutualFundID], DashboardPoint{Date: httpx.Date(s.ClosingDate), Value: s.NetAssetValue})
	}
	out := make([]DashboardMutualFund, len(funds))
	for i, f := range funds {
		points := byFund[f.ID]
		if points == nil {
			points = []DashboardPoint{}
		}
		change := seriesChange(points)
		if len(points) == 0 {
			change = SeriesChange{LastValue: f.NetAssetValue, LastDate: httpx.DateOf(f.LatestUpdateDate)}
		}
		out[i] = DashboardMutualFund{UUID: f.Uuid, MutualFundCode: f.MutualFundCode, MutualFundName: f.MutualFundName,
			InvestmentManagerName: f.InvestmentManagerName, TotalFundValue: f.TotalFundValue, SeriesChange: change, Series: points}
	}
	return out
}

// ---------------------------------------------------------------- saham

// StockMoveCount is the number of gainers and losers listed.
const StockMoveCount = 5

// DashboardStockMove is the change of a stock's latest close against its previous close.
type DashboardStockMove struct {
	UUID          uuid.UUID       `json:"uuid"`
	StockCode     *string         `json:"stock_code"`
	StockName     *string         `json:"stock_name"`
	ClosingPrice  decimal.Decimal `json:"closing_price"`
	PreviousPrice decimal.Decimal `json:"previous_price"`
	PreviousDate  httpx.Date      `json:"previous_date"`
	ChangePct     decimal.Decimal `json:"change_pct"`
}

// DashboardStockMoves is the market breadth of the latest trading date.
type DashboardStockMoves struct {
	Date      *httpx.Date          `json:"date"` // latest trading date; null without prices
	Advancing int                  `json:"advancing"`
	Declining int                  `json:"declining"`
	Unchanged int                  `json:"unchanged"`
	Gainers   []DashboardStockMove `json:"gainers"` // largest rise first
	Losers    []DashboardStockMove `json:"losers"`  // largest fall first
}

// DashboardStockMovesOf splits moves (sorted by change, rise first) into
// breadth counts and the top gainers/losers.
func DashboardStockMovesOf(rows []sqlc.DashboardStockMovesRow) DashboardStockMoves {
	out := DashboardStockMoves{Gainers: []DashboardStockMove{}, Losers: []DashboardStockMove{}}
	move := func(r sqlc.DashboardStockMovesRow) DashboardStockMove {
		return DashboardStockMove{UUID: r.Uuid, StockCode: r.StockCode, StockName: r.StockName, ClosingPrice: r.ClosingPrice,
			PreviousPrice: r.PreviousPrice, PreviousDate: httpx.Date(r.PreviousDate), ChangePct: r.ChangePct}
	}
	for _, r := range rows {
		switch r.ChangePct.Sign() {
		case 1:
			out.Advancing++
			if len(out.Gainers) < StockMoveCount {
				out.Gainers = append(out.Gainers, move(r))
			}
		case -1:
			out.Declining++
		default:
			out.Unchanged++
		}
	}
	for i := len(rows) - 1; i >= 0 && len(out.Losers) < StockMoveCount; i-- {
		if rows[i].ChangePct.Sign() < 0 {
			out.Losers = append(out.Losers, move(rows[i]))
		}
	}
	if len(rows) > 0 {
		out.Date = httpx.DateOf(&rows[0].ClosingDate)
	}
	return out
}

// ---------------------------------------------------------------- deposito & kesegaran data

// DashboardDepositoRate is a deposito product with its latest interest rate.
type DashboardDepositoRate struct {
	UUID               uuid.UUID       `json:"uuid"`
	DepositoCode       *string         `json:"deposito_code"`
	DepositoName       *string         `json:"deposito_name"`
	BankName           *string         `json:"bank_name"`
	Tenor              *int32          `json:"tenor"`
	LatestInterestRate decimal.Decimal `json:"latest_interest_rate"`
}

func DashboardDepositoRates(rows []sqlc.DashboardDepositoRatesRow) []DashboardDepositoRate {
	out := make([]DashboardDepositoRate, len(rows))
	for i, r := range rows {
		out[i] = DashboardDepositoRate{UUID: r.Uuid, DepositoCode: r.DepositoCode, DepositoName: r.DepositoName,
			BankName: r.BankName, Tenor: r.Tenor, LatestInterestRate: r.LatestInterestRate}
	}
	return out
}

// StaleAfterDays is the age (calendar days) after which market data is
// flagged: a weekend plus one holiday.
const StaleAfterDays = 4

// DataSources are the market data feeding valuation, in display order; the
// key is the history table (its read permission gates the row).
var DataSources = []struct{ Table, Label string }{
	{"stock_history", "Harga saham"},
	{"indices_history", "Nilai indeks"},
	{"mutual_fund_history", "NAV reksa dana"},
	{"deposito_interest_history", "Suku bunga deposito"},
}

// DashboardDataDate is the latest date of one market data source.
type DashboardDataDate struct {
	Source     string      `json:"source"`
	Label      string      `json:"label"`
	LatestDate *httpx.Date `json:"latest_date"` // null: no data yet
	DaysOld    *int        `json:"days_old"`
	Stale      bool        `json:"stale"` // older than StaleAfterDays
}

// DashboardDataDatesOf lists the allowed sources with their latest dates.
func DashboardDataDatesOf(rows []sqlc.DashboardDataDatesRow, today time.Time, allowed func(table string) bool) []DashboardDataDate {
	latest := map[string]time.Time{}
	for _, r := range rows {
		latest[r.Source] = r.LatestDate
	}
	out := []DashboardDataDate{}
	for _, s := range DataSources {
		if !allowed(s.Table) {
			continue
		}
		d := DashboardDataDate{Source: s.Table, Label: s.Label}
		if t, ok := latest[s.Table]; ok {
			age := max(0, daysBetween(t, today))
			d.LatestDate, d.DaysOld, d.Stale = httpx.DateOf(&t), &age, age > StaleAfterDays
		}
		out = append(out, d)
	}
	return out
}
