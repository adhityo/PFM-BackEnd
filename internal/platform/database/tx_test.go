package database_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/google/uuid"

	"pfm-backend/internal/db"
	"pfm-backend/internal/platform/database"
	"pfm-backend/internal/testutil"
)

func countRoles(t *testing.T, tx *database.TxManager, code string) int {
	t.Helper()
	var n int
	if err := tx.Executor(context.Background()).QueryRow(context.Background(),
		"SELECT count(*) FROM role WHERE role_code = $1", code).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func insertRole(ctx context.Context, tx *database.TxManager, code string) error {
	_, err := tx.Executor(ctx).Exec(ctx, "INSERT INTO role (uuid, role_code, role_name) VALUES ($1, $2, $2)", uuid.New(), code)
	return err
}

func TestWithinTxRollsBackEverything(t *testing.T) {
	pool := testutil.NewDB(t, db.Security)
	tx := database.NewTxManager(pool)
	ctx := context.Background()
	boom := errors.New("boom")

	err := tx.WithinTx(ctx, func(ctx context.Context) error {
		if err := insertRole(ctx, tx, "A"); err != nil {
			return err
		}
		// A nested call joins the outer transaction instead of committing on its own.
		if err := tx.WithinTx(ctx, func(ctx context.Context) error { return insertRole(ctx, tx, "B") }); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if countRoles(t, tx, "A")+countRoles(t, tx, "B") != 0 {
		t.Fatal("rows from a failed transaction were committed")
	}

	// Constraint violation in the middle also rolls back earlier statements.
	err = tx.WithinTx(ctx, func(ctx context.Context) error {
		if err := insertRole(ctx, tx, "C"); err != nil {
			return err
		}
		return insertRole(ctx, tx, "C") // uq_role_role_code
	})
	if err == nil {
		t.Fatal("expected unique violation")
	}
	if e := database.MapError("x", err); e == nil || e.Error() == err.Error() {
		t.Fatalf("unique violation not mapped: %v", e)
	}
	if countRoles(t, tx, "C") != 0 {
		t.Fatal("partial transaction committed")
	}

	if err := tx.WithinTx(ctx, func(ctx context.Context) error { return insertRole(ctx, tx, "D") }); err != nil {
		t.Fatal(err)
	}
	if countRoles(t, tx, "D") != 1 {
		t.Fatal("successful transaction not committed")
	}
}

// Counter increments with UPDATE ... RETURNING must never hand out duplicates
// under concurrency (PRD §9.4 numbering).
func TestCounterHasNoDuplicatesUnderConcurrency(t *testing.T) {
	pool := testutil.NewDB(t, db.Core)
	tx := database.NewTxManager(pool)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, "INSERT INTO configuration (uuid, certificate_latest_counter) VALUES ($1, 0)", uuid.New()); err != nil {
		t.Fatal(err)
	}
	const workers, perWorker = 8, 25
	var (
		mu   sync.Mutex
		seen = map[int]bool{}
		wg   sync.WaitGroup
	)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				var n int
				err := tx.WithinTx(ctx, func(ctx context.Context) error {
					return tx.Executor(ctx).QueryRow(ctx,
						"UPDATE configuration SET certificate_latest_counter = certificate_latest_counter + 1 RETURNING certificate_latest_counter").Scan(&n)
				})
				if err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				if seen[n] {
					t.Errorf("duplicate counter %d", n)
				}
				seen[n] = true
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(seen) != workers*perWorker {
		t.Fatalf("got %d unique values, want %d", len(seen), workers*perWorker)
	}
}

// Transactions of different databases never mix: a security transaction
// opened while a core transaction is active commits on its own.
func TestTransactionsArePerDatabase(t *testing.T) {
	core := database.NewTxManager(testutil.NewDB(t, db.Core))
	sec := database.NewTxManager(testutil.NewDB(t, db.Security))
	ctx := context.Background()
	boom := errors.New("boom")
	err := core.WithinTx(ctx, func(ctx context.Context) error {
		if !core.InTx(ctx) || sec.InTx(ctx) {
			t.Fatal("InTx must be per database")
		}
		if err := sec.WithinTx(ctx, func(ctx context.Context) error { return insertRole(ctx, sec, "X") }); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if countRoles(t, sec, "X") != 1 {
		t.Fatal("security transaction must commit independently of the core one")
	}
}
