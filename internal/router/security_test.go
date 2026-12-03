package router

import (
	"testing"
	"time"
)

// A trade of one client never prices another client's holdings: the last
// settled trade is the fallback price of crypto (and stocks without a closing
// price) within the client only, and trades cannot be dated in the future.
func TestTradePriceStaysWithinClient(t *testing.T) {
	e := setup(t)
	admin, _ := e.login("admin", adminPassword)
	b := setupBooks(e, admin) // portfolio of client A
	mk := func(path string, body map[string]any) string { return e.create(admin, path, body)["uuid"].(string) }
	clientB := mk("/clients", map[string]any{"client_name": "Dana Pensiun B", "client_code": "DPB"})
	portB := mk("/portfolios", map[string]any{"portfolio_name": "Fund B", "portfolio_code": "FB", "client_uuid": clientB})
	crypto := e.systemID("asset_class", "CRYPTO")
	mk("/asset-class-finance-accounts", map[string]any{"portfolio_uuid": portB, "asset_class_uuid": crypto,
		"buy_account_uuid": b.cryptoAcc, "capital_gain_account_uuid": b.gain, "capital_loss_account_uuid": b.loss})
	for _, tt := range []string{b.buy, b.sell} {
		mk("/portfolio-accounting-structures", map[string]any{"portfolio_uuid": portB, "asset_class_uuid": crypto,
			"trade_type_uuid": tt, "finance_account_uuid": b.cash})
	}
	buy := func(portfolio, date, price, qty string) resp {
		return e.do("POST", "/api/v1/crypto-trades", admin, map[string]any{"portfolio_uuid": portfolio, "crypto_uuid": b.crypto,
			"trade_type_uuid": b.buy, "trade_date": date, "price": price, "quantity": qty})
	}
	lastPrice := func(portfolio string) string {
		return e.scalar(t, `SELECT h.last_price::text FROM portfolio_holding h JOIN portfolio p ON p.id = h.portfolio_id
			WHERE p.uuid = $1 AND h.asset_class = 'CRYPTO'`, portfolio)
	}
	unrealized := func(portfolio string) string {
		return e.scalar(t, "SELECT COALESCE(unrealized_profit_loss, 0)::text FROM portfolio WHERE uuid = $1", portfolio)
	}

	tb := e.expect(buy(portB, "2026-11-03", "100", "1"), 201, "client B buys").data()
	e.act(admin, "/crypto-trades/"+tb["uuid"].(string), "settle", 200)
	if p := lastPrice(portB); p != "100" {
		t.Fatalf("client B price = %s", p)
	}

	// Client A settles a dust trade at an absurd price, dated later than B's.
	today := time.Now().UTC().Format(time.DateOnly)
	ta := e.expect(buy(b.portfolio, today, "1000000000000000", "0.00000001"), 201, "client A buys").data()
	e.act(admin, "/crypto-trades/"+ta["uuid"].(string), "settle", 200)
	if p := lastPrice(b.portfolio); p != "1000000000000000" {
		t.Fatalf("client A's own price = %s", p)
	}
	if p := lastPrice(portB); p != "100" {
		t.Fatalf("client A's trade priced client B's holding: %s", p)
	}
	if u := unrealized(portB); u != "0" {
		t.Fatalf("client B unrealized p/l = %s", u)
	}

	future := time.Now().UTC().AddDate(0, 0, 2).Format(time.DateOnly)
	if got := errorFields(e.expect(buy(b.portfolio, future, "1", "1"), 422, "future crypto trade")); len(got) != 1 || got[0] != "trade_date:not_future" {
		t.Fatalf("future crypto trade: %v", got)
	}
	e.expect(buy(b.portfolio, "9999-12-31", "1", "1"), 422, "far-future crypto trade")
	e.expect(buy(b.portfolio, time.Now().UTC().AddDate(0, 0, 1).Format(time.DateOnly), "1", "1"), 201, "tomorrow in UTC+ zones")
	stock := e.do("POST", "/api/v1/stock-trades", admin, map[string]any{"portfolio_uuid": b.portfolio, "stock_uuid": b.stock,
		"broker_uuid": b.broker, "trade_type_uuid": b.buy, "stock_trade_date": future, "price": "1000", "quantity_lot": "1"})
	if got := errorFields(e.expect(stock, 422, "future stock trade")); len(got) != 1 || got[0] != "stock_trade_date:not_future" {
		t.Fatalf("future stock trade: %v", got)
	}
}

// A cash settlement links only a member and a position of its own client:
// approval posts the journal to the position's portfolio.
func TestCashSettlementStaysWithinClient(t *testing.T) {
	e := setup(t)
	admin, _ := e.login("admin", adminPassword)
	b := setupBooks(e, admin)
	st := e.create(admin, "/stock-trades", map[string]any{"portfolio_uuid": b.portfolio, "stock_uuid": b.stock,
		"broker_uuid": b.broker, "trade_type_uuid": b.buy, "stock_trade_date": "2026-11-10", "price": "1000", "quantity_lot": "1"})
	e.act(admin, "/stock-trades/"+st["uuid"].(string), "settle", 200)
	position := e.scalar(t, "SELECT uuid::text FROM stock_portfolio")
	other := e.create(admin, "/clients", map[string]any{"client_name": "Lain", "client_code": "LN"})["uuid"].(string)
	otherMember := e.create(admin, "/members", map[string]any{"member_name": "Peserta Lain", "client_uuid": other})["uuid"].(string)
	cat := e.create(admin, "/cash-settlement-categories", map[string]any{"cash_settlement_category_name": "Setoran",
		"cash_settlement_category_code": "IN", "inbound_settlement": true,
		"cash_settlement_account_uuid": b.cash, "cash_settlement_counter_account_uuid": b.counter})["uuid"]
	settle := func(fields map[string]any) resp {
		body := map[string]any{"cash_settlement_category_uuid": cat, "cash_settlement_value": "1000", "cash_settlement_subject": "Setoran"}
		for k, v := range fields {
			body[k] = v
		}
		return e.do("POST", "/api/v1/cash-settlements", admin, body)
	}
	for name, tc := range map[string]struct {
		fields map[string]any
		want   string
	}{
		"position of another client": {map[string]any{"client_uuid": other, "stock_portfolio_uuid": position}, "stock_portfolio_uuid:same_client"},
		"client position, no client": {map[string]any{"stock_portfolio_uuid": position}, "stock_portfolio_uuid:same_client"},
		"member of another client":   {map[string]any{"client_uuid": b.client, "member_uuid": otherMember}, "member_uuid:same_client"},
	} {
		if got := errorFields(e.expect(settle(tc.fields), 422, name)); len(got) != 1 || got[0] != tc.want {
			t.Fatalf("%s: %v", name, got)
		}
	}
	e.expect(settle(map[string]any{"client_uuid": b.client, "stock_portfolio_uuid": position}), 201, "own client's position")
}
