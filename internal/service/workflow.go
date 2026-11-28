package service

import (
	"context"
	"errors"
	"fmt"
	htmltemplate "html/template"
	"io"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"pfm-backend/internal/apperr"
	"pfm-backend/internal/db/sqlc"
	"pfm-backend/internal/dto"
	"pfm-backend/internal/platform/audit"
	"pfm-backend/internal/platform/auth"
	"pfm-backend/internal/platform/crud"
	"pfm-backend/internal/platform/database"
	"pfm-backend/internal/platform/httpx"
	"pfm-backend/internal/platform/mail"
	"pfm-backend/internal/platform/security"
)

// NewsletterPath is the frontend page of the tracked download link; it calls
// GET /api/v1/public/newsletters/download?token=… (the API redirects to the PDF).
const NewsletterPath = "/newsletter"

// WorkflowService implements the M6 actions: task status and "my tasks",
// newsletter sending with tracked download links, and synchronization retry.
type WorkflowService struct {
	d       Deps
	tx      *database.TxManager
	audit   *audit.Recorder
	queue   *mail.Queue
	baseURL string
	now     func() time.Time
}

func NewWorkflowService(d Deps, rec *audit.Recorder, queue *mail.Queue, frontendBaseURL string) *WorkflowService {
	return &WorkflowService{d: d, tx: d.TX, audit: rec, queue: queue, baseURL: strings.TrimRight(frontendBaseURL, "/"), now: time.Now}
}

// View returns the API representation of an M6 record and its ETag time.
func (s *WorkflowService) View(ctx context.Context, kind string, id uuid.UUID) (any, time.Time, error) {
	switch kind {
	case "task":
		return TaskResource(s.d).View(ctx, s.audit, id)
	case "newsletter":
		return NewsletterResource(s.d).View(ctx, s.audit, id)
	case "notification":
		return NotificationResource(s.d).View(ctx, s.audit, id)
	default:
		return SynchronizationRequestResource(s.d).View(ctx, s.audit, id)
	}
}

// ---------------------------------------------------------------- tasks

// SetTaskStatus moves a task to another status (scope: the task's client).
func (s *WorkflowService) SetTaskStatus(ctx context.Context, id uuid.UUID, expected time.Time, req dto.TaskStatusRequest) error {
	return s.tx.WithinTx(ctx, func(ctx context.Context) error {
		q := s.tx.Queries(ctx)
		t, err := q.LockTask(ctx, id)
		if err != nil {
			return database.MapError("lock task", err)
		}
		if _, err := TaskResource(s.d).Store.Get(ctx, id); err != nil { // tenant scope
			return err
		}
		if !t.UpdatedAt.Equal(expected) {
			return apperr.ErrPreconditionFailed
		}
		status := int16(slices.Index(dto.TaskStatuses, req.Status))
		if statusOf(t.Status) == status {
			return apperr.Conflict("status tugas sudah " + req.Status)
		}
		name := actorName(ctx)
		if err := q.SetTaskStatus(ctx, sqlc.SetTaskStatusParams{Status: &status, Actor: &name, ID: t.ID}); err != nil {
			return database.MapError("task status", err)
		}
		return s.audit.Record(ctx, audit.Entry{Action: "task.status", Entity: "task", EntityUUID: id, Description: req.Status,
			Route: "POST /tasks/{uuid}/status"})
	})
}

// MyTasks lists the tasks assigned to the caller (no task:read needed).
func (s *WorkflowService) MyTasks(ctx context.Context, status string, p httpx.Page) ([]dto.MyTaskResponse, int64, error) {
	actor, err := auth.MustActor(ctx)
	if err != nil {
		return nil, 0, err
	}
	var st *int16
	if status != "" {
		i := slices.Index(dto.AssignmentStatuses, status)
		if i < 0 {
			return nil, 0, apperr.Validation(apperr.FieldError{Field: "status", Rule: "oneof", Message: "harus salah satu dari: assigned, done"})
		}
		v := int16(i)
		st = &v
	}
	user := actor.UserUUID
	q := s.tx.Queries(ctx)
	rows, err := q.ListMyTasks(ctx, sqlc.ListMyTasksParams{UserUuid: &user, Status: st, Limit: p.Limit(), Offset: p.Offset()})
	if err != nil {
		return nil, 0, database.MapError("my tasks", err)
	}
	total, err := q.CountMyTasks(ctx, sqlc.CountMyTasksParams{UserUuid: &user, Status: st})
	if err != nil {
		return nil, 0, database.MapError("count my tasks", err)
	}
	return dto.MyTasksFromRows(rows), total, nil
}

