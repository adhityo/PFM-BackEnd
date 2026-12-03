package database

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"pfm-backend/internal/db/sqlc"
)

// DBTX is satisfied by both *pgxpool.Pool and pgx.Tx.
type DBTX interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// txKey is per manager: each database (core, security, log, document) has its
// own TxManager, and a transaction of one must never be reused by another.
type txKey struct{ m *TxManager }

// TxManager runs functions inside a transaction of one database, carried by the context.
type TxManager struct {
	pool *pgxpool.Pool
}

func NewTxManager(pool *pgxpool.Pool) *TxManager { return &TxManager{pool: pool} }

func (m *TxManager) current(ctx context.Context) (pgx.Tx, bool) {
	tx, ok := ctx.Value(txKey{m}).(pgx.Tx)
	return tx, ok
}

// WithinTx runs fn in a READ COMMITTED transaction. If ctx already carries a
// transaction, fn joins it instead of opening a nested one.
func (m *TxManager) WithinTx(ctx context.Context, fn func(ctx context.Context) error) error {
	return m.WithinTxOpts(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, fn)
}

// WithinTxOpts is WithinTx with explicit transaction options.
func (m *TxManager) WithinTxOpts(ctx context.Context, opts pgx.TxOptions, fn func(ctx context.Context) error) error {
	if _, ok := m.current(ctx); ok {
		return fn(ctx)
	}
	return pgx.BeginTxFunc(ctx, m.pool, opts, func(tx pgx.Tx) error {
		return fn(context.WithValue(ctx, txKey{m}, tx))
	})
}

// WithinSerializableTx runs fn as SERIALIZABLE and retries on serialization
// failures or deadlocks (SQLSTATE 40001/40P01), up to attempts times.
func (m *TxManager) WithinSerializableTx(ctx context.Context, attempts int, fn func(ctx context.Context) error) error {
	var err error
	for i := 0; i < attempts; i++ {
		err = m.WithinTxOpts(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable}, fn)
		if !isRetryable(err) {
			return err
		}
	}
	return fmt.Errorf("transaction failed after %d attempts: %w", attempts, err)
}

// Executor returns the active transaction if any, otherwise the pool.
func (m *TxManager) Executor(ctx context.Context) DBTX {
	if tx, ok := m.current(ctx); ok {
		return tx
	}
	return m.pool
}

// Queries returns sqlc queries bound to the active executor.
func (m *TxManager) Queries(ctx context.Context) *sqlc.Queries {
	return sqlc.New(m.Executor(ctx))
}

// InTx reports whether ctx carries a transaction of this database.
func (m *TxManager) InTx(ctx context.Context) bool {
	_, ok := m.current(ctx)
	return ok
}

// Pool returns the underlying pool (health checks, migrations in tests).
func (m *TxManager) Pool() *pgxpool.Pool { return m.pool }

func isRetryable(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "40001" || pgErr.Code == "40P01"
	}
	return false
}
