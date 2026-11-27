package service

import (
	"context"
	"slices"

	"pfm-backend/internal/apperr"
	"pfm-backend/internal/db/sqlc"
	"pfm-backend/internal/dto"
	"pfm-backend/internal/platform/crud"
	"pfm-backend/internal/platform/database"
)

// SystemCode is a reference row the program relies on by its code: trading
// and journals look up trade types BUY/SELL, the account mapping and the
// valuation view use the asset class codes.
type SystemCode struct{ Code, Name string }

// System rows are seeded by `migrate seed`. Their code cannot be changed and
// they cannot be deleted (409); the name and other fields stay editable.
var (
	SystemTradeTypes   = []SystemCode{{"BUY", "Beli"}, {"SELL", "Jual"}}
	SystemAssetClasses = []SystemCode{{dto.AssetStock, "Saham"}, {dto.AssetMutualFund, "Reksa Dana"},
		{dto.AssetCrypto, "Kripto"}, {dto.AssetBond, "Obligasi"}, {dto.AssetDeposito, "Deposito"}}
)

func isSystemCode(codes []SystemCode, code *string) bool {
	return code != nil && slices.ContainsFunc(codes, func(c SystemCode) bool { return c.Code == *code })
}

// SeedSystemCodes inserts the missing system rows and returns how many were added.
func SeedSystemCodes(ctx context.Context, tx *database.TxManager) (int64, error) {
	var added int64
	err := tx.WithinTx(ctx, func(ctx context.Context) error {
		q := tx.Queries(ctx)
		for _, c := range SystemTradeTypes {
			n, err := q.EnsureTradeType(ctx, sqlc.EnsureTradeTypeParams{Uuid: crud.NewID(), Code: c.Code, Name: c.Name})
			if err != nil {
				return database.MapError("seed trade type", err)
			}
			added += n
		}
		for _, c := range SystemAssetClasses {
			n, err := q.EnsureAssetClass(ctx, sqlc.EnsureAssetClassParams{Uuid: crud.NewID(), Code: c.Code, Name: c.Name})
			if err != nil {
				return database.MapError("seed asset class", err)
			}
			added += n
		}
		return nil
	})
	return added, err
}

// keepSystemCode rejects changing the code of a system row.
func keepSystemCode(codes []SystemCode, cur *string, req, field string) error {
	if isSystemCode(codes, cur) && *cur != req {
		return apperr.Conflict("kode sistem " + *cur + " tidak dapat diubah (" + field + ")")
	}
	return nil
}

// noSystemDelete rejects deleting a system row.
func noSystemDelete(codes []SystemCode, cur *string) error {
	if isSystemCode(codes, cur) {
		return apperr.Conflict("data sistem " + *cur + " tidak dapat dihapus")
	}
	return nil
}

func checkTradeType(_ context.Context, _ Deps, req *dto.TradeTypeRequest, cur *sqlc.GetTradeTypeByUUIDRow) error {
	if cur == nil {
		return nil
	}
	return keepSystemCode(SystemTradeTypes, cur.TradeTypeCode, req.TradeTypeCode, "trade_type_code")
}

func checkTradeTypeDelete(_ context.Context, _ Deps, cur *sqlc.GetTradeTypeByUUIDRow) error {
	return noSystemDelete(SystemTradeTypes, cur.TradeTypeCode)
}

func checkAssetClassDelete(_ context.Context, _ Deps, cur *sqlc.GetAssetClassByUUIDRow) error {
	return noSystemDelete(SystemAssetClasses, cur.AssetClassCode)
}
