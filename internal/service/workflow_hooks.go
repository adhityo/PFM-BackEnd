package service

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"pfm-backend/internal/apperr"
	"pfm-backend/internal/db/sqlc"
	"pfm-backend/internal/dto"
	"pfm-backend/internal/model"
	"pfm-backend/internal/platform/database"
)

// Hand-written business rules attached to scaffolded M6 resources (tasks,
// newsletters, synchronization requests).

// Status codes (see cmd/scaffold/specs_m6.go).
const (
	TaskOpen       int16 = 0
	TaskInProgress int16 = 1
	TaskDone       int16 = 2
	TaskCancelled  int16 = 3

	AssignmentAssigned int16 = 0
	AssignmentDone     int16 = 1

	NewsletterDraft int16 = 0
	NewsletterSent  int16 = 1

	NotificationQueued int16 = 0
	NotificationOpened int16 = 1

	SyncPending    int16 = 0
	SyncProcessing int16 = 1
	SyncDone       int16 = 2
	SyncFailed     int16 = 3
)

// checkTask: end date not before start; the client is fixed once set (assignees and
// documents belong to it).
func checkTask(_ context.Context, _ Deps, req *dto.TaskRequest, cur *sqlc.GetTaskByUUIDRow) error {
	if cur != nil {
		if err := clientUnchanged(cur.ClientUuid, req.ClientUUID); err != nil {
			return err
		}
	}
	return checkDateRange(req.TaskStartDate, req.TaskEndDate, "task_end_date")
}

// taskClient returns the client (as UUID) of the task referenced by a request.
func taskClient(ctx context.Context, d Deps, raw string) (*uuid.UUID, error) {
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil, apperr.Invalid("task_uuid", "uuid", "harus berupa UUID yang valid")
	}
	c, err := d.TX.Queries(ctx).GetTaskClientUUID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperr.Invalid("task_uuid", "exists", "data relasi tidak ditemukan")
	}
	return c, database.MapError("task client", err)
}

