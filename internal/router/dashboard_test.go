package router

import (
	"context"
	"testing"
)

// TestDashboard covers GET /dashboard: every section computed from real rows,
// sections hidden without their read permission, and the client scope of
// portfolios and placements.
func TestDashboard(t *testing.T) {
	e := setup(t)
	admin, _ := e.login("admin", adminPassword)
	b := setupBooks(e, admin)
	ctx := context.Background()

	// Stock: 1000 BBCA shares at 1000 + 0.15% fee, then closes 1000 → 1200 (+20%).
	buy := e.create(admin, "/stock-trades", map[string]any{"portfolio_uuid": b.portfolio, "stock_uuid": b.stock,
		"broker_uuid": b.broker, "trade_type_uuid": b.buy, "stock_trade_date": "2026-11-10", "price": "1000", "quantity_lot": "10"})
	e.act(admin, "/stock-trades/"+buy["uuid"].(string), "settle", 200)
	tlkm := e.create(admin, "/stocks", map[string]any{"stock_name": "Telkom", "stock_code": "TLKM"})["uuid"].(string)
	for _, h := range []struct{ stock, date, price string }{
		{b.stock, "2026-11-14", "1000"}, {tlkm, "2026-11-14", "3000"},
		{b.stock, "2026-11-15", "1200"}, {tlkm, "2026-11-15", "2850"},
	} {
		e.create(admin, "/stock-histories", map[string]any{"stock_uuid": h.stock, "closing_date": h.date, "closing_price": h.price})
	}

	// Indices: IHSG is the main chart even though LQ45 sorts first by code.
	lq := e.create(admin, "/indices", map[string]any{"indices_name": "LQ45", "indices_code": "LQ45"})["uuid"].(string)
	ihsg := e.create(admin, "/indices", map[string]any{"indices_name": "Composite", "indices_code": "IHSG"})["uuid"].(string)
	for _, h := range [][2]string{{"2026-11-13", "7000"}, {"2026-11-14", "7100"}, {"2026-11-15", "7350"}} {
		e.create(admin, "/indices-histories", map[string]any{"indices_uuid": ihsg, "closing_date": h[0], "closing_value": h[1]})
	}
	e.create(admin, "/indices-histories", map[string]any{"indices_uuid": lq, "closing_date": "2026-11-15", "closing_value": "950"})

	// Mutual fund NAV 1500 (setupBooks, 1 Nov) → 1650.
	e.create(admin, "/mutual-fund-histories", map[string]any{"mutual_fund_uuid": b.fund, "closing_date": "2026-11-20", "net_asset_value": "1650"})

	// Deposito product with a rate; an open placement maturing in 10 days,
	// plus a closed one that is not counted.
	bank := e.create(admin, "/banks", map[string]any{"bank_name": "Bank BRI"})["uuid"].(string)
	depo := e.create(admin, "/depositos", map[string]any{"deposito_name": "Deposito 3 bln", "deposito_code": "BRI3", "bank_uuid": bank, "tenor": 3})["uuid"].(string)
	e.create(admin, "/deposito-interest-histories", map[string]any{"deposito_uuid": depo, "interest_rate": "5.25"})
	for _, q := range []string{
		`INSERT INTO deposito_portfolio (portfolio_id, deposito_id, total_deposito_allocation, net_interest_rate, portfolio_start_date, portfolio_end_date)
		 SELECT p.id, d.id, 10000000, 5.25, CURRENT_DATE - 80, CURRENT_DATE + 10 FROM portfolio p, deposito d WHERE p.uuid = $1 AND d.deposito_code = 'BRI3'`,
		`INSERT INTO deposito_portfolio (portfolio_id, total_deposito_allocation, portfolio_start_date, portfolio_end_date)
		 SELECT id, 7000000, '2020-01-01', '2020-12-31' FROM portfolio WHERE uuid = $1`,
	} {
		if _, err := e.pool.Exec(ctx, q, b.portfolio); err != nil {
			t.Fatal(err)
		}
	}

	d := e.expect(e.do("GET", "/api/v1/dashboard", admin, nil), 200, "dashboard").data()
	if d["as_of"] == nil || d["generated_at"] == nil {
		t.Fatalf("dashboard dates: %v", d)
	}

	f := d["funds"].(map[string]any)
	want := map[string]any{"portfolio_count": float64(1), "client_count": float64(1), "holding_count": float64(2),
		"cost_value": "11001500", "market_value": "11200000", "unrealized_profit_loss": "198500",
		"unrealized_return_pct": "19.8203", "realized_profit_loss": "0", "total_profit_loss": "198500"}
	for k, w := range want {
		if f[k] != w {
			t.Errorf("funds.%s = %v, want %v", k, f[k], w)
		}
	}
	alloc := f["allocation"].([]any)
	if len(alloc) != 2 || alloc[0].(map[string]any)["asset_class"] != "STOCK" || alloc[0].(map[string]any)["weight_pct"] != "10.7143" {
		t.Fatalf("allocation: %v", alloc)
	}
	top := f["top_portfolios"].([]any)
	if len(top) != 1 || top[0].(map[string]any)["uuid"] != b.portfolio || top[0].(map[string]any)["weight_pct"] != "100" ||
		top[0].(map[string]any)["client_name"] != "Dana Pensiun" {
		t.Fatalf("top portfolios: %v", top)
	}

	m := d["deposito_maturities"].(map[string]any)
	if m["open"].(map[string]any)["count"] != float64(1) || m["due_7"].(map[string]any)["count"] != float64(0) ||
		m["due_30"].(map[string]any)["value"] != "10000000" || len(m["weekly"].([]any)) != 13 {
		t.Fatalf("maturities: %v", m)
	}
	up := m["upcoming"].([]any)
	if len(up) != 1 || up[0].(map[string]any)["days_left"] != float64(10) || up[0].(map[string]any)["bank_name"] != "Bank BRI" ||
		up[0].(map[string]any)["portfolio_uuid"] != b.portfolio {
		t.Fatalf("upcoming placements: %v", up)
	}

	ix := d["indices"].([]any)
	main := ix[0].(map[string]any)
	if len(ix) != 2 || main["indices_code"] != "IHSG" || len(main["series"].([]any)) != 3 || main["last_value"] != "7350" ||
		main["period_change_pct"] != "5" || main["day_change_pct"] != "3.5211" {
		t.Fatalf("indices: %v", ix)
	}
	if lq45 := ix[1].(map[string]any); lq45["last_value"] != "950" || lq45["period_change_pct"] != nil {
		t.Fatalf("second index: %v", lq45)
	}

	sm := d["stock_moves"].(map[string]any)
	gain, loss := sm["gainers"].([]any), sm["losers"].([]any)
	if sm["date"] != "2026-11-15" || sm["advancing"] != float64(1) || sm["declining"] != float64(1) || len(gain) != 1 || len(loss) != 1 ||
		gain[0].(map[string]any)["stock_code"] != "BBCA" || gain[0].(map[string]any)["change_pct"] != "20" ||
		loss[0].(map[string]any)["stock_code"] != "TLKM" || loss[0].(map[string]any)["change_pct"] != "-5" {
		t.Fatalf("stock moves: %v", sm)
	}

	mf := d["mutual_funds"].([]any)
	if len(mf) != 1 || mf[0].(map[string]any)["last_value"] != "1650" || mf[0].(map[string]any)["period_change_pct"] != "10" ||
		len(mf[0].(map[string]any)["series"].([]any)) != 2 {
		t.Fatalf("mutual funds: %v", mf)
	}
	rates := d["deposito_rates"].([]any)
	if len(rates) != 1 || rates[0].(map[string]any)["latest_interest_rate"] != "5.25" || rates[0].(map[string]any)["bank_name"] != "Bank BRI" {
		t.Fatalf("deposito rates: %v", rates)
	}
	dates := d["data_dates"].([]any)
	if len(dates) != 4 || dates[0].(map[string]any)["latest_date"] != "2026-11-15" || dates[2].(map[string]any)["latest_date"] != "2026-11-20" ||
		dates[3].(map[string]any)["latest_date"] == nil {
		t.Fatalf("data dates: %v", dates)
	}

	e.expect(e.do("GET", "/api/v1/dashboard?page=1", admin, nil), 422, "unknown parameter")
	e.expect(e.do("GET", "/api/v1/dashboard", "", nil), 401, "without session")

	// Another client's user: portfolios and placements are scoped away, and
	// sections without their read permission are null.
	other := e.create(admin, "/clients", map[string]any{"client_name": "Lain", "client_code": "OTH"})["uuid"].(string)
	outsider := e.userWith(admin, "DASH", "dash.lain", "Outsider-Pass-1", other,
		"portfolio:read", "deposito_portfolio:read", "indices:read", "deposito:read")
	o := e.expect(e.do("GET", "/api/v1/dashboard", outsider, nil), 200, "outsider dashboard").data()
	of := o["funds"].(map[string]any)
	if of["portfolio_count"] != float64(0) || of["market_value"] != "0" || len(of["top_portfolios"].([]any)) != 0 ||
		len(of["allocation"].([]any)) != 0 || of["unrealized_return_pct"] != nil {
		t.Fatalf("outsider funds: %v", of)
	}
	if om := o["deposito_maturities"].(map[string]any); om["open"].(map[string]any)["count"] != float64(0) || len(om["upcoming"].([]any)) != 0 {
		t.Fatalf("outsider maturities: %v", om)
	}
	for _, k := range []string{"indices", "stock_moves", "mutual_funds", "data_dates"} {
		if o[k] != nil {
			t.Errorf("outsider %s = %v, want null", k, o[k])
		}
	}
	if len(o["deposito_rates"].([]any)) != 1 {
		t.Fatalf("market data is global: %v", o["deposito_rates"])
	}
}
