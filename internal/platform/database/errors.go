package database

import (
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"pfm-backend/internal/apperr"
)

// MapError converts driver errors into application errors. Unknown errors are
// wrapped with op and returned as-is (they become 500 at the HTTP layer).
func MapError(op string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return apperr.ErrNotFound
	}
	if _, ok := apperr.As(err); ok {
		return err
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505":
			return apperr.Conflict(uniqueMessage(pgErr.ConstraintName))
		case "23503":
			return apperr.Invalid(pgErr.ColumnName, "fk", "data relasi tidak valid")
		case "23514", "22001", "22003":
			return apperr.Invalid(pgErr.ColumnName, "constraint", "nilai melanggar batasan data")
		case "57014":
			return apperr.Unavailable("permintaan melebihi batas waktu", err)
		}
	}
	return fmt.Errorf("%s: %w", op, err)
}

func uniqueMessage(constraint string) string {
	if constraint == "" {
		return "data sudah ada"
	}
	return "data sudah ada (" + constraint + ")"
}
