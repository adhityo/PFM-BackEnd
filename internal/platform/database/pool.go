// Package database owns the PostgreSQL pool, transaction manager and error mapping.
package database

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// NewPool opens a pgx pool and verifies connectivity.
func NewPool(ctx context.Context, dsn string, maxConns int32) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	if maxConns > 0 {
		cfg.MaxConns = maxConns
	}
	cfg.MaxConnIdleTime = 5 * time.Minute
	cfg.HealthCheckPeriod = 30 * time.Second
	// All timestamps are handled in UTC, both in the session and when scanned
	// into time.Time (pgx would otherwise use the process' local zone).
	cfg.ConnConfig.RuntimeParams["timezone"] = "UTC"
	cfg.ConnConfig.RuntimeParams["application_name"] = "pfm-backend"
	cfg.AfterConnect = func(_ context.Context, conn *pgx.Conn) error {
		conn.TypeMap().RegisterType(&pgtype.Type{
			Name: "timestamptz", OID: pgtype.TimestamptzOID,
			Codec: &pgtype.TimestamptzCodec{ScanLocation: time.UTC},
		})
		return nil
	}

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open pool: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return pool, nil
}

// Pools are the connection pools of the four databases (PRD §7.1). Each is
// opened with its own credentials, so a leaked DSN exposes one database only.
type Pools struct {
	Core, Security, Log, Document *pgxpool.Pool
}

// Named returns the pools by database name (db.Core, db.Security, ...).
func (p Pools) Named() map[string]*pgxpool.Pool {
	return map[string]*pgxpool.Pool{"core": p.Core, "security": p.Security, "log": p.Log, "document": p.Document}
}

// Close closes every open pool.
func (p Pools) Close() {
	for _, pool := range p.Named() {
		if pool != nil {
			pool.Close()
		}
	}
}

// OpenPools opens the four pools from DSNs keyed by database name.
func OpenPools(ctx context.Context, dsn map[string]string, maxConns int32) (Pools, error) {
	var p Pools
	targets := map[string]**pgxpool.Pool{"core": &p.Core, "security": &p.Security, "log": &p.Log, "document": &p.Document}
	for _, name := range []string{"core", "security", "log", "document"} {
		pool, err := NewPool(ctx, dsn[name], maxConns)
		if err != nil {
			p.Close()
			return Pools{}, fmt.Errorf("database %s: %w", name, err)
		}
		*targets[name] = pool
	}
	return p, nil
}
