package dto

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"pfm-backend/internal/db/sqlc"
)

func day(s string) time.Time {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return t
}

func dec(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func TestDashboardFundsOf(t *testing.T) {
	code := "F1"
	f := DashboardFundsOf(
		sqlc.DashboardFundTotalsRow{PortfolioCount: 3, ClientCount: 2, RealizedProfitLoss: dec("50")},
		[]sqlc.DashboardAllocationRow{
			{AssetClass: AssetDeposito, Holdings: 1, CostValue: dec("300"), MarketValue: dec("300")},
			{AssetClass: AssetStock, Holdings: 2, CostValue: dec("100"), MarketValue: dec("120")},
		},
		[]sqlc.DashboardTopPortfoliosRow{{Uuid: uuid.New(), PortfolioCode: &code, CostValue: dec("400"), MarketValue: dec("420"),
			UnrealizedProfitLoss: dec("20"), ProfitLossCost: dec("100")}},
	)
	if f.PortfolioCount != 3 || f.ClientCount != 2 || f.HoldingCount != 3 || !f.MarketValue.Equal(dec("420")) ||
		!f.UnrealizedProfitLoss.Equal(dec("20")) || f.UnrealizedReturnPct.String() != "20" || !f.TotalProfitLoss.Equal(dec("70")) {
		t.Fatalf("funds: %+v", f)
	}
	// Allocation follows AssetClasses order whatever the row order.
	if len(f.Allocation) != 2 || f.Allocation[0].AssetClass != AssetStock || f.Allocation[1].WeightPct.String() != "71.4286" {
		t.Fatalf("allocation: %+v", f.Allocation)
	}
	if p := f.TopPortfolios[0]; p.WeightPct.String() != "100" || p.UnrealizedReturnPct.String() != "20" {
		t.Fatalf("top portfolio: %+v", p)
	}
	empty := DashboardFundsOf(sqlc.DashboardFundTotalsRow{}, nil, nil)
	if empty.UnrealizedReturnPct != nil || empty.Allocation == nil || empty.TopPortfolios == nil {
		t.Fatalf("empty funds must keep lists non-null: %+v", empty)
	}
}

func TestDashboardMaturitiesOf(t *testing.T) {
	today := day("2026-11-29")
	row := func(end string, value string) sqlc.DashboardOpenPlacementsRow {
		r := sqlc.DashboardOpenPlacementsRow{Uuid: uuid.New(), TotalDepositoAllocation: dec(value)}
		if end != "" {
			d := day(end)
			r.PortfolioEndDate = &d
		}
		return r
	}
	m := DashboardMaturitiesOf([]sqlc.DashboardOpenPlacementsRow{
		row("2026-11-29", "25"), row("2026-12-06", "40"), row("2026-12-24", "10"),
		row("2027-02-26", "5"), row("2027-06-01", "100"), row("", "7"),
	}, today)
	got := map[string]DashboardAmount{"open": m.Open, "7": m.Due7, "30": m.Due30, "90": m.Due90}
	want := map[string]string{"open": "6:187", "7": "2:65", "30": "3:75", "90": "4:80"}
	for k, w := range want {
		if g := got[k]; fmt.Sprintf("%d:%s", g.Count, g.Value) != w {
			t.Errorf("%s = %d:%s, want %s", k, g.Count, g.Value, w)
		}
	}
	if len(m.Weekly) != MaturityWeeks || m.Weekly[0].Count != 1 || m.Weekly[1].Count != 1 || !m.Weekly[1].Value.Equal(dec("40")) ||
		time.Time(m.Weekly[1].WeekStart) != day("2026-12-06") || m.Weekly[12].Count != 1 {
		t.Fatalf("weekly: %+v", m.Weekly)
	}
	if len(m.Upcoming) != 4 || m.Upcoming[0].DaysLeft != 0 || m.Upcoming[3].DaysLeft != 89 {
		t.Fatalf("upcoming: %+v", m.Upcoming)
	}
	if e := DashboardMaturitiesOf(nil, today); e.Upcoming == nil || e.Open.Count != 0 {
		t.Fatalf("empty maturities: %+v", e)
	}
}

func TestDashboardIndicesOf(t *testing.T) {
	var series []sqlc.DashboardIndexSeriesRow
	for i := range 120 {
		series = append(series, sqlc.DashboardIndexSeriesRow{IndicesID: 1, ClosingDate: day("2026-06-01").AddDate(0, 0, i),
			ClosingValue: decimal.NewFromInt(int64(1000 + i))})
	}
	for i := range 40 {
		series = append(series, sqlc.DashboardIndexSeriesRow{IndicesID: 2, ClosingDate: day("2026-10-01").AddDate(0, 0, i),
			ClosingValue: decimal.NewFromInt(int64(200 - i))})
	}
	out := DashboardIndicesOf([]sqlc.DashboardIndicesRow{{ID: 1}, {ID: 2}, {ID: 3}}, series)
	if len(out[0].Series) != MainIndexPoints || len(out[1].Series) != OtherIndexPoints || len(out[2].Series) != 0 {
		t.Fatalf("series lengths: %d %d %d", len(out[0].Series), len(out[1].Series), len(out[2].Series))
	}
	// Main: 1020 → 1119; last vs previous 1118.
	if out[0].LastValue.String() != "1119" || out[0].PeriodChangePct.String() != "9.7059" || out[0].DayChangePct.String() != "0.0894" {
		t.Fatalf("main change: %+v", out[0].SeriesChange)
	}
	if out[1].PeriodChangePct.Sign() >= 0 || out[2].LastValue != nil || out[2].Series == nil {
		t.Fatalf("others: %+v / %+v", out[1].SeriesChange, out[2])
	}
}

func TestDashboardMutualFundsOf(t *testing.T) {
	nav, date := dec("1500"), day("2026-11-20")
	out := DashboardMutualFundsOf([]sqlc.DashboardMutualFundsRow{{ID: 1, NetAssetValue: &nav, LatestUpdateDate: &date}, {ID: 2}},
		[]sqlc.DashboardNavSeriesRow{{MutualFundID: 2, ClosingDate: day("2026-11-19"), NetAssetValue: dec("100")},
			{MutualFundID: 2, ClosingDate: day("2026-11-20"), NetAssetValue: dec("110")}})
	// Without series the fund row gives the last NAV.
	if out[0].LastValue.String() != "1500" || out[0].PeriodChangePct != nil || len(out[0].Series) != 0 {
		t.Fatalf("fund without series: %+v", out[0])
	}
	if out[1].PeriodChangePct.String() != "10" || len(out[1].Series) != 2 {
		t.Fatalf("fund with series: %+v", out[1])
	}
}

func TestDashboardStockMovesOf(t *testing.T) {
	var rows []sqlc.DashboardStockMovesRow
	for _, c := range []string{"9", "7", "5", "3", "2", "1", "0", "0", "-1", "-4", "-6"} {
		code := "S" + c
		rows = append(rows, sqlc.DashboardStockMovesRow{Uuid: uuid.New(), StockCode: &code, ClosingDate: day("2026-11-27"), ChangePct: dec(c)})
	}
	m := DashboardStockMovesOf(rows)
	if m.Advancing != 6 || m.Declining != 3 || m.Unchanged != 2 || time.Time(*m.Date) != day("2026-11-27") {
		t.Fatalf("breadth: %+v", m)
	}
	codes := func(list []DashboardStockMove) string {
		var s []string
		for _, x := range list {
			s = append(s, *x.StockCode)
		}
		return strings.Join(s, ",")
	}
	if g, l := codes(m.Gainers), codes(m.Losers); g != "S9,S7,S5,S3,S2" || l != "S-6,S-4,S-1" {
		t.Fatalf("gainers %s losers %s", g, l)
	}
	if e := DashboardStockMovesOf(nil); e.Date != nil || e.Gainers == nil || e.Losers == nil {
		t.Fatalf("empty moves: %+v", e)
	}
}

func TestDashboardDataDatesOf(t *testing.T) {
	rows := []sqlc.DashboardDataDatesRow{{Source: "stock_history", LatestDate: day("2026-11-27")},
		{Source: "deposito_interest_history", LatestDate: day("2026-11-20")}}
	out := DashboardDataDatesOf(rows, day("2026-11-29"), func(table string) bool { return table != "indices_history" })
	b, _ := json.Marshal(out)
	want := `[{"source":"stock_history","label":"Harga saham","latest_date":"2026-11-27","days_old":2,"stale":false},` +
		`{"source":"mutual_fund_history","label":"NAV reksa dana","latest_date":null,"days_old":null,"stale":false},` +
		`{"source":"deposito_interest_history","label":"Suku bunga deposito","latest_date":"2026-11-20","days_old":9,"stale":true}]`
	if string(b) != want {
		t.Fatalf("data dates:\n%s\nwant\n%s", b, want)
	}
}