// CompleteMyAssignment marks the caller's own assignment done.
// The status check makes it safe without If-Match (the list carries no ETag).
func (s *WorkflowService) CompleteMyAssignment(ctx context.Context, id uuid.UUID, req dto.CompleteAssignmentRequest) error {
	actor, err := auth.MustActor(ctx)
	if err != nil {
		return err
	}
	return s.tx.WithinTx(ctx, func(ctx context.Context) error {
		q := s.tx.Queries(ctx)
		user := actor.UserUUID
		a, err := q.LockMyAssignment(ctx, sqlc.LockMyAssignmentParams{Uuid: id, UserUuid: &user})
		if err != nil {
			return database.MapError("my assignment", err) // another user's assignment: 404
		}
		if statusOf(a.Status) == AssignmentDone {
			return apperr.Conflict("penugasan sudah selesai")
		}
		name := actor.AuditName()
		if _, err := q.CompleteAssignment(ctx, sqlc.CompleteAssignmentParams{Notes: crud.Text(req.Notes), Actor: &name, ID: a.ID}); err != nil {
			return database.MapError("complete assignment", err)
		}
		return s.audit.Record(ctx, audit.Entry{Action: "task_assignment.done", Entity: "task_assignment", EntityUUID: id,
			Route: "POST /me/task-assignments/{uuid}/done"})
	})
}

// ---------------------------------------------------------------- newsletter

type recipient struct {
	ID          uuid.UUID
	Name, Email string
	Phone       *string
}

func (s *WorkflowService) recipients(ctx context.Context, kind string, client int64) ([]recipient, error) {
	q := s.tx.Queries(ctx)
	var out []recipient
	switch kind {
	case dto.RecipientInvestor:
		rows, err := q.InvestorRecipients(ctx, &client)
		for _, r := range rows {
			out = append(out, recipient{r.Uuid, r.Name, r.Email, r.Phone})
		}
		return out, database.MapError("recipients", err)
	case dto.RecipientAgent:
		rows, err := q.AgentRecipients(ctx, &client)
		for _, r := range rows {
			out = append(out, recipient{r.Uuid, r.Name, r.Email, r.Phone})
		}
		return out, database.MapError("recipients", err)
	default:
		rows, err := q.MemberRecipients(ctx, &client)
		for _, r := range rows {
			out = append(out, recipient{r.Uuid, r.Name, r.Email, r.Phone})
		}
		return out, database.MapError("recipients", err)
	}
}

const defaultNewsletterHTML = `<!doctype html>
<html lang="id"><body style="margin:0;padding:24px;background:#f5f6f8;font-family:Arial,Helvetica,sans-serif;color:#1f2937">
<table role="presentation" width="100%" style="max-width:560px;margin:0 auto;background:#ffffff;border-radius:8px;padding:32px">
<tr><td>
<p style="margin:0 0 16px">Halo {{nama}},</p>
<p style="margin:0 0 24px;line-height:1.5">Newsletter <strong>{{newsletter}}</strong> telah terbit.</p>
<p style="margin:0 0 24px"><a href="{{tautan}}" style="display:inline-block;background:#2563eb;color:#ffffff;text-decoration:none;padding:12px 20px;border-radius:6px">Unduh newsletter</a></p>
<p style="margin:0;font-size:13px;color:#6b7280">Atau buka tautan ini: {{tautan}}</p>
</td></tr></table></body></html>`

// template returns the newsletter's HTML template (or the default). It is read
// from S3 before any database transaction.
func (s *WorkflowService) template(ctx context.Context, file *uuid.UUID) (string, error) {
	if file == nil {
		return defaultNewsletterHTML, nil
	}
	rc, err := s.d.Files.OpenDocument(ctx, *file)
	if err != nil {
		return "", err
	}
	defer func() { _ = rc.Close() }()
	b, err := io.ReadAll(io.LimitReader(rc, int64(UploadPolicies["newsletter.email_template"].MaxBytes)))
	if err != nil {
		return "", fmt.Errorf("read email template: %w", err)
	}
	return string(b), nil
}

