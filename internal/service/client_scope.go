package service

import (
	"context"

	"github.com/google/uuid"

	"pfm-backend/internal/apperr"
	"pfm-backend/internal/platform/database"
)

// Tenant consistency across references (PRD §12.3). Scope filters only hide
// rows of other clients; a write must also not link rows of two clients, e.g.
// a subscription of client A's bond by client B's investor.

// sameClient requires the row referenced by an optional *_uuid field to
// belong to client.
func sameClient(ctx context.Context, d Deps, table, raw, field string, client *int64, msg string) error {
	id, err := database.RefID(ctx, d.TX, table, raw, field)
	if err != nil || id == nil {
		return err
	}
	owner, err := database.ClientOf(ctx, d.TX, table, *id)
	if err != nil {
		return err
	}
	if !sameID(owner, client) {
		return apperr.Invalid(field, "same_client", msg)
	}
	return nil
}

// samePortfolioClient requires the position row (stock_portfolio, bond_portfolio,
// ...) referenced by an optional *_uuid field to sit in a portfolio of client.
func samePortfolioClient(ctx context.Context, d Deps, table, raw, field string, client *int64, msg string) error {
	id, err := database.RefID(ctx, d.TX, table, raw, field)
	if err != nil || id == nil {
		return err
	}
	owner, err := database.PortfolioClientOf(ctx, d.TX, table, *id)
	if err != nil {
		return err
	}
	if !sameID(owner, client) {
		return apperr.Invalid(field, "same_client", msg)
	}
	return nil
}

// clientOf resolves a required *_uuid field of a client-owned table to its client.
func clientOf(ctx context.Context, d Deps, table, raw, field string) (*int64, error) {
	id, err := database.RefID(ctx, d.TX, table, raw, field)
	if err != nil || id == nil {
		return nil, err
	}
	return database.ClientOf(ctx, d.TX, table, *id)
}

// clientUnchanged keeps the client of a row once set: rows of that client
// (subscriptions, trades, downline) already refer to it.
func clientUnchanged(cur *uuid.UUID, req string) error {
	if cur != nil && cur.String() != req {
		return apperr.Conflict("client tidak dapat dipindah setelah diisi")
	}
	return nil
}
