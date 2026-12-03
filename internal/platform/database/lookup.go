package database

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"pfm-backend/internal/apperr"
	"pfm-backend/internal/db/schema"
)

// Identifiers used below come from code, never from requests; they are still
// checked against the generated schema and quoted.

var reIdent = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

func ident(table string) string {
	if _, ok := schema.SoftDelete[table]; !ok {
		panic("database: unknown table " + table)
	}
	return pgx.Identifier{table}.Sanitize()
}

func column(name string) string {
	if !reIdent.MatchString(name) {
		panic("database: invalid column " + name)
	}
	return pgx.Identifier{name}.Sanitize()
}

// lockClause returns FOR SHARE/UPDATE only inside a transaction.
func lockClause(ctx context.Context, tx *TxManager, mode string) string {
	if tx.InTx(ctx) {
		return " FOR " + mode
	}
	return ""
}

// IDByUUID resolves the internal id of an active row. Inside a transaction the
// row is locked FOR SHARE so it cannot be soft-deleted until commit.
func IDByUUID(ctx context.Context, tx *TxManager, table string, id uuid.UUID) (int64, error) {
	q := fmt.Sprintf("SELECT id FROM %s WHERE uuid = $1 AND deleted_at IS NULL%s", ident(table), lockClause(ctx, tx, "SHARE"))
	var out int64
	if err := tx.Executor(ctx).QueryRow(ctx, q, id).Scan(&out); err != nil {
		return 0, MapError("lookup "+table, err)
	}
	return out, nil
}

// ClientOf returns the client_id of a row of a client-owned table (nil when
// the row has no client).
func ClientOf(ctx context.Context, tx *TxManager, table string, id int64) (*int64, error) {
	q := fmt.Sprintf("SELECT client_id FROM %s WHERE id = $1", ident(table))
	var out *int64
	if err := tx.Executor(ctx).QueryRow(ctx, q, id).Scan(&out); err != nil {
		return nil, MapError("client of "+table, err)
	}
	return out, nil
}

// PortfolioClientOf returns the client_id of the portfolio that owns a
// position row (a table with portfolio_id, e.g. stock_portfolio).
func PortfolioClientOf(ctx context.Context, tx *TxManager, table string, id int64) (*int64, error) {
	q := fmt.Sprintf("SELECT p.client_id FROM %s x LEFT JOIN portfolio p ON p.id = x.portfolio_id WHERE x.id = $1", ident(table))
	var out *int64
	if err := tx.Executor(ctx).QueryRow(ctx, q, id).Scan(&out); err != nil {
		return nil, MapError("portfolio client of "+table, err)
	}
	return out, nil
}

// RefID resolves an optional *_uuid request field. Empty means NULL; an
// unknown UUID is a validation error on field.
func RefID(ctx context.Context, tx *TxManager, table, raw, field string) (*int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil, apperr.Invalid(field, "uuid", "harus berupa UUID yang valid")
	}
	out, err := IDByUUID(ctx, tx, table, id)
	if err != nil {
		if errors.Is(err, apperr.ErrNotFound) {
			return nil, apperr.Invalid(field, "exists", "data relasi tidak ditemukan")
		}
		return nil, err
	}
	return &out, nil
}

// FilterRefID resolves an optional list filter. An unknown UUID yields an id
// that matches nothing, so the list is simply empty.
func FilterRefID(ctx context.Context, tx *TxManager, table, field string, raw *string) (*int64, error) {
	if raw == nil {
		return nil, nil
	}
	id, err := uuid.Parse(*raw)
	if err != nil {
		return nil, apperr.Invalid(field, "uuid", "harus berupa UUID yang valid")
	}
	q := fmt.Sprintf("SELECT id FROM %s WHERE uuid = $1 AND deleted_at IS NULL", ident(table))
	var out int64
	if err := tx.Executor(ctx).QueryRow(ctx, q, id).Scan(&out); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			none := int64(-1)
			return &none, nil
		}
		return nil, MapError("filter "+table, err)
	}
	return &out, nil
}

// LockForUpdate locks an active row inside the current transaction.
func LockForUpdate(ctx context.Context, tx *TxManager, table string, id uuid.UUID) (int64, error) {
	if !tx.InTx(ctx) {
		return 0, errors.New("LockForUpdate requires a transaction")
	}
	q := fmt.Sprintf("SELECT id FROM %s WHERE uuid = $1 AND deleted_at IS NULL FOR UPDATE", ident(table))
	var out int64
	if err := tx.Executor(ctx).QueryRow(ctx, q, id).Scan(&out); err != nil {
		return 0, MapError("lock "+table, err)
	}
	return out, nil
}

// ActiveReference returns the first table holding an active row that points
// at table.id, or "" when the row is unreferenced (soft-delete guard).
func ActiveReference(ctx context.Context, tx *TxManager, table string, id int64) (string, error) {
	refs := schema.ReferencedBy[table]
	if len(refs) == 0 {
		return "", nil
	}
	parts := make([]string, 0, len(refs))
	for _, r := range refs {
		parts = append(parts, fmt.Sprintf("SELECT %s AS t WHERE EXISTS (SELECT 1 FROM %s WHERE %s = $1 AND deleted_at IS NULL)",
			quoteLiteral(r.Table), ident(r.Table), column(r.Column)))
	}
	q := strings.Join(parts, " UNION ALL ") + " LIMIT 1"
	var ref string
	err := tx.Executor(ctx).QueryRow(ctx, q, id).Scan(&ref)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return ref, MapError("reference check "+table, err)
}

// ReferencingUUIDs returns the uuids of active rows of table whose column
// equals value (e.g. the rows that hold a file UUID).
func ReferencingUUIDs(ctx context.Context, tx *TxManager, table, col string, value uuid.UUID) ([]uuid.UUID, error) {
	q := fmt.Sprintf("SELECT uuid FROM %s WHERE %s = $1", ident(table), column(col))
	if schema.SoftDelete[table] {
		q += " AND deleted_at IS NULL"
	}
	rows, err := tx.Executor(ctx).Query(ctx, q+" LIMIT 100", value)
	if err != nil {
		return nil, MapError("references in "+table, err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	return ids, MapError("references in "+table, err)
}

// WouldCreateCycle reports whether setting parentCol of row selfID to
// newParentID makes the row its own ancestor.
func WouldCreateCycle(ctx context.Context, tx *TxManager, table, parentCol string, selfID, newParentID int64) (bool, error) {
	if selfID == newParentID {
		return true, nil
	}
	t, p := ident(table), column(parentCol)
	q := fmt.Sprintf(`WITH RECURSIVE anc(id, parent, depth) AS (
		SELECT id, %[2]s, 1 FROM %[1]s WHERE id = $1
		UNION ALL
		SELECT x.id, x.%[2]s, a.depth + 1 FROM %[1]s x JOIN anc a ON x.id = a.parent WHERE a.depth < 100
	) SELECT EXISTS (SELECT 1 FROM anc WHERE id = $2)`, t, p)
	var cyc bool
	if err := tx.Executor(ctx).QueryRow(ctx, q, newParentID, selfID).Scan(&cyc); err != nil {
		return false, MapError("cycle check "+table, err)
	}
	return cyc, nil
}

func quoteLiteral(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
