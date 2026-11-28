package service

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"pfm-backend/internal/apperr"
	"pfm-backend/internal/db/sqlc"
	"pfm-backend/internal/dto"
	"pfm-backend/internal/platform/audit"
	"pfm-backend/internal/platform/auth"
	"pfm-backend/internal/platform/crud"
	"pfm-backend/internal/platform/database"
	"pfm-backend/internal/platform/httpx"
)

// DocumentSorts is the sort whitelist of GET /documents.
var DocumentSorts = []string{"document_name", "-document_name", "created_at", "-created_at"}

// DocumentFilters are the query parameters of GET /documents.
var DocumentFilters = []string{"q", "document_category_uuid", "client_uuid", "bond_uuid", "bond_trade_uuid", "investor_uuid",
	"marketing_agent_uuid", "stock_trade_uuid", "mutual_fund_trade_uuid"}

const documentPurpose = "document.document"

// DocumentService manages documents in pfm_document (M6). Access needs the
// document:<action> permission, the document within the actor's client, and
// the role right of the document or its category (ADMIN: all rights).
type DocumentService struct {
	d      Deps
	docs   *database.TxManager
	audit  *audit.Recorder
	owners map[string]func(context.Context, uuid.UUID) error
}

func NewDocumentService(d Deps) *DocumentService {
	return &DocumentService{d: d, docs: d.Docs, audit: d.DocAudit, owners: map[string]func(context.Context, uuid.UUID) error{
		"bond":              visibleVia(BondResource(d).Store),
		"bond_trade":        visibleVia(BondTradeResource(d).Store),
		"investor":          visibleVia(InvestorResource(d).Store),
		"marketing_agent":   visibleVia(MarketingAgentResource(d).Store),
		"stock_trade":       visibleVia(StockTradeResource(d).Store),
		"mutual_fund_trade": visibleVia(MutualFundTradeResource(d).Store),
	}}
}

func uuidPtr(raw string) *uuid.UUID {
	if raw == "" {
		return nil
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil
	}
	return &id
}

// respond attaches category labels (pfm_core) to document rows.
func (s *DocumentService) respond(ctx context.Context, rows ...sqlc.GetDocumentForActorRow) ([]dto.DocumentResponse, error) {
	var ids []uuid.UUID
	for _, r := range rows {
		if r.DocumentCategoryUuid != nil {
			ids = append(ids, *r.DocumentCategoryUuid)
		}
	}
	cats := map[uuid.UUID]sqlc.DocumentCategoryNamesRow{}
	if len(ids) > 0 {
		names, err := s.d.TX.Queries(ctx).DocumentCategoryNames(ctx, ids)
		if err != nil {
			return nil, database.MapError("document categories", err)
		}
		for _, n := range names {
			cats[n.Uuid] = n
		}
	}
	out := make([]dto.DocumentResponse, len(rows))
	for i, r := range rows {
		out[i] = dto.DocumentFromRow(r, cats)
	}
	return out, nil
}

// load returns a document the actor may read (404 otherwise, without revealing it).
func (s *DocumentService) load(ctx context.Context, actor auth.Actor, id uuid.UUID) (sqlc.GetDocumentForActorRow, error) {
	r, err := s.docs.Queries(ctx).GetDocumentForActor(ctx, sqlc.GetDocumentForActorParams{AllRights: actor.IsAdmin(),
		RoleUuid: actor.RoleUUID, Uuid: id, ScopeClientUuid: actor.ScopeClientUUID()})
	if err != nil {
		return r, database.MapError("get document", err)
	}
	if !r.CanRead {
		return r, apperr.ErrNotFound
	}
	return r, nil
}

// Get returns one document and its updated_at (ETag).
func (s *DocumentService) Get(ctx context.Context, id uuid.UUID) (dto.DocumentResponse, error) {
	actor, err := auth.MustActor(ctx)
	if err != nil {
		return dto.DocumentResponse{}, err
	}
	r, err := s.load(ctx, actor, id)
	if err != nil {
		return dto.DocumentResponse{}, err
	}
	out, err := s.respond(ctx, r)
	if err != nil {
		return dto.DocumentResponse{}, err
	}
	return out[0], nil
}

