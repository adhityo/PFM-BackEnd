package service

import (
	"context"
	"time"

	"pfm-backend/internal/apperr"
	"pfm-backend/internal/db/sqlc"
	"pfm-backend/internal/dto"
	"pfm-backend/internal/platform/database"
)

// Draft trades are freely editable; settled, cancelled and reversed trades
// change only through the settle/cancel/reverse actions.

var errNotDraft = apperr.Conflict("hanya trade draft yang dapat diubah atau dihapus")

func requireDraft(status *int16) error {
	if statusOf(status) != TradeDraft {
		return errNotDraft
	}
	return nil
}

// notFutureTrade rejects a trade dated after today. The last settled trade
// prices stocks without a closing price and crypto (portfolio_holding), so a
// far-future date would fix that price for good. One day of slack over UTC
// covers zones ahead of it (WIB is UTC+7).
func notFutureTrade(raw, field string) error {
	d, err := time.Parse(time.DateOnly, raw)
	if err != nil {
		return nil // format errors come from the validator
	}
	today, _ := time.Parse(time.DateOnly, time.Now().UTC().Format(time.DateOnly))
	if d.After(today.AddDate(0, 0, 1)) {
		return apperr.Invalid(field, "not_future", "tanggal trade tidak boleh di masa depan")
	}
	return nil
}

func checkStockTrade(_ context.Context, _ Deps, req *dto.StockTradeRequest, cur *sqlc.GetStockTradeByUUIDRow) error {
	if cur != nil {
		if err := requireDraft(cur.StockTradeStatus); err != nil {
			return err
		}
	}
	return notFutureTrade(req.StockTradeDate, "stock_trade_date")
}

func checkStockTradeDelete(_ context.Context, _ Deps, cur *sqlc.GetStockTradeByUUIDRow) error {
	return requireDraft(cur.StockTradeStatus)
}

// checkMutualFundTrade needs units or amount, and a NAV (given or the fund's latest).
func checkMutualFundTrade(ctx context.Context, d Deps, req *dto.MutualFundTradeRequest, cur *sqlc.GetMutualFundTradeByUUIDRow) error {
	if cur != nil {
		if err := requireDraft(cur.Status); err != nil {
			return err
		}
	}
	if req.TotalUnit == "" && req.TotalInvestmentValue == "" {
		return apperr.Invalid("total_unit", "required_without", "isi total_unit atau total_investment_value")
	}
	if req.NetAssetValue != "" {
		return nil
	}
	fundID, err := database.RefID(ctx, d.TX, "mutual_fund", req.MutualFundUUID, "mutual_fund_uuid")
	if err != nil {
		return err
	}
	nav, err := d.TX.Queries(ctx).GetMutualFundNAV(ctx, *fundID)
	if err != nil {
		return database.MapError("fund nav", err)
	}
	if nav == nil || !nav.IsPositive() {
		return apperr.Invalid("net_asset_value", "required", "NAV reksa dana belum tersedia; isi net_asset_value")
	}
	return nil
}

func checkMutualFundTradeDelete(_ context.Context, _ Deps, cur *sqlc.GetMutualFundTradeByUUIDRow) error {
	return requireDraft(cur.Status)
}

func cryptoDraft(status *string) error {
	if status != nil && *status != "draft" {
		return errNotDraft
	}
	return nil
}

func checkCryptoTrade(ctx context.Context, d Deps, req *dto.CryptoTradeRequest, cur *sqlc.GetCryptoTradeByUUIDRow) error {
	if cur != nil {
		if err := cryptoDraft(cur.Status); err != nil {
			return err
		}
	}
	if err := notFutureTrade(req.TradeDate, "trade_date"); err != nil {
		return err
	}
	client, err := clientOf(ctx, d, "portfolio", req.PortfolioUUID, "portfolio_uuid")
	if err != nil {
		return err
	}
	return sameClient(ctx, d, "crypto_trade_plan", req.CryptoTradePlanUUID, "crypto_trade_plan_uuid", client,
		"rencana trading harus milik client portofolio")
}

// checkCryptoTradePlan: the client of a trade plan is fixed once set.
func checkCryptoTradePlan(_ context.Context, _ Deps, req *dto.CryptoTradePlanRequest, cur *sqlc.GetCryptoTradePlanByUUIDRow) error {
	if cur == nil {
		return nil
	}
	return clientUnchanged(cur.ClientUuid, req.ClientUUID)
}

func checkCryptoTradeDelete(_ context.Context, _ Deps, cur *sqlc.GetCryptoTradeByUUIDRow) error {
	return cryptoDraft(cur.Status)
}
