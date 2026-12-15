package devseed

import (
	"context"
	"net/http"
	"testing"
	"time"

	"pfm-backend/internal/config"
	"pfm-backend/internal/platform/database"
	"pfm-backend/internal/platform/security"
	"pfm-backend/internal/testutil"
)

// TestRun seeds twice (the second run adds nothing) and checks that the demo
// accounts behave as documented: roles, client isolation and maker-checker.
func TestRun(t *testing.T) {
	pools := testutil.NewPools(t)
	ctx := context.Background()
	cfg := config.Config{AppEnv: "test", JWTIssuer: "pfm", JWTAudience: "pfm-api", JWTAccessTTL: 15 * time.Minute,
		JWTRefreshTTL: time.Hour, ActivationKeyTTL: time.Hour, PasswordResetTTL: 30 * time.Minute, LoginMaxAttempts: 5,
		LoginLockFor: 15 * time.Minute, RequestTimeout: 30 * time.Second, S3PresignTTL: 5 * time.Minute}
	opt := Options{Hasher: security.NewPasswordHasher(security.Argon2Params{MemoryKiB: 8 * 1024, Iterations: 1, Parallelism: 1, SaltLen: 16, KeyLen: 32})}
	count := func(q string) int {
		var n int
		if err := pools.Core.QueryRow(ctx, q).Scan(&n); err != nil {
			t.Fatal(q, err)
		}
		return n
	}
	for run := 1; run <= 2; run++ {
		if err := Run(ctx, cfg, pools, opt); err != nil {
			t.Fatalf("run %d: %v", run, err)
		}
	}
	if n := count("SELECT count(*) FROM stock_trade"); n != 5 {
		t.Fatalf("stock trades = %d (second run must not add any)", n)
	}
	if n := count("SELECT count(*) FROM stock_trade WHERE stock_trade_status = 1"); n != 4 {
		t.Fatalf("settled stock trades = %d", n)
	}
	if n := count("SELECT count(*) FROM finance_transaction WHERE stock_trade_id IS NOT NULL"); n != 4 {
		t.Fatalf("stock trade journals = %d", n)
	}

	// Check the accounts through the API, as a tester would.
	app := testApp(t, ctx, cfg, pools, opt)
	tok := map[string]string{}
	for _, u := range Users[1:] {
		tok[u.Username] = app.login(t, u.Username)
	}
	portfolios := func(user string) int {
		return len(app.get(t, tok[user], "/portfolios", http.StatusOK).body["data"].([]any))
	}
	if a, b, all := portfolios("demo.client.a"), portfolios("demo.client.b"), portfolios("demo.fm"); a != 1 || b != 1 || all != 2 {
		t.Fatalf("visible portfolios: client A %d, client B %d, fund manager %d", a, b, all)
	}
	app.get(t, tok["demo.member"], "/portfolios", http.StatusForbidden)
	app.get(t, tok["demo.viewer.a"], "/portfolios", http.StatusOK)
	app.get(t, tok["demo.fm"], "/users", http.StatusForbidden)

	var draft string
	if err := pools.Core.QueryRow(ctx, "SELECT uuid::text FROM stock_trade WHERE stock_trade_status = 0").Scan(&draft); err != nil {
		t.Fatal(err)
	}
	app.action(t, tok["demo.fm"], "/stock-trades/"+draft, "settle", http.StatusForbidden)       // maker only
	app.action(t, tok["demo.client.b"], "/stock-trades/"+draft, "settle", http.StatusForbidden) // no settle permission
	app.action(t, tok["demo.spv"], "/stock-trades/"+draft, "settle", http.StatusOK)             // checker
	var settlement string
	if err := pools.Core.QueryRow(ctx, "SELECT uuid::text FROM cash_settlement WHERE cash_settlement_status = 0").Scan(&settlement); err != nil {
		t.Fatal(err)
	}
	app.action(t, tok["demo.spv"], "/cash-settlements/"+settlement, "approve", http.StatusOK)
}

type testClient struct {
	s     *seeder
	admin string
}

func testApp(t *testing.T, ctx context.Context, cfg config.Config, pools database.Pools, opt Options) testClient {
	t.Helper()
	if opt.Password == "" {
		opt.Password = DefaultPassword
	}
	s, cleanup, err := newSeeder(ctx, cfg, pools, opt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cleanup)
	c := testClient{s: s}
	c.admin = c.login(t, "demo.admin")
	return c
}

func (c testClient) login(t *testing.T, user string) string {
	t.Helper()
	tok, err := c.s.login(user)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func (c testClient) get(t *testing.T, token, path string, want int) reply {
	t.Helper()
	r, err := c.s.call(http.MethodGet, path, token, nil, want)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// action runs a workflow step; the ETag is read as admin so a missing
// permission shows up as 403 on the step itself.
func (c testClient) action(t *testing.T, token, path, step string, want int) {
	t.Helper()
	r := c.get(t, c.admin, path, http.StatusOK)
	if _, err := c.s.call(http.MethodPost, path+"/"+step, token, map[string]any{}, want, "If-Match", r.etag); err != nil {
		t.Fatal(err)
	}
}
