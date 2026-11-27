package router

import (
	"context"
	"testing"

	"pfm-backend/internal/platform/database"
	"pfm-backend/internal/service"
)

// `migrate seed` provides the trade types and asset classes the program
// relies on; their code is fixed and they cannot be deleted, whatever the UI shows.
func TestSystemCodesAreSeededAndLocked(t *testing.T) {
	e := setup(t)
	admin, _ := e.login("admin", adminPassword)

	names := map[string]string{}
	for _, r := range items(e.expect(e.do("GET", "/api/v1/trade-types", admin, nil), 200, "trade types")) {
		names[r["trade_type_code"].(string)] = r["trade_type_name"].(string)
	}
	for _, r := range items(e.expect(e.do("GET", "/api/v1/asset-classes?per_page=100", admin, nil), 200, "asset classes")) {
		names[r["asset_class_code"].(string)] = r["asset_class_name"].(string)
	}
	want := map[string]string{"BUY": "Beli", "SELL": "Jual", "STOCK": "Saham", "MF-ASSET": "Reksa Dana", "CRYPTO": "Kripto",
		"BOND": "Obligasi", "DEPOSITO": "Deposito"}
	for code, name := range want {
		if names[code] != name {
			t.Errorf("seeded %s = %q, want %q", code, names[code], name)
		}
	}

	buyPath := "/trade-types/" + e.systemID("trade_type", "BUY")
	e.expect(e.do("PUT", "/api/v1"+buyPath, admin, map[string]any{"trade_type_name": "Beli", "trade_type_code": "BELI"},
		"If-Match", e.etag(admin, buyPath)), 409, "change system code")
	e.expect(e.do("PUT", "/api/v1"+buyPath, admin, map[string]any{"trade_type_name": "Pembelian", "trade_type_code": "BUY"},
		"If-Match", e.etag(admin, buyPath)), 200, "rename system row")
	e.expect(e.do("DELETE", "/api/v1"+buyPath, admin, nil, "If-Match", e.etag(admin, buyPath)), 409, "delete system row")
	e.expect(e.do("POST", "/api/v1/trade-types", admin, map[string]any{"trade_type_name": "Beli lagi", "trade_type_code": "BUY"}),
		409, "duplicate system code")

	stockPath := "/asset-classes/" + e.systemID("asset_class", "STOCK")
	e.expect(e.do("PUT", "/api/v1"+stockPath, admin, map[string]any{"asset_class_name": "Saham", "asset_class_code": "EQUITY"},
		"If-Match", e.etag(admin, stockPath)), 409, "change system asset class code")
	e.expect(e.do("DELETE", "/api/v1"+stockPath, admin, nil, "If-Match", e.etag(admin, stockPath)), 409, "delete system asset class")

	other := "/trade-types/" + e.create(admin, "/trade-types", map[string]any{"trade_type_name": "Transfer", "trade_type_code": "XFER"})["uuid"].(string)
	e.expect(e.do("DELETE", "/api/v1"+other, admin, nil, "If-Match", e.etag(admin, other)), 204, "delete own trade type")

	// Seeding again adds nothing and keeps edited names.
	added, err := service.SeedSystemCodes(context.Background(), database.NewTxManager(e.pool))
	if err != nil || added != 0 {
		t.Fatalf("second seed: added=%d err=%v", added, err)
	}
	if n := e.expect(e.do("GET", "/api/v1"+buyPath, admin, nil), 200, "buy").data()["trade_type_name"]; n != "Pembelian" {
		t.Fatalf("seed must not overwrite names: %v", n)
	}
}
