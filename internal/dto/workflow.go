package dto

import (
	"strings"
	"time"

	"github.com/google/uuid"

	"pfm-backend/internal/db/sqlc"
	"pfm-backend/internal/platform/httpx"
)

// Status names of M6 records, by code (cmd/scaffold/specs_m6.go).
var (
	TaskStatuses       = []string{"open", "in_progress", "done", "cancelled"}
	AssignmentStatuses = []string{"assigned", "done"}
)

// Newsletter recipient types.
const (
	RecipientInvestor = "INVESTOR"
	RecipientAgent    = "AGENT"
	RecipientMember   = "MEMBER"
)

// TaskStatusRequest moves a task (POST /tasks/{uuid}/status).
type TaskStatusRequest struct {
	Status string `json:"status" validate:"required,oneof=open in_progress done cancelled"`
}

// CompleteAssignmentRequest closes the caller's assignment with an optional note.
type CompleteAssignmentRequest struct {
	Notes string `json:"notes" validate:"omitempty,max=255,safe_text"`
}

func (r *CompleteAssignmentRequest) Normalize() { r.Notes = strings.TrimSpace(r.Notes) }

// NewsletterSendRequest picks the recipients: every person of a type with an
// email within a client.
type NewsletterSendRequest struct {
	RecipientType string `json:"recipient_type" validate:"required,oneof=INVESTOR AGENT MEMBER"`
	ClientUUID    string `json:"client_uuid"    validate:"required,uuid"`
}

// MyTaskResponse is one assignment of the caller with its task (GET /me/tasks).
type MyTaskResponse struct {
	AssignmentUUID   uuid.UUID   `json:"assignment_uuid"`
	AssignmentStatus string      `json:"assignment_status"`
	AssignmentDate   *httpx.Date `json:"assignment_date"`
	Notes            *string     `json:"notes"`
	TaskUUID         uuid.UUID   `json:"task_uuid"`
	TaskSubject      *string     `json:"task_subject"`
	Description      *string     `json:"description"`
	PriorityLevel    *int16      `json:"priority_level"`
	TaskStatus       string      `json:"task_status"`
	TaskStartDate    *httpx.Date `json:"task_start_date"`
	TaskEndDate      *httpx.Date `json:"task_end_date"`
	ClientUUID       *uuid.UUID  `json:"client_uuid"`
	ClientName       *string     `json:"client_name"`
	UpdatedAt        time.Time   `json:"updated_at"`
}

func statusName(code *int16, names []string) string {
	i := 0
	if code != nil {
		i = int(*code)
	}
	if i < 0 || i >= len(names) {
		return ""
	}
	return names[i]
}

func MyTasksFromRows(rows []sqlc.ListMyTasksRow) []MyTaskResponse {
	out := make([]MyTaskResponse, len(rows))
	for i, r := range rows {
		out[i] = MyTaskResponse{AssignmentUUID: r.AssignmentUuid, AssignmentStatus: statusName(r.AssignmentStatus, AssignmentStatuses),
			AssignmentDate: httpx.DateOf(r.AssignmentDate), Notes: r.Notes, TaskUUID: r.TaskUuid, TaskSubject: r.TaskSubject,
			Description: r.Description, PriorityLevel: r.PriorityLevel, TaskStatus: statusName(r.TaskStatus, TaskStatuses),
			TaskStartDate: httpx.DateOf(r.TaskStartDate), TaskEndDate: httpx.DateOf(r.TaskEndDate), ClientUUID: r.ClientUuid,
			ClientName: r.ClientName, UpdatedAt: r.UpdatedAt}
	}
	return out
}