// List returns the documents the actor may read.
func (s *DocumentService) List(ctx context.Context, q httpx.ListQuery) ([]dto.DocumentResponse, int64, error) {
	actor, err := auth.MustActor(ctx)
	if err != nil {
		return nil, 0, err
	}
	f := func(k string) *uuid.UUID {
		if v := q.Text(k); v != nil {
			id, err := uuid.Parse(*v)
			if err != nil {
				return &uuid.Nil // matches nothing
			}
			return &id
		}
		return nil
	}
	p := sqlc.ListDocumentsForActorParams{AllRights: actor.IsAdmin(), RoleUuid: actor.RoleUUID, ScopeClientUuid: actor.ScopeClientUUID(),
		Q: q.Like("q"), DocumentCategoryUuid: f("document_category_uuid"), ClientUuid: f("client_uuid"), BondUuid: f("bond_uuid"),
		BondTradeUuid: f("bond_trade_uuid"), InvestorUuid: f("investor_uuid"), MarketingAgentUuid: f("marketing_agent_uuid"),
		StockTradeUuid: f("stock_trade_uuid"), MutualFundTradeUuid: f("mutual_fund_trade_uuid"),
		Sort: q.Sort, Limit: q.Page.Limit(), Offset: q.Page.Offset()}
	qs := s.docs.Queries(ctx)
	rows, err := qs.ListDocumentsForActor(ctx, p)
	if err != nil {
		return nil, 0, database.MapError("list documents", err)
	}
	total, err := qs.CountDocumentsForActor(ctx, sqlc.CountDocumentsForActorParams{AllRights: p.AllRights, RoleUuid: p.RoleUuid,
		ScopeClientUuid: p.ScopeClientUuid, Q: p.Q, DocumentCategoryUuid: p.DocumentCategoryUuid, ClientUuid: p.ClientUuid,
		BondUuid: p.BondUuid, BondTradeUuid: p.BondTradeUuid, InvestorUuid: p.InvestorUuid, MarketingAgentUuid: p.MarketingAgentUuid,
		StockTradeUuid: p.StockTradeUuid, MutualFundTradeUuid: p.MutualFundTradeUuid})
	if err != nil {
		return nil, 0, database.MapError("count documents", err)
	}
	conv := make([]sqlc.GetDocumentForActorRow, len(rows))
	for i, r := range rows {
		conv[i] = sqlc.GetDocumentForActorRow(r)
	}
	out, err := s.respond(ctx, conv...)
	return out, total, err
}

// category checks that a document category (pfm_core) exists.
func (s *DocumentService) category(ctx context.Context, raw string) (uuid.UUID, error) {
	id, _ := uuid.Parse(raw)
	if _, err := database.IDByUUID(ctx, s.d.TX, "document_category", id); err != nil {
		return id, apperr.Invalid("document_category_uuid", "exists", "kategori dokumen tidak ditemukan")
	}
	return id, nil
}

func (s *DocumentService) canCreate(ctx context.Context, actor auth.Actor, category uuid.UUID) error {
	if actor.IsAdmin() {
		return nil
	}
	ok := false
	if actor.RoleUUID != nil {
		var err error
		if ok, err = s.docs.Queries(ctx).CategoryCreateRight(ctx, sqlc.CategoryCreateRightParams{CategoryUuid: &category,
			RoleUuid: actor.RoleUUID}); err != nil {
			return database.MapError("category right", err)
		}
	}
	if !ok {
		return apperr.Forbidden("role Anda tidak berhak menambah dokumen pada kategori ini")
	}
	return nil
}

// owner resolves the owner reference (at most one) and the client the
// document belongs to: the owner's client, else client_uuid, else the actor's client.
func (s *DocumentService) owner(ctx context.Context, actor auth.Actor, req dto.DocumentRequest) (*uuid.UUID, error) {
	var kind, raw string
	for k, v := range req.Owners() {
		if v == "" {
			continue
		}
		if kind != "" {
			return nil, apperr.Invalid("owner", "one", "isi paling banyak satu rujukan pemilik dokumen")
		}
		kind, raw = k, v
	}
	var client *uuid.UUID
	if kind != "" {
		id, _ := uuid.Parse(raw)
		if err := s.owners[kind](ctx, id); err != nil { // existence + tenant scope
			if errors.Is(err, apperr.ErrNotFound) {
				return nil, apperr.Invalid(kind+"_uuid", "exists", "data relasi tidak ditemukan")
			}
			return nil, err
		}
		c, err := s.d.TX.Queries(ctx).DocumentOwnerClient(ctx, sqlc.DocumentOwnerClientParams{Kind: kind, Owner: id})
		if err != nil {
			return nil, database.MapError("owner client", err)
		}
		client = &c
		if c == uuid.Nil {
			client = nil
		}
	}
	if req.ClientUUID != "" {
		id, _ := uuid.Parse(req.ClientUUID)
		if _, err := database.IDByUUID(ctx, s.d.TX, "client", id); err != nil {
			return nil, apperr.Invalid("client_uuid", "exists", "client tidak ditemukan")
		}
		if kind != "" && !sameClientUUID(client, &id) {
			return nil, apperr.Invalid("client_uuid", "same_client", "client harus sama dengan client pemilik dokumen")
		}
		client = &id
	}
	if scope := actor.ScopeClientUUID(); scope != nil {
		if client == nil {
			client = scope
		} else if *client != *scope {
			return nil, apperr.Forbidden("data berada di luar scope client Anda")
		}
	}
	return client, nil
}

