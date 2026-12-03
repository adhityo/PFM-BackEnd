package service

import (
	"context"

	"pfm-backend/internal/apperr"
	"pfm-backend/internal/db/sqlc"
	"pfm-backend/internal/dto"
	"pfm-backend/internal/platform/database"
)

// Settlement status codes (cash_settlement.cash_settlement_status).
const (
	SettlementDraft     int16 = 0
	SettlementApproved  int16 = 1
	SettlementCancelled int16 = 2
	SettlementReversed  int16 = 3
)

func checkFinanceAccount(ctx context.Context, d Deps, req *dto.FinanceAccountRequest, cur *sqlc.GetFinanceAccountByUUIDRow) error {
	var self *int64
	if cur != nil {
		self = &cur.ID
	}
	return checkTreeParent(ctx, d, "finance_account", "parent_account_id", "parent_account_uuid", req.ParentAccountUUID, self)
}

// checkCashSettlementCategory: a category is either inbound or outbound.
func checkCashSettlementCategory(_ context.Context, _ Deps, req *dto.CashSettlementCategoryRequest, _ *sqlc.GetCashSettlementCategoryByUUIDRow) error {
	if req.InboundSettlement == req.OutboundSettlement {
		return apperr.Invalid("inbound_settlement", "xor", "pilih tepat satu: inbound_settlement atau outbound_settlement")
	}
	return nil
}

// checkCashSettlement: drafts only, at most one position link, and the member
// and position belong to the settlement's client. Approval posts the journal
// to the position's portfolio, so a position of another client would write
// into that client's ledger.
func checkCashSettlement(ctx context.Context, d Deps, req *dto.CashSettlementRequest, cur *sqlc.GetCashSettlementByUUIDRow) error {
	if cur != nil && statusOf(cur.CashSettlementStatus) != SettlementDraft {
		return apperr.Conflict("hanya cash settlement draft yang dapat diubah")
	}
	positions := []struct{ table, raw, field string }{
		{"stock_portfolio", req.StockPortfolioUUID, "stock_portfolio_uuid"},
		{"bond_portfolio", req.BondPortfolioUUID, "bond_portfolio_uuid"},
		{"deposito_portfolio", req.DepositoPortfolioUUID, "deposito_portfolio_uuid"},
		{"mutual_fund_portfolio", req.MutualFundPortfolioUUID, "mutual_fund_portfolio_uuid"},
	}
	n := 0
	for _, p := range positions {
		if p.raw != "" {
			n++
		}
	}
	if n > 1 {
		return apperr.Invalid("stock_portfolio_uuid", "one_of", "maksimal satu posisi yang ditautkan")
	}
	client, err := database.RefID(ctx, d.TX, "client", req.ClientUUID, "client_uuid")
	if err != nil {
		return err
	}
	if err := sameClient(ctx, d, "member", req.MemberUUID, "member_uuid", client,
		"peserta harus milik client cash settlement"); err != nil {
		return err
	}
	for _, p := range positions {
		if err := samePortfolioClient(ctx, d, p.table, p.raw, p.field, client,
			"posisi harus berada di portofolio milik client cash settlement"); err != nil {
			return err
		}
	}
	return nil
}

func checkCashSettlementDelete(_ context.Context, _ Deps, cur *sqlc.GetCashSettlementByUUIDRow) error {
	if statusOf(cur.CashSettlementStatus) != SettlementDraft {
		return apperr.Conflict("hanya cash settlement draft yang dapat dihapus")
	}
	return nil
}
