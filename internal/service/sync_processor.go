package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"pfm-backend/internal/db/sqlc"
	"pfm-backend/internal/platform/crud"
	"pfm-backend/internal/platform/database"
)

// SyncItem is one record to synchronize to the remote system.
type SyncItem struct {
	Reference    uuid.UUID
	Number, Name string
	Payload      []byte // JSON, non-sensitive identifying fields
}

// SyncResult is the outcome of one item (synchronized_data.status).
type SyncResult struct {
	Status int16 // SyncDataDryRun, SyncDataSent, SyncDataFailed
	Note   string
}

// synchronized_data status codes (cmd/scaffold/specs_m6.go).
const (
	SyncDataDryRun int16 = 0
	SyncDataSent   int16 = 1
	SyncDataFailed int16 = 2
)

// Syncer sends records to the remote system (configuration.proxy_api_url).
// Only the dry-run adapter exists until the remote API is specified; a real
// adapter must also mark the source rows synchronized.
type Syncer interface {
	Push(ctx context.Context, dataType, destination string, items []SyncItem) ([]SyncResult, error)
}

// DryRunSyncer records what would be sent without calling anything.
type DryRunSyncer struct{}

func (DryRunSyncer) Push(_ context.Context, _, _ string, items []SyncItem) ([]SyncResult, error) {
	out := make([]SyncResult, len(items))
	for i := range out {
		out[i] = SyncResult{Status: SyncDataDryRun, Note: "dry-run: tidak dikirim (spesifikasi API tujuan belum ada)"}
	}
	return out, nil
}

// SyncProcessor runs pending synchronization requests (worker).
type SyncProcessor struct {
	tx     *database.TxManager
	syncer Syncer
	log    *slog.Logger
}

func NewSyncProcessor(tx *database.TxManager, syncer Syncer, log *slog.Logger) *SyncProcessor {
	return &SyncProcessor{tx: tx, syncer: syncer, log: log}
}

// ProcessDue claims up to a few pending requests and runs them; it returns how many finished.
func (p *SyncProcessor) ProcessDue(ctx context.Context) (int, error) {
	var claimed []sqlc.ClaimSyncRequestsRow
	var destination *string
	err := p.tx.WithinTx(ctx, func(ctx context.Context) error {
		q := p.tx.Queries(ctx)
		var err error
		if claimed, err = q.ClaimSyncRequests(ctx, 5); err != nil {
			return database.MapError("claim sync requests", err)
		}
		if len(claimed) == 0 {
			return nil
		}
		if destination, err = q.SyncDestination(ctx); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return database.MapError("sync destination", err)
		}
		for _, r := range claimed {
			if err := q.StartSyncRequest(ctx, sqlc.StartSyncRequestParams{ID: r.ID, Destination: destination}); err != nil {
				return database.MapError("start sync request", err)
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	for _, r := range claimed {
		if err := p.run(ctx, r, deref2(destination)); err != nil {
			p.log.Error("sinkronisasi gagal", "request", r.Uuid, "err", err)
			msg := clipError(err)
			failed, zero := SyncFailed, int32(0)
			if ferr := p.tx.Queries(ctx).FinishSyncRequest(ctx, sqlc.FinishSyncRequestParams{Status: &failed, Total: &zero,
				LastError: &msg, ID: r.ID}); ferr != nil {
				return 0, database.MapError("finish sync request", ferr)
			}
		}
	}
	return len(claimed), nil
}

func clipError(err error) string {
	s := err.Error()
	if len(s) > 500 {
		return s[:500]
	}
	return s
}

// candidates loads the records of a data type that are not synchronized yet.
func (p *SyncProcessor) candidates(ctx context.Context, dataType string) ([]SyncItem, error) {
	q := p.tx.Queries(ctx)
	var out []SyncItem
	add := func(id uuid.UUID, number, name string, payload []byte) {
		out = append(out, SyncItem{Reference: id, Number: number, Name: name, Payload: payload})
	}
	switch dataType {
	case "INVESTOR":
		rows, err := q.InvestorSyncCandidates(ctx)
		for _, r := range rows {
			add(r.Uuid, r.Number, r.Name, r.Payload)
		}
		return out, err
	case "MARKETING_AGENT":
		rows, err := q.AgentSyncCandidates(ctx)
		for _, r := range rows {
			add(r.Uuid, r.Number, r.Name, r.Payload)
		}
		return out, err
	case "BOND":
		rows, err := q.BondSyncCandidates(ctx)
		for _, r := range rows {
			add(r.Uuid, r.Number, r.Name, r.Payload)
		}
		return out, err
	case "BOND_TRADE":
		rows, err := q.BondTradeSyncCandidates(ctx)
		for _, r := range rows {
			add(r.Uuid, r.Number, r.Name, r.Payload)
		}
		return out, err
	default:
		return nil, fmt.Errorf("data_type %q tidak didukung", dataType)
	}
}

// run pushes one request outside any transaction, then stores the outcome per item.
func (p *SyncProcessor) run(ctx context.Context, r sqlc.ClaimSyncRequestsRow, destination string) error {
	items, err := p.candidates(ctx, deref2(r.DataType))
	if err != nil {
		return err
	}
	results, err := p.syncer.Push(ctx, deref2(r.DataType), destination, items)
	if err != nil {
		return err
	}
	if len(results) != len(items) {
		return fmt.Errorf("adapter mengembalikan %d hasil untuk %d data", len(results), len(items))
	}
	return p.tx.WithinTx(ctx, func(ctx context.Context) error {
		q := p.tx.Queries(ctx)
		for i, it := range items {
			ref, number, name, note, status := it.Reference, it.Number, it.Name, results[i].Note, results[i].Status
			if err := q.InsertSynchronizedData(ctx, sqlc.InsertSynchronizedDataParams{Uuid: crud.NewID(), RequestID: &r.ID,
				ReferenceUuid: &ref, DataNumber: &number, DataName: &name, DataJson: it.Payload, Description: &note,
				Status: &status}); err != nil {
				return database.MapError("synchronized data", err)
			}
		}
		done, total := SyncDone, int32(len(items))
		return database.MapError("finish sync request", q.FinishSyncRequest(ctx, sqlc.FinishSyncRequestParams{Status: &done,
			Total: &total, ID: r.ID}))
	})
}