// attach claims the uploaded file (same pfm_document transaction) and returns its id.
func (s *DocumentService) attach(ctx context.Context, raw string) (int64, error) {
	id, _ := uuid.Parse(raw)
	if err := s.d.Files.Attach(ctx, id, documentPurpose, "document_file_uuid"); err != nil {
		return 0, err
	}
	f, err := s.docs.Queries(ctx).GetFileObjectByUUID(ctx, id)
	return f.ID, database.MapError("document file", err)
}

func documentStatus(s string) int16 {
	if s == "inactive" {
		return 0
	}
	return 1
}

// Create stores a document in one pfm_document transaction.
func (s *DocumentService) Create(ctx context.Context, req dto.DocumentRequest) (dto.DocumentResponse, error) {
	actor, err := auth.MustActor(ctx)
	if err != nil {
		return dto.DocumentResponse{}, err
	}
	category, err := s.category(ctx, req.DocumentCategoryUUID)
	if err != nil {
		return dto.DocumentResponse{}, err
	}
	if err := s.canCreate(ctx, actor, category); err != nil {
		return dto.DocumentResponse{}, err
	}
	client, err := s.owner(ctx, actor, req)
	if err != nil {
		return dto.DocumentResponse{}, err
	}
	out := crud.NewID()
	err = s.docs.WithinTx(ctx, func(ctx context.Context) error {
		fileID, err := s.attach(ctx, req.DocumentFileUUID)
		if err != nil {
			return err
		}
		name := actor.AuditName()
		if _, err := s.docs.Queries(ctx).InsertDocument(ctx, sqlc.InsertDocumentParams{Uuid: out, DocumentName: &req.DocumentName,
			DocumentCategoryUuid: &category, Description: crud.Text(req.Description), DocumentFileID: &fileID,
			DocumentStatus: ptrInt16(documentStatus(req.Status)), ClientUuid: client, BondUuid: uuidPtr(req.BondUUID),
			BondTradeUuid: uuidPtr(req.BondTradeUUID), InvestorUuid: uuidPtr(req.InvestorUUID),
			MarketingAgentUuid: uuidPtr(req.MarketingAgentUUID), StockTradeUuid: uuidPtr(req.StockTradeUUID),
			MutualFundTradeUuid: uuidPtr(req.MutualFundTradeUUID), Actor: &name}); err != nil {
			return database.MapError("insert document", err)
		}
		return s.audit.Record(ctx, audit.Entry{Action: "document.create", Entity: "document", EntityUUID: out, Route: "POST /documents"})
	})
	if err != nil {
		return dto.DocumentResponse{}, err
	}
	return s.Get(ctx, out)
}

func ptrInt16(v int16) *int16 { return &v }

// locked locks a document inside the transaction, then loads it for the actor
// (scope and rights) and checks the ETag.
func (s *DocumentService) locked(ctx context.Context, actor auth.Actor, id uuid.UUID, expected time.Time) (sqlc.GetDocumentForActorRow, error) {
	if _, err := s.docs.Queries(ctx).LockDocument(ctx, id); err != nil {
		return sqlc.GetDocumentForActorRow{}, database.MapError("lock document", err)
	}
	cur, err := s.load(ctx, actor, id)
	if err != nil {
		return cur, err
	}
	if !cur.UpdatedAt.Equal(expected) {
		return cur, apperr.ErrPreconditionFailed
	}
	return cur, nil
}