// sameClientUUID compares two optional references (nil equals nil).
func sameClientUUID(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// checkTaskAssignment: the assignee (pfm_security) is an active user of the
// task's client, or a global user; a task without client goes to global users only.
func checkTaskAssignment(ctx context.Context, d Deps, req *dto.TaskAssignmentRequest, _ *sqlc.GetTaskAssignmentByUUIDRow) error {
	client, err := taskClient(ctx, d, req.TaskUUID)
	if err != nil {
		return err
	}
	userID, _ := uuid.Parse(req.UserUUID)
	u, err := d.Security.Queries(ctx).GetAssignee(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return apperr.Invalid("user_uuid", "exists", "pengguna tidak ditemukan")
	}
	if err != nil {
		return database.MapError("assignee", err)
	}
	if u.Status == nil || *u.Status != model.StatusActive {
		return apperr.Invalid("user_uuid", "active", "pengguna tidak aktif")
	}
	if u.ClientUuid != nil && !sameClientUUID(u.ClientUuid, client) {
		return apperr.Invalid("user_uuid", "same_client", "pengguna harus milik client tugas atau pengguna global")
	}
	return nil
}

// checkTaskDocument: a linked document (pfm_document) belongs to the task's
// client and to the requested category.
func checkTaskDocument(ctx context.Context, d Deps, req *dto.TaskDocumentRequest, _ *sqlc.GetTaskDocumentByUUIDRow) error {
	if req.DocumentUUID == "" {
		return nil
	}
	client, err := taskClient(ctx, d, req.TaskUUID)
	if err != nil {
		return err
	}
	docID, _ := uuid.Parse(req.DocumentUUID)
	doc, err := d.Docs.Queries(ctx).GetDocumentRef(ctx, docID)
	if errors.Is(err, pgx.ErrNoRows) {
		return apperr.Invalid("document_uuid", "exists", "dokumen tidak ditemukan")
	}
	if err != nil {
		return database.MapError("document", err)
	}
	if !sameClientUUID(doc.ClientUuid, client) {
		return apperr.Invalid("document_uuid", "same_client", "dokumen harus milik client tugas")
	}
	categoryID, err := database.RefID(ctx, d.TX, "document_category", req.DocumentCategoryUUID, "document_category_uuid")
	if err != nil {
		return err
	}
	category, err := d.TX.Queries(ctx).GetDocumentCategoryUUID(ctx, *categoryID)
	if err != nil {
		return database.MapError("document category", err)
	}
	if !sameClientUUID(doc.DocumentCategoryUuid, &category) {
		return apperr.Invalid("document_uuid", "category", "kategori dokumen tidak sesuai")
	}
	return nil
}

// refreshTaskDocumentStatus marks a requirement submitted once a document is linked.
func refreshTaskDocumentStatus(ctx context.Context, d Deps, _, after *sqlc.GetTaskDocumentByUUIDRow) error {
	if after == nil {
		return nil
	}
	return database.MapError("task document status", d.TX.Queries(ctx).SetTaskDocumentStatus(ctx, after.ID))
}

func checkNewsletter(ctx context.Context, d Deps, _ *dto.NewsletterRequest, cur *sqlc.GetNewsletterByUUIDRow) error {
	if cur == nil {
		return nil
	}
	return checkNewsletterDelete(ctx, d, cur)
}

// checkNewsletterDelete: a sent newsletter is what recipients download; it is frozen.
func checkNewsletterDelete(_ context.Context, _ Deps, cur *sqlc.GetNewsletterByUUIDRow) error {
	if statusOf(cur.Status) != NewsletterDraft {
		return apperr.Conflict("newsletter yang sudah dikirim tidak dapat diubah atau dihapus")
	}
	return nil
}

func checkSyncRequest(ctx context.Context, d Deps, _ *dto.SynchronizationRequestRequest, cur *sqlc.GetSynchronizationRequestByUUIDRow) error {
	if cur == nil {
		return nil
	}
	return checkSyncRequestDelete(ctx, d, cur)
}

// checkSyncRequestDelete: only a request still waiting for the worker can change.
func checkSyncRequestDelete(_ context.Context, _ Deps, cur *sqlc.GetSynchronizationRequestByUUIDRow) error {
	if statusOf(cur.Status) != SyncPending {
		return apperr.Conflict("hanya permintaan sinkronisasi yang masih pending yang dapat diubah atau dihapus")
	}
	return nil
}

// roleExists checks a role (pfm_security) referenced by UUID.
func roleExists(ctx context.Context, d Deps, raw string) error {
	id, _ := uuid.Parse(raw)
	if _, err := d.Security.Queries(ctx).GetRoleIDByUUID(ctx, id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.Invalid("role_uuid", "exists", "role tidak ditemukan")
		}
		return database.MapError("role", err)
	}
	return nil
}

// checkDocumentCategoryAuthorization: the category (pfm_core) and role (pfm_security) exist.
func checkDocumentCategoryAuthorization(ctx context.Context, d Deps, req *dto.DocumentCategoryAuthorizationTableRequest,
	_ *sqlc.GetDocumentCategoryAuthorizationTableByUUIDRow) error {
	id, _ := uuid.Parse(req.DocumentCategoryUUID)
	if _, err := database.IDByUUID(ctx, d.TX, "document_category", id); err != nil {
		return apperr.Invalid("document_category_uuid", "exists", "kategori dokumen tidak ditemukan")
	}
	return roleExists(ctx, d, req.RoleUUID)
}

// checkDocumentAuthorization: the role (pfm_security) exists.
func checkDocumentAuthorization(ctx context.Context, d Deps, req *dto.DocumentAuthorizationTableRequest,
	_ *sqlc.GetDocumentAuthorizationTableByUUIDRow) error {
	return roleExists(ctx, d, req.RoleUUID)
}
