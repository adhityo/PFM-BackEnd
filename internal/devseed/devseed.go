// Package devseed fills a development database with demo users, roles and
// trading data so RBAC, client isolation, maker-checker and buy/sell flows can
// be tried right away (`make seed-demo`).
//
// Everything except the bootstrap admin goes through the real HTTP API
// in-process, so permissions, scope checks, journals and positions are
// produced by the same code as in production. Running it again only adds what
// is missing.
package devseed

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"pfm-backend/internal/apperr"
	"pfm-backend/internal/config"
	"pfm-backend/internal/model"
	"pfm-backend/internal/platform/auth"
	"pfm-backend/internal/platform/database"
	"pfm-backend/internal/platform/security"
	"pfm-backend/internal/platform/storage"
	"pfm-backend/internal/repository"
	"pfm-backend/internal/router"
	"pfm-backend/internal/service"
)

// DefaultPassword is the password of every demo user unless DEMO_PASSWORD is set.
const DefaultPassword = "Demo-Pfm-2026!" //nolint:gosec // demo data only; Run refuses outside development/test

// Client codes of the two demo tenants.
const (
	ClientA = "DEMO-A"
	ClientB = "DEMO-B"
)

// User is one demo account.
type User struct {
	Username, Role, Client, Purpose string
}

// Users are the demo accounts. Client is a client code; empty means global.
var Users = []User{
	{"demo.admin", auth.RoleAdmin, "", "semua akses (ADMIN)"},
	{"demo.fm", "FM", "", "fund manager global: buat/ubah trade & data portofolio (maker), tidak bisa settle"},
	{"demo.spv", "CSPV", "", "supervisor global: settle/cancel/reverse trade, approve cash settlement (checker)"},
	{"demo.client.a", "CLIENT-ADMIN", ClientA, "admin client A: buat trade & cash settlement hanya untuk client A"},
	{"demo.client.b", "CLIENT-ADMIN", ClientB, "admin client B: buat trade & cash settlement hanya untuk client B"},
	{"demo.viewer.a", "CLIENT-MNG", ClientA, "hanya baca data client A"},
	{"demo.member", "MEMBER", "", "role tanpa permission (semua endpoint bisnis 403)"},
}

// Options configures a run.
type Options struct {
	Password string // demo user password (default DefaultPassword)
	Hasher   *security.PasswordHasher
	Out      io.Writer // progress output (default discard)
	Today    time.Time // trade dates are relative to it (default now, UTC)
}

// Run seeds the databases. It refuses to run outside development and test.
func Run(ctx context.Context, cfg config.Config, pools database.Pools, opt Options) error {
	switch cfg.AppEnv {
	case "development", "test", "local":
	default:
		return fmt.Errorf("seed demo hanya untuk APP_ENV development/test (sekarang %q)", cfg.AppEnv)
	}
	if opt.Password == "" {
		opt.Password = DefaultPassword
	}
	if opt.Hasher == nil {
		opt.Hasher = security.NewPasswordHasher(security.DefaultArgon2Params)
	}
	if opt.Out == nil {
		opt.Out = io.Discard
	}
	if opt.Today.IsZero() {
		opt.Today = time.Now().UTC()
	}

	core, sec := database.NewTxManager(pools.Core), database.NewTxManager(pools.Security)
	if err := service.SyncCatalog(ctx, sec, repository.NewActionRepository(sec), repository.NewRoleRepository(sec), router.Catalog()); err != nil {
		return err
	}
	if err := repository.NewConfigurationRepository(core).Ensure(ctx); err != nil {
		return err
	}
	if _, err := service.SeedSystemCodes(ctx, core); err != nil {
		return err
	}
	if err := ensureAdmin(ctx, sec, opt); err != nil {
		return err
	}

	s, closeApp, err := newSeeder(ctx, cfg, pools, opt)
	if err != nil {
		return err
	}
	defer closeApp()
	return s.run()
}

