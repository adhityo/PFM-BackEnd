package service

import (
	"context"

	"github.com/google/uuid"

	"pfm-backend/internal/dto"
	"pfm-backend/internal/model"
	"pfm-backend/internal/platform/auth"
	"pfm-backend/internal/repository"
)

// ActivityLogService reads the audit trail.
type ActivityLogService struct {
	logs repository.ActivityLogRepository
}

func NewActivityLogService(logs repository.ActivityLogRepository) *ActivityLogService {
	return &ActivityLogService{logs: logs}
}

// ActivityLogSorts is the sort whitelist for activity logs.
var ActivityLogSorts = []string{"-log_time", "log_time"}

// List returns the audit trail; users bound to a client see their client's events only.
func (s *ActivityLogService) List(ctx context.Context, f model.ActivityLogFilter, p model.Paging) ([]dto.ActivityLogResponse, int64, error) {
	actor, err := auth.MustActor(ctx)
	if err != nil {
		return nil, 0, err
	}
	f.ScopeClientUUID = actor.ScopeClientUUID()
	logs, total, err := s.logs.List(ctx, f, p)
	if err != nil {
		return nil, 0, err
	}
	out := make([]dto.ActivityLogResponse, 0, len(logs))
	for _, l := range logs {
		out = append(out, dto.ActivityLogFromModel(l))
	}
	return out, total, nil
}

func (s *ActivityLogService) Get(ctx context.Context, id uuid.UUID) (dto.ActivityLogResponse, error) {
	actor, err := auth.MustActor(ctx)
	if err != nil {
		return dto.ActivityLogResponse{}, err
	}
	l, err := s.logs.GetByUUID(ctx, id, actor.ScopeClientUUID())
	if err != nil {
		return dto.ActivityLogResponse{}, err
	}
	return dto.ActivityLogFromModel(l), nil
}
