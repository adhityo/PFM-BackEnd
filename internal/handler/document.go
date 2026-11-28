package handler

import (
	"github.com/gofiber/fiber/v3"

	"pfm-backend/internal/dto"
	"pfm-backend/internal/permission"
	"pfm-backend/internal/platform/auth"
	"pfm-backend/internal/platform/httpx"
	"pfm-backend/internal/service"
)

// DocumentHandler serves /documents (pfm_document, M6). Rights of the role on
// the document or its category apply on top of the permissions.
type DocumentHandler struct {
	v   httpx.Validator
	svc *service.DocumentService
}

func NewDocumentHandler(v httpx.Validator, svc *service.DocumentService) *DocumentHandler {
	return &DocumentHandler{v: v, svc: svc}
}

func (h *DocumentHandler) Register(r *auth.Router) {
	g := r.Group("/documents")
	g.Get("", permission.DocumentRead, h.List)
	g.Post("", permission.DocumentCreate, h.Create)
	g.Get("/:uuid", permission.DocumentRead, h.Get)
	g.Put("/:uuid", permission.DocumentUpdate, h.Update)
	g.Delete("/:uuid", permission.DocumentDelete, h.Delete)
	g.Get("/:uuid/download", permission.DocumentRead, h.Download)
}

func (h *DocumentHandler) List(c fiber.Ctx) error {
	q, err := httpx.ParseListQuery(c, service.DocumentSorts, "-created_at", service.DocumentFilters...)
	if err != nil {
		return err
	}
	items, total, err := h.svc.List(c.Context(), q)
	if err != nil {
		return err
	}
	return httpx.List(c, items, q.Page, total)
}

func (h *DocumentHandler) Get(c fiber.Ctx) error {
	id, err := httpx.UUIDParam(c, "uuid")
	if err != nil {
		return err
	}
	out, err := h.svc.Get(c.Context(), id)
	if err != nil {
		return err
	}
	httpx.SetETag(c, out.UpdatedAt)
	return httpx.OK(c, out)
}

func (h *DocumentHandler) Create(c fiber.Ctx) error {
	var req dto.DocumentRequest
	if err := httpx.BindJSON(c, h.v, &req); err != nil {
		return err
	}
	out, err := h.svc.Create(c.Context(), req)
	if err != nil {
		return err
	}
	httpx.SetETag(c, out.UpdatedAt)
	return httpx.Created(c, "/api/v1/documents/"+out.UUID.String(), out)
}

func (h *DocumentHandler) Update(c fiber.Ctx) error {
	id, err := httpx.UUIDParam(c, "uuid")
	if err != nil {
		return err
	}
	expected, err := httpx.IfMatch(c)
	if err != nil {
		return err
	}
	var req dto.DocumentRequest
	if err := httpx.BindJSON(c, h.v, &req); err != nil {
		return err
	}
	out, err := h.svc.Update(c.Context(), id, req, expected)
	if err != nil {
		return err
	}
	httpx.SetETag(c, out.UpdatedAt)
	return httpx.OK(c, out)
}

func (h *DocumentHandler) Delete(c fiber.Ctx) error {
	id, err := httpx.UUIDParam(c, "uuid")
	if err != nil {
		return err
	}
	expected, err := httpx.IfMatch(c)
	if err != nil {
		return err
	}
	if err := h.svc.Delete(c.Context(), id, expected); err != nil {
		return err
	}
	return httpx.NoContent(c)
}

func (h *DocumentHandler) Download(c fiber.Ctx) error {
	id, err := httpx.UUIDParam(c, "uuid")
	if err != nil {
		return err
	}
	url, err := h.svc.DownloadURL(c.Context(), id)
	if err != nil {
		return err
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.Redirect().Status(fiber.StatusFound).To(url)
}