// newSeeder builds the API in-process. No file uploads or document storage
// are needed; tokens are signed with a key that lives only for this run.
func newSeeder(ctx context.Context, cfg config.Config, pools database.Pools, opt Options) (*seeder, func(), error) {
	dir, err := os.MkdirTemp("", "pfm-seed-demo-")
	if err != nil {
		return nil, nil, err
	}
	images, err := storage.NewLocalImageStorage(dir)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, nil, err
	}
	cleanup := func() { _ = images.Close(); _ = os.RemoveAll(dir) }
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	cfg.RateLimitPerMinute = 1 << 20
	if cfg.FrontendBaseURL == "" {
		cfg.FrontendBaseURL = "http://localhost:3000"
	}
	app := router.New(router.Deps{Cfg: cfg, Log: slog.New(slog.DiscardHandler), Pools: pools, Images: images,
		Signer: security.NewJWTSigner(priv, cfg.JWTIssuer, cfg.JWTAudience, cfg.JWTAccessTTL), Hasher: opt.Hasher})
	return &seeder{ctx: ctx, app: app, pools: pools, opt: opt, ids: map[string]string{}}, cleanup, nil
}

// ensureAdmin creates demo.admin directly, as `migrate seed-admin` does: the
// API needs a logged-in admin to do everything else.
func ensureAdmin(ctx context.Context, sec *database.TxManager, opt Options) error {
	users, roles := repository.NewUserRepository(sec), repository.NewRoleRepository(sec)
	return sec.WithinTx(ctx, func(ctx context.Context) error {
		if _, err := users.CredentialByLogin(ctx, "demo.admin"); err == nil {
			return nil
		} else if !errors.Is(err, apperr.ErrNotFound) {
			return err
		}
		role, err := roles.UpsertByCode(ctx, auth.RoleAdmin, "ADMINISTRATOR", "system")
		if err != nil {
			return err
		}
		_, keyHash, err := security.NewOpaqueToken()
		if err != nil {
			return err
		}
		name := "Demo Admin"
		id, err := users.Create(ctx, model.NewUser{UUID: uuid.Must(uuid.NewV7()), Username: "demo.admin", Email: "demo.admin@pfm-demo.test",
			FirstName: &name, Status: model.StatusActive, RoleID: role.ID, ActivationKeyHash: keyHash,
			ActivationExpires: time.Now(), Actor: "seed-demo"})
		if err != nil {
			return err
		}
		hash, err := opt.Hasher.Hash(opt.Password)
		if err != nil {
			return err
		}
		return users.SetPassword(ctx, id, hash, "seed-demo")
	})
}

type seeder struct {
	ctx   context.Context
	app   *fiber.App
	pools database.Pools
	opt   Options
	admin string
	ids   map[string]string // named uuids (clients, accounts, instruments, ...)
}

func (s *seeder) logf(format string, args ...any) {
	_, _ = fmt.Fprintf(s.opt.Out, format+"\n", args...)
}

func (s *seeder) run() error {
	var err error
	if s.admin, err = s.login("demo.admin"); err != nil {
		return err
	}
	fresh, err := s.masterData()
	if err != nil {
		return err
	}
	if err := s.rolePermissions(); err != nil {
		return err
	}
	if err := s.users(); err != nil {
		return err
	}
	if fresh {
		if err := s.trades(); err != nil {
			return err
		}
	} else {
		s.logf("- portofolio demo sudah ada: trade tidak ditambah lagi")
	}
	s.logf("seed demo OK. Password semua user demo: %s", s.opt.Password)
	return nil
}

// --- HTTP ---------------------------------------------------------------------

type reply struct {
	status int
	etag   string
	body   map[string]any
	raw    []byte
}

func (r reply) data() map[string]any {
	d, _ := r.body["data"].(map[string]any)
	return d
}

