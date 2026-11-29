package handler

import (
	"maps"
	"slices"

	"github.com/gofiber/fiber/v3"

	"pfm-backend/internal/apperr"
	"pfm-backend/internal/platform/auth"
	"pfm-backend/internal/platform/httpx"
	"pfm-backend/internal/service"
)

// DashboardHandler serves the home page summary.
type DashboardHandler struct {
	svc *service.DashboardService
}

func NewDashboardHandler(svc *service.DashboardService) *DashboardHandler {
	return &DashboardHandler{svc: svc}
}

// Register: any session may open the dashboard; each section is filtered by
// the actor's read permissions in the service.
func (h *DashboardHandler) Register(r *auth.Router) {
	r.Authenticated(fiber.MethodGet, "/dashboard", h.Summary)
}

func (h *DashboardHandler) Summary(c fiber.Ctx) error {
	if q := c.Queries(); len(q) > 0 {
		field := slices.Sorted(maps.Keys(q))[0]
		return apperr.Validation(apperr.FieldError{Field: field, Rule: "unknown", Message: "parameter tidak dikenal"})
	}
	out, err := h.svc.Summary(c.Context())
	if err != nil {
		return err
	}
	return httpx.OK(c, out)
}
