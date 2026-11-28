package handler

import (
	"net/netip"

	"github.com/gofiber/fiber/v3"

	"pfm-backend/internal/dto"
	"pfm-backend/internal/permission"
	"pfm-backend/internal/platform/auth"
	"pfm-backend/internal/platform/httpx"
	"pfm-backend/internal/service"
)

// WorkflowHandler serves the M6 actions: task status, the caller's tasks,
// newsletter sending and its public download link, synchronization retry.
type WorkflowHandler struct {
	txActions
	svc *service.WorkflowService
}

func NewWorkflowHandler(v httpx.Validator, svc *service.WorkflowService) *WorkflowHandler {
	return &WorkflowHandler{txActions: txActions{v: v, view: svc.View}, svc: svc}
}

// Register mounts the routes; limiter guards the public download link.
func (h *WorkflowHandler) Register(r *auth.Router, limiter fiber.Handler) {
	r.Group("/tasks").Post("/:uuid/status", permission.TaskUpdate, h.action("task", withBody(h.txActions, h.svc.SetTaskStatus)))
	r.Authenticated(fiber.MethodGet, "/me/tasks", h.MyTasks)
	r.Authenticated(fiber.MethodPost, "/me/task-assignments/:uuid/done", h.CompleteAssignment)
	r.Group("/newsletters").Post("/:uuid/send", permission.NewsletterSend, h.action("newsletter", withBody(h.txActions, h.svc.SendNewsletter)))
	r.Group("/notifications").Post("/:uuid/resend", permission.NotificationResend, h.action("notification", h.noBody(h.svc.ResendNotification)))
	r.Group("/synchronization-requests").Post("/:uuid/retry", permission.SyncRetry,
		h.action("synchronization_request", h.noBody(h.svc.RetrySync)))
	r.Public(fiber.MethodGet, "/public/newsletters/download", limiter, h.DownloadNewsletter)
}

func (h *WorkflowHandler) MyTasks(c fiber.Ctx) error {
	q, err := httpx.ParseListQuery(c, []string{"task_end_date"}, "task_end_date", "status")
	if err != nil {
		return err
	}
	items, total, err := h.svc.MyTasks(c.Context(), c.Query("status"), q.Page)
	if err != nil {
		return err
	}
	return httpx.List(c, items, q.Page, total)
}

func (h *WorkflowHandler) CompleteAssignment(c fiber.Ctx) error {
	id, err := httpx.UUIDParam(c, "uuid")
	if err != nil {
		return err
	}
	var req dto.CompleteAssignmentRequest
	if len(c.Body()) > 0 {
		if err := httpx.BindJSON(c, h.v, &req); err != nil {
			return err
		}
	}
	if err := h.svc.CompleteMyAssignment(c.Context(), id, req); err != nil {
		return err
	}
	return httpx.NoContent(c)
}

// DownloadNewsletter counts the download and redirects to the newsletter PDF.
func (h *WorkflowHandler) DownloadNewsletter(c fiber.Ctx) error {
	var ip *netip.Addr
	if a, err := netip.ParseAddr(c.IP()); err == nil {
		ip = &a
	}
	url, err := h.svc.DownloadNewsletter(c.Context(), c.Query("token"), ip)
	if err != nil {
		return err
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.Redirect().Status(fiber.StatusFound).To(url)
}