func (s *seeder) call(method, path, token string, body any, want int, headers ...string) (reply, error) {
	var rd io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return reply{}, err
		}
		rd = bytes.NewReader(buf)
	}
	req := httptest.NewRequestWithContext(s.ctx, method, "/api/v1"+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := s.app.Test(req, fiber.TestConfig{Timeout: time.Minute})
	if err != nil {
		return reply{}, fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(res.Body)
	out := reply{status: res.StatusCode, etag: res.Header.Get(fiber.HeaderETag), raw: raw}
	_ = json.Unmarshal(raw, &out.body)
	if want != 0 && res.StatusCode != want {
		return out, fmt.Errorf("%s %s: status %d (diharapkan %d): %s", method, path, res.StatusCode, want, raw)
	}
	return out, nil
}

func (s *seeder) login(username string) (string, error) {
	r, err := s.call(http.MethodPost, "/auth/login", "", map[string]string{"login": username, "password": s.opt.Password}, http.StatusOK)
	if err != nil {
		return "", fmt.Errorf("login %s: %w", username, err)
	}
	return r.data()["access_token"].(string), nil
}

func (s *seeder) create(token, path string, body map[string]any) (map[string]any, error) {
	r, err := s.call(http.MethodPost, path, token, body, http.StatusCreated)
	if err != nil {
		return nil, err
	}
	return r.data(), nil
}

// act runs a workflow action (settle, approve, ...) with the current ETag.
func (s *seeder) act(token, path, action string) error {
	r, err := s.call(http.MethodGet, path, token, nil, http.StatusOK)
	if err != nil {
		return err
	}
	_, err = s.call(http.MethodPost, path+"/"+action, token, map[string]any{}, http.StatusOK, fiber.HeaderIfMatch, r.etag)
	return err
}

// --- lookups ------------------------------------------------------------------

// existing returns the uuid of the active row of table whose column equals
// value ("" when there is none). table and column are constants of this file.
func existing(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, table, column, value string) (string, error) {
	sql := fmt.Sprintf("SELECT uuid::text FROM %s WHERE %s = $1 AND deleted_at IS NULL LIMIT 1",
		pgx.Identifier{table}.Sanitize(), pgx.Identifier{column}.Sanitize())
	var id string
	err := q.QueryRow(ctx, sql, value).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// ensure reuses the row of table with column = value, or creates it through
// the API. It reports whether the row was created.
func (s *seeder) ensure(key, table, column, value, path string, body map[string]any) (bool, error) {
	id, err := existing(s.ctx, s.pools.Core, table, column, value)
	if err != nil {
		return false, err
	}
	if id != "" {
		s.ids[key] = id
		return false, nil
	}
	d, err := s.create(s.admin, path, body)
	if err != nil {
		return false, err
	}
	s.ids[key] = d["uuid"].(string)
	return true, nil
}

func (s *seeder) systemID(table, code string) (string, error) {
	var id string
	err := s.pools.Core.QueryRow(s.ctx, fmt.Sprintf("SELECT uuid::text FROM %s WHERE deleted_at IS NULL AND %s = $1",
		pgx.Identifier{table}.Sanitize(), pgx.Identifier{table + "_code"}.Sanitize()), code).Scan(&id)
	if err != nil {
		return "", fmt.Errorf("kode sistem %s %s: %w", table, code, err)
	}
	return id, nil
}

// day returns a date n days from Today (negative is the past).
func (s *seeder) day(n int) string { return s.opt.Today.AddDate(0, 0, n).Format(time.DateOnly) }

// --- master data ----------------------------------------------------------------

// masterData creates the shared chart of accounts, instruments with prices,
// two clients with one portfolio each and their account mapping. It reports
// whether client A's portfolio was created now (trades are added only then).
func (s *seeder) masterData() (bool, error) {
	type row struct {
		key, table, column, value, path string
		body                            map[string]any
	}
	accounts := []struct{ key, no, name string }{
		{"cash", "D-1100", "Demo Kas & Bank"}, {"stockAcc", "D-1200", "Demo Investasi Saham"},
		{"fundAcc", "D-1210", "Demo Investasi Reksa Dana"}, {"cryptoAcc", "D-1220", "Demo Investasi Kripto"},
		{"payable", "D-2100", "Demo Utang"}, {"gain", "D-4100", "Demo Laba Realisasi"},
		{"loss", "D-5100", "Demo Rugi Realisasi"}, {"fee", "D-5200", "Demo Biaya Transaksi"},
	}
	var rows []row
	for _, a := range accounts {
		rows = append(rows, row{a.key, "finance_account", "finance_account_number", a.no, "/finance-accounts",
			map[string]any{"finance_account_number": a.no, "finance_account_name": a.name}})
	}
	rows = append(rows,
		row{"clientA", "client", "client_code", ClientA, "/clients", map[string]any{"client_name": "Demo Dana Pensiun A", "client_code": ClientA}},
		row{"clientB", "client", "client_code", ClientB, "/clients", map[string]any{"client_name": "Demo Dana Pensiun B", "client_code": ClientB}},
		row{"broker", "broker", "broker_code", "DM", "/brokers", map[string]any{"broker_name": "Demo Sekuritas", "broker_code": "DM",
			"stock_buying_fee_percentage": "0.15", "stock_selling_fee_percentage": "0.25"}},
		row{"bbca", "stock", "stock_code", "BBCA", "/stocks", map[string]any{"stock_name": "Bank Central Asia", "stock_code": "BBCA"}},
		row{"tlkm", "stock", "stock_code", "TLKM", "/stocks", map[string]any{"stock_name": "Telkom Indonesia", "stock_code": "TLKM"}},
		row{"fund", "mutual_fund", "mutual_fund_code", "DEMO-RDS", "/mutual-funds", map[string]any{"mutual_fund_name": "Demo RD Saham", "mutual_fund_code": "DEMO-RDS"}},
		row{"btc", "crypto", "crypto_code", "BTC", "/cryptos", map[string]any{"crypto_name": "Bitcoin", "crypto_code": "BTC"}},
	)
	created := map[string]bool{}
	for _, r := range rows {
		ok, err := s.ensure(r.key, r.table, r.column, r.value, r.path, r.body)
		if err != nil {
			return false, err
		}
		created[r.key] = ok
	}
	// Closing prices only for instruments created here, so existing data keeps its history.
	// TLKM gets none: its holdings are priced from the client's last trade.
	if created["bbca"] {
		for _, h := range []struct {
			day   int
			price string
		}{{-10, "9800"}, {-3, "10100"}} {
			if _, err := s.create(s.admin, "/stock-histories", map[string]any{"stock_uuid": s.ids["bbca"], "closing_date": s.day(h.day), "closing_price": h.price}); err != nil {
				return false, err
			}
		}
	}
	if created["fund"] {
		for _, h := range []struct {
			day int
			nav string
		}{{-14, "1500"}, {-2, "1550"}} {
			if _, err := s.create(s.admin, "/mutual-fund-histories", map[string]any{"mutual_fund_uuid": s.ids["fund"], "closing_date": s.day(h.day), "net_asset_value": h.nav}); err != nil {
				return false, err
			}
		}
	}
	if _, err := s.ensure("category", "cash_settlement_category", "cash_settlement_category_code", "DEMO-IN", "/cash-settlement-categories",
		map[string]any{"cash_settlement_category_name": "Demo Setoran Iuran", "cash_settlement_category_code": "DEMO-IN", "inbound_settlement": true,
			"settlement_fee_percentage": "1", "cash_settlement_account_uuid": s.ids["cash"], "cash_settlement_counter_account_uuid": s.ids["payable"],
			"settlement_fee_account_uuid": s.ids["fee"]}); err != nil {
		return false, err
	}

	fresh := false
	for _, p := range []struct{ key, code, name, client string }{
		{"portA", "DEMO-A-EQ", "Demo Portofolio A", "clientA"}, {"portB", "DEMO-B-EQ", "Demo Portofolio B", "clientB"},
	} {
		ok, err := s.ensure(p.key, "portfolio", "portfolio_code", p.code, "/portfolios",
			map[string]any{"portfolio_name": p.name, "portfolio_code": p.code, "client_uuid": s.ids[p.client]})
		if err != nil {
			return false, err
		}
		if ok {
			if err := s.mapAccounts(s.ids[p.key]); err != nil {
				return false, err
			}
		}
		fresh = fresh || (ok && p.key == "portA")
	}
	s.logf("- master data: %d akun, 2 client (%s, %s), 2 portofolio, BBCA/TLKM/DEMO-RDS/BTC", len(accounts), ClientA, ClientB)
	return fresh, nil
}

// mapAccounts sets up the journal accounts of a portfolio for STOCK, MF-ASSET and CRYPTO.
func (s *seeder) mapAccounts(portfolio string) error {
	buy, err := s.systemID("trade_type", "BUY")
	if err != nil {
		return err
	}
	sell, err := s.systemID("trade_type", "SELL")
	if err != nil {
		return err
	}
	for code, asset := range map[string]string{"STOCK": "stockAcc", "MF-ASSET": "fundAcc", "CRYPTO": "cryptoAcc"} {
		ac, err := s.systemID("asset_class", code)
		if err != nil {
			return err
		}
		if _, err := s.create(s.admin, "/asset-class-finance-accounts", map[string]any{"portfolio_uuid": portfolio, "asset_class_uuid": ac,
			"buy_account_uuid": s.ids[asset], "capital_gain_account_uuid": s.ids["gain"], "capital_loss_account_uuid": s.ids["loss"]}); err != nil {
			return err
		}
		for _, tt := range []string{buy, sell} {
			if _, err := s.create(s.admin, "/portfolio-accounting-structures", map[string]any{"portfolio_uuid": portfolio,
				"asset_class_uuid": ac, "trade_type_uuid": tt, "finance_account_uuid": s.ids["cash"]}); err != nil {
				return err
			}
		}
	}
	return nil
}

// --- roles & users ------------------------------------------------------------

// noRead are permissions kept away from the demo business roles: security
// administration, raw files of everyone, unmasked PII and document rights.
var noRead = []string{"action", "app_user", "role", "role_action", "activity_log", "pii", "file_object",
	"document_authorization_table", "document_category_authorization_table"}

var (
	trades       = []string{"stock_trade", "mutual_fund_trade", "crypto_trade"}
	checkerSteps = []string{"settle", "cancel", "reverse", "approve"}
)

// RolePermissions computes the permission codes of each demo role from the catalog.
func RolePermissions(catalog []auth.Permission) map[string][]string {
	out := map[string][]string{}
	add := func(role string, codes ...string) { out[role] = append(out[role], codes...) }
	for _, p := range catalog {
		res, act, _ := strings.Cut(p.Code, ":")
		read := act == "read" && !slices.Contains(noRead, res)
		maker := slices.Contains(trades, res) && slices.Contains([]string{"create", "update", "delete"}, act)
		settlementMaker := res == "cash_settlement" && (act == "create" || act == "update")
		checker := (slices.Contains(trades, res) || res == "cash_settlement") && slices.Contains(checkerSteps, act)
		fmData := slices.Contains([]string{"portfolio", "portfolio_note", "stock_history", "mutual_fund_history", "crypto_trade_plan"}, res) &&
			slices.Contains([]string{"create", "update"}, act)
		if read {
			add("FM", p.Code)
			add("CSPV", p.Code)
			add("CLIENT-ADMIN", p.Code)
			add("CLIENT-MNG", p.Code)
		}
		if maker || settlementMaker {
			add("FM", p.Code)
			add("CLIENT-ADMIN", p.Code)
		}
		if fmData || p.Code == "finance_transaction:create" || p.Code == "file_object:create" {
			add("FM", p.Code)
		}
		if checker || p.Code == "finance_transaction:reverse" || p.Code == "activity_log:read" {
			add("CSPV", p.Code)
		}
	}
	return out
}

// rolePermissions grants the demo permission sets. A role that already has
// permissions is left alone, so manual RBAC setups are not overwritten.
func (s *seeder) rolePermissions() error {
	for role, codes := range RolePermissions(router.Catalog()) {
		var roleUUID string
		var granted int
		if err := s.pools.Security.QueryRow(s.ctx, `SELECT r.uuid::text, (SELECT count(*) FROM role_action ra WHERE ra.role_id = r.id)
			FROM role r WHERE r.role_code = $1 AND r.deleted_at IS NULL`, role).Scan(&roleUUID, &granted); err != nil {
			return fmt.Errorf("role %s: %w", role, err)
		}
		if granted > 0 {
			s.logf("- role %s sudah punya %d permission: tidak diubah", role, granted)
			continue
		}
		var ids []string
		rows, err := s.pools.Security.Query(s.ctx, "SELECT uuid::text FROM action WHERE action_code = ANY($1) AND deleted_at IS NULL", codes)
		if err != nil {
			return err
		}
		ids, err = pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		path := "/roles/" + roleUUID
		r, err := s.call(http.MethodGet, path, s.admin, nil, http.StatusOK)
		if err != nil {
			return err
		}
		if _, err := s.call(http.MethodPut, path+"/actions", s.admin, map[string]any{"action_uuids": ids}, http.StatusOK,
			fiber.HeaderIfMatch, r.etag); err != nil {
			return err
		}
		s.logf("- role %s: %d permission", role, len(ids))
	}
	return nil
}

// users creates and activates the demo accounts that do not exist yet.
func (s *seeder) users() error {
	for _, u := range Users {
		if u.Username == "demo.admin" {
			continue
		}
		var exists bool
		if err := s.pools.Security.QueryRow(s.ctx, "SELECT EXISTS (SELECT 1 FROM app_user WHERE username = $1 AND deleted_at IS NULL)",
			u.Username).Scan(&exists); err != nil {
			return err
		}
		if exists {
			continue
		}
		var roleUUID string
		if err := s.pools.Security.QueryRow(s.ctx, "SELECT uuid::text FROM role WHERE role_code = $1 AND deleted_at IS NULL", u.Role).Scan(&roleUUID); err != nil {
			return fmt.Errorf("role %s: %w", u.Role, err)
		}
		body := map[string]any{"username": u.Username, "email": u.Username + "@pfm-demo.test", "first_name": u.Username,
			"description": u.Purpose, "role_uuid": roleUUID, "status": "active", "is_supervisor": u.Role == "CSPV"}
		if u.Client != "" {
			body["client_uuid"] = s.ids[map[string]string{ClientA: "clientA", ClientB: "clientB"}[u.Client]]
		}
		d, err := s.create(s.admin, "/users", body)
		if err != nil {
			return err
		}
		key, _ := d["activation_key"].(string)
		if key == "" {
			return errors.New("kunci aktivasi tidak dikembalikan API (APP_ENV production?)")
		}
		if _, err := s.call(http.MethodPost, "/auth/activate", "", map[string]string{"activation_key": key, "new_password": s.opt.Password},
			http.StatusNoContent); err != nil {
			return err
		}
		s.logf("- user %s (%s): %s", u.Username, u.Role, u.Purpose)
	}
	return nil
}

// --- trades -------------------------------------------------------------------

// trades: client users create the drafts (maker), the supervisor settles
// them (checker). One draft trade and one draft cash settlement are left for
// trying the checker steps by hand.
func (s *seeder) trades() error {
	clientA, err := s.login("demo.client.a")
	if err != nil {
		return err
	}
	clientB, err := s.login("demo.client.b")
	if err != nil {
		return err
	}
	spv, err := s.login("demo.spv")
	if err != nil {
		return err
	}
	buy, err := s.systemID("trade_type", "BUY")
	if err != nil {
		return err
	}
	sell, err := s.systemID("trade_type", "SELL")
	if err != nil {
		return err
	}
	stock := func(token, portfolio, stock, tt string, day int, price, lots string) map[string]any {
		return map[string]any{"token": token, "path": "/stock-trades", "body": map[string]any{"portfolio_uuid": s.ids[portfolio],
			"stock_uuid": s.ids[stock], "broker_uuid": s.ids["broker"], "trade_type_uuid": tt, "stock_trade_date": s.day(day),
			"price": price, "quantity_lot": lots}}
	}
	plan := []struct {
		trade  map[string]any
		settle bool
		label  string
	}{
		{stock(clientA, "portA", "bbca", buy, -20, "9500", "10"), true, "A beli BBCA 10 lot @9.500"},
		{stock(clientA, "portA", "tlkm", buy, -15, "3000", "20"), true, "A beli TLKM 20 lot @3.000"},
		{map[string]any{"token": clientA, "path": "/mutual-fund-trades", "body": map[string]any{"portfolio_uuid": s.ids["portA"],
			"mutual_fund_uuid": s.ids["fund"], "trade_type_uuid": buy, "transaction_date": s.day(-12), "total_investment_value": "5000000",
			"net_asset_value": "1500"}}, true, "A beli DEMO-RDS Rp5 jt @NAV 1.500"},
		{map[string]any{"token": clientA, "path": "/crypto-trades", "body": map[string]any{"portfolio_uuid": s.ids["portA"],
			"crypto_uuid": s.ids["btc"], "trade_type_uuid": buy, "trade_date": s.day(-8), "price": "1500000000", "quantity": "0.05"}}, true, "A beli BTC 0,05 @1,5 M"},
		{stock(clientA, "portA", "bbca", sell, -5, "10000", "3"), true, "A jual BBCA 3 lot @10.000 (laba realisasi)"},
		{stock(clientA, "portA", "tlkm", buy, -1, "3100", "5"), false, "A beli TLKM 5 lot @3.100 (draft, untuk dicoba settle)"},
		{stock(clientB, "portB", "bbca", buy, -18, "9700", "5"), true, "B beli BBCA 5 lot @9.700"},
		{map[string]any{"token": clientB, "path": "/crypto-trades", "body": map[string]any{"portfolio_uuid": s.ids["portB"],
			"crypto_uuid": s.ids["btc"], "trade_type_uuid": buy, "trade_date": s.day(-9), "price": "1400000000", "quantity": "0.1"}}, true, "B beli BTC 0,1 @1,4 M"},
	}
	for _, p := range plan {
		path := p.trade["path"].(string)
		d, err := s.create(p.trade["token"].(string), path, p.trade["body"].(map[string]any))
		if err != nil {
			return fmt.Errorf("%s: %w", p.label, err)
		}
		state := "draft"
		if p.settle {
			if err := s.act(spv, path+"/"+d["uuid"].(string), "settle"); err != nil {
				return fmt.Errorf("settle %s: %w", p.label, err)
			}
			state = "settled oleh demo.spv"
		}
		s.logf("- trade %s: %s", p.label, state)
	}
	if _, err := s.create(clientA, "/cash-settlements", map[string]any{"cash_settlement_category_uuid": s.ids["category"],
		"client_uuid": s.ids["clientA"], "cash_settlement_value": "10000000", "cash_settlement_subject": "Demo setoran iuran November"}); err != nil {
		return err
	}
	s.logf("- cash settlement draft client A Rp10 jt (approve dengan demo.spv)")
	return nil
}