// Update changes name, category, description, status or file; the previous
// values go to document_data_history in the same transaction.
func (s *DocumentService) Update(ctx context.Context, id uuid.UUID, req dto.DocumentRequest, expected time.Time) (dto.DocumentResponse, error) {
	actor, err := auth.MustActor(ctx)
	if err != nil {
		return dto.DocumentResponse{}, err
	}
	category, err := s.category(ctx, req.DocumentCategoryUUID)
	if err != nil {
		return dto.DocumentResponse{}, err
	}
	err = s.docs.WithinTx(ctx, func(ctx context.Context) error {
		cur, err := s.locked(ctx, actor, id, expected)
		if err != nil {
			return err
		}
		if !cur.CanUpdate {
			return apperr.Forbidden("role Anda tidak berhak mengubah dokumen ini")
		}
		for _, c := range []struct {
			cur        *uuid.UUID
			raw, field string
		}{{cur.ClientUuid, req.ClientUUID, "client_uuid"}, {cur.BondUuid, req.BondUUID, "bond_uuid"},
			{cur.BondTradeUuid, req.BondTradeUUID, "bond_trade_uuid"}, {cur.InvestorUuid, req.InvestorUUID, "investor_uuid"},
			{cur.MarketingAgentUuid, req.MarketingAgentUUID, "marketing_agent_uuid"}, {cur.StockTradeUuid, req.StockTradeUUID, "stock_trade_uuid"},
			{cur.MutualFundTradeUuid, req.MutualFundTradeUUID, "mutual_fund_trade_uuid"}} {
			if err := unchanged(c.cur, c.raw, c.field); err != nil {
				return err
			}
		}
		if cur.DocumentCategoryUuid == nil || *cur.DocumentCategoryUuid != category {
			if err := s.canCreate(ctx, actor, category); err != nil { // moving needs the right on the new category
				return err
			}
		}
		fileID := cur.DocumentFileID
		if cur.FileUuid == nil || cur.FileUuid.String() != req.DocumentFileUUID {
			newID, err := s.attach(ctx, req.DocumentFileUUID)
			if err != nil {
				return err
			}
			fileID = &newID
		}
		q, name, status := s.docs.Queries(ctx), actor.AuditName(), documentStatus(req.Status)
		if err := q.SnapshotDocument(ctx, sqlc.SnapshotDocumentParams{Uuid: crud.NewID(), DocumentName: &req.DocumentName,
			DocumentCategoryUuid: &category, Description: crud.Text(truncate255(req.Description)), DocumentStatus: &status,
			DocumentFileID: fileID, Actor: &name, ID: cur.ID}); err != nil {
			return database.MapError("document history", err)
		}
		if err := q.UpdateDocument(ctx, sqlc.UpdateDocumentParams{DocumentName: &req.DocumentName, DocumentCategoryUuid: &category,
			Description: crud.Text(req.Description), DocumentStatus: &status, DocumentFileID: fileID, Actor: &name, ID: cur.ID}); err != nil {
			return database.MapError("update document", err)
		}
		return s.audit.Record(ctx, audit.Entry{Action: "document.update", Entity: "document", EntityUUID: id, Route: "PUT /documents/{uuid}"})
	})
	if err != nil {
		return dto.DocumentResponse{}, err
	}
	return s.Get(ctx, id)
}

func truncate255(s string) string {
	r := []rune(s)
	if len(r) > 255 {
		return string(r[:255])
	}
	return s
}

// Delete soft-deletes a document that no task requirement (pfm_core) uses.
func (s *DocumentService) Delete(ctx context.Context, id uuid.UUID, expected time.Time) error {
	actor, err := auth.MustActor(ctx)
	if err != nil {
		return err
	}
	n, err := s.d.TX.Queries(ctx).CountTaskDocumentsByDocument(ctx, &id)
	if err != nil {
		return database.MapError("document references", err)
	}
	if n > 0 {
		return apperr.Conflict("dokumen masih dipakai oleh tugas")
	}
	return s.docs.WithinTx(ctx, func(ctx context.Context) error {
		cur, err := s.locked(ctx, actor, id, expected)
		if err != nil {
			return err
		}
		if !cur.CanDelete {
			return apperr.Forbidden("role Anda tidak berhak menghapus dokumen ini")
		}
		name := actor.AuditName()
		if err := s.docs.Queries(ctx).SoftDeleteDocument(ctx, sqlc.SoftDeleteDocumentParams{Actor: &name, ID: cur.ID}); err != nil {
			return database.MapError("delete document", err)
		}
		return s.audit.Record(ctx, audit.Entry{Action: "document.delete", Entity: "document", EntityUUID: id, Route: "DELETE /documents/{uuid}"})
	})
}

// DownloadURL returns a short-lived URL of the document file and audits the access.
func (s *DocumentService) DownloadURL(ctx context.Context, id uuid.UUID) (string, error) {
	actor, err := auth.MustActor(ctx)
	if err != nil {
		return "", err
	}
	cur, err := s.load(ctx, actor, id)
	if err != nil {
		return "", err
	}
	if !cur.CanDownload {
		return "", apperr.Forbidden("role Anda tidak berhak mengunduh dokumen ini")
	}
	if cur.DocumentFileID == nil {
		return "", apperr.NotFound("dokumen tidak memiliki file")
	}
	url, err := s.d.Files.PresignByID(ctx, *cur.DocumentFileID)
	if err != nil {
		return "", err
	}
	return url, s.audit.Record(ctx, audit.Entry{Action: "document.download", Entity: "document", EntityUUID: id,
		Route: "GET /documents/{uuid}/download"})
}

// unchanged rejects a different owner or client on update (both are fixed).
func unchanged(cur *uuid.UUID, raw, field string) error {
	if raw != "" && (cur == nil || cur.String() != raw) {
		return apperr.Conflict(field + " dokumen tidak dapat diubah")
	}
	return nil
}