// render fills {{nama}}/{{name}}, {{newsletter}} and {{tautan}}/{{link}} with escaped values.
func render(tpl, name, newsletter, link string) (html, text string) {
	e := htmltemplate.HTMLEscapeString
	html = strings.NewReplacer("{{nama}}", e(name), "{{name}}", e(name), "{{newsletter}}", e(newsletter),
		"{{tautan}}", e(link), "{{link}}", e(link)).Replace(tpl)
	text = fmt.Sprintf("Halo %s,\n\nNewsletter %s telah terbit. Unduh di:\n%s\n\nPFM", name, newsletter, link)
	return html, text
}

// queueNewsletter queues the email with the download link of token raw (same transaction).
func (s *WorkflowService) queueNewsletter(ctx context.Context, tpl, newsletter, raw string, r recipient) error {
	link := s.baseURL + NewsletterPath + "?token=" + url.QueryEscape(raw)
	html, text := render(tpl, r.Name, newsletter, link)
	return s.queue.Enqueue(ctx, mail.Message{To: r.Email, Subject: newsletter, Text: text, HTML: html})
}

// SendNewsletter creates one notification per recipient (type + client) with
// an email carrying a tracked download link. Recipients already notified for
// this newsletter are skipped, so a send can be repeated for another client.
func (s *WorkflowService) SendNewsletter(ctx context.Context, id uuid.UUID, expected time.Time, req dto.NewsletterSendRequest) error {
	n, err := NewsletterResource(s.d).Store.Get(ctx, id)
	if err != nil {
		return err
	}
	if n.DocumentFileUuid == nil {
		return apperr.Invalid("document_file_uuid", "required", "newsletter belum memiliki file PDF")
	}
	clientUUID, _ := uuid.Parse(req.ClientUUID)
	client, err := ClientResource(s.d).Store.Get(ctx, clientUUID) // tenant scope
	if err != nil {
		return apperr.Invalid("client_uuid", "exists", "client tidak ditemukan")
	}
	tpl, err := s.template(ctx, n.EmailTemplateFileUuid)
	if err != nil {
		return err
	}
	people, err := s.recipients(ctx, req.RecipientType, client.ID)
	if err != nil {
		return err
	}
	if len(people) == 0 {
		return apperr.Invalid("recipient_type", "recipients", "tidak ada penerima dengan email untuk tipe dan client ini")
	}
	return s.tx.WithinTx(ctx, func(ctx context.Context) error {
		q := s.tx.Queries(ctx)
		nl, err := q.LockNewsletter(ctx, id)
		if err != nil {
			return database.MapError("lock newsletter", err)
		}
		if !nl.UpdatedAt.Equal(expected) {
			return apperr.ErrPreconditionFailed
		}
		name, title, sent := actorName(ctx), deref2(nl.NewsletterName), 0
		for _, r := range people {
			raw, hash, err := security.NewOpaqueToken()
			if err != nil {
				return err
			}
			ref, kind := r.ID.String(), req.RecipientType
			_, err = q.InsertNotification(ctx, sqlc.InsertNotificationParams{Uuid: crud.NewID(), NewsletterID: nl.ID,
				ClientID: &client.ID, RecipientType: &kind, ReferenceID: ref, RecipientName: &r.Name, RecipientEmail: &r.Email,
				RecipientHandphone: r.Phone, Message: &title, TokenHash: &hash, Actor: &name})
			switch {
			case errors.Is(err, pgx.ErrNoRows):
				continue // already notified for this newsletter: no second email
			case err != nil:
				return database.MapError("insert notification", err)
			}
			if err := s.queueNewsletter(ctx, tpl, title, raw, r); err != nil {
				return err
			}
			sent++
		}
		if sent == 0 {
			return apperr.Conflict("semua penerima sudah menerima newsletter ini")
		}
		if err := q.MarkNewsletterSent(ctx, sqlc.MarkNewsletterSentParams{Actor: &name, ID: nl.ID}); err != nil {
			return database.MapError("newsletter sent", err)
		}
		return s.audit.Record(ctx, audit.Entry{Action: "newsletter.send", Entity: "newsletter", EntityUUID: id,
			Description: fmt.Sprintf("%s, client %s, penerima %d", req.RecipientType, deref2(client.ClientCode), sent),
			Route:       "POST /newsletters/{uuid}/send"})
	})
}

// ResendNotification issues a new download link (the old one stops working) and queues the email again.
func (s *WorkflowService) ResendNotification(ctx context.Context, id uuid.UUID, expected time.Time) error {
	if _, err := NotificationResource(s.d).Store.Get(ctx, id); err != nil { // tenant scope
		return err
	}
	cur, err := s.tx.Queries(ctx).LockNotification(ctx, id)
	if err != nil {
		return database.MapError("notification", err)
	}
	tpl, err := s.template(ctx, cur.EmailTemplateFileUuid)
	if err != nil {
		return err
	}
	return s.tx.WithinTx(ctx, func(ctx context.Context) error {
		q := s.tx.Queries(ctx)
		n, err := q.LockNotification(ctx, id)
		if err != nil {
			return database.MapError("lock notification", err)
		}
		if !n.UpdatedAt.Equal(expected) {
			return apperr.ErrPreconditionFailed
		}
		if n.RecipientEmail == nil || strings.TrimSpace(*n.RecipientEmail) == "" {
			return apperr.Conflict("notifikasi tanpa alamat email")
		}
		raw, hash, err := security.NewOpaqueToken()
		if err != nil {
			return err
		}
		r := recipient{Name: deref2(n.RecipientName), Email: *n.RecipientEmail}
		if err := s.queueNewsletter(ctx, tpl, deref2(n.NewsletterName), raw, r); err != nil {
			return err
		}
		name := actorName(ctx)
		if err := q.SetNotificationToken(ctx, sqlc.SetNotificationTokenParams{TokenHash: &hash, Actor: &name, ID: n.ID}); err != nil {
			return database.MapError("notification token", err)
		}
		return s.audit.Record(ctx, audit.Entry{Action: "notification.resend", Entity: "notification", EntityUUID: id,
			Route: "POST /notifications/{uuid}/resend"})
	})
}

var errBadLink = apperr.NotFound("tautan tidak valid atau sudah diganti")

// DownloadNewsletter (public, rate limited) counts a download of the link's
// newsletter and returns a short-lived URL of its PDF. The token is the only credential.
func (s *WorkflowService) DownloadNewsletter(ctx context.Context, token string, ip *netip.Addr) (string, error) {
	if token == "" || len(token) > 200 {
		return "", errBadLink
	}
	var file *uuid.UUID
	err := s.tx.WithinTx(ctx, func(ctx context.Context) error {
		q := s.tx.Queries(ctx)
		hash := security.HashToken(token)
		n, err := q.NotificationByToken(ctx, &hash)
		if errors.Is(err, pgx.ErrNoRows) {
			return errBadLink
		}
		if err != nil {
			return database.MapError("notification", err)
		}
		file = n.DocumentFileUuid
		return database.MapError("count download", q.RecordNotificationDownload(ctx, sqlc.RecordNotificationDownloadParams{
			Uuid: crud.NewID(), NotificationID: n.ID, IpAddress: ip, RecipientName: n.RecipientName}))
	})
	if err != nil {
		return "", err
	}
	if file == nil {
		return "", errBadLink
	}
	return s.d.Files.PresignByUUID(ctx, *file)
}

// ---------------------------------------------------------------- synchronization

// RetrySync puts a failed request back in the queue (global users only).
func (s *WorkflowService) RetrySync(ctx context.Context, id uuid.UUID, expected time.Time) error {
	actor, err := auth.MustActor(ctx)
	if err != nil {
		return err
	}
	if err := requireGlobal(actor, "sinkronisasi"); err != nil {
		return err
	}
	return s.tx.WithinTx(ctx, func(ctx context.Context) error {
		q := s.tx.Queries(ctx)
		r, err := q.LockSyncRequest(ctx, id)
		if err != nil {
			return database.MapError("lock sync request", err)
		}
		if !r.UpdatedAt.Equal(expected) {
			return apperr.ErrPreconditionFailed
		}
		if statusOf(r.Status) != SyncFailed {
			return apperr.Conflict("hanya permintaan sinkronisasi yang gagal yang dapat diulang")
		}
		name := actor.AuditName()
		if err := q.RetrySyncRequest(ctx, sqlc.RetrySyncRequestParams{Actor: &name, ID: r.ID}); err != nil {
			return database.MapError("retry sync", err)
		}
		return s.audit.Record(ctx, audit.Entry{Action: "synchronization_request.retry", Entity: "synchronization_request",
			EntityUUID: id, Route: "POST /synchronization-requests/{uuid}/retry"})
	})
}
