package dto

import (
	"strings"
	"time"

	"github.com/google/uuid"

	"pfm-backend/internal/db/sqlc"
)

// DocumentRequest creates or updates a document (pfm_document). The owner
// (at most one *_uuid reference) and client are fixed at creation: on update
// they must be sent unchanged or left empty.
type DocumentRequest struct {
	DocumentName         string `json:"document_name"          validate:"required,max=255,safe_text"`
	DocumentCategoryUUID string `json:"document_category_uuid" validate:"required,uuid"`
	Description          string `json:"description"            validate:"omitempty,max=10000,safe_text"`
	Status               string `json:"status"                 validate:"omitempty,oneof=active inactive"`
	DocumentFileUUID     string `json:"document_file_uuid"     validate:"required,uuid"`
	ClientUUID           string `json:"client_uuid"            validate:"omitempty,uuid"`
	BondUUID             string `json:"bond_uuid"              validate:"omitempty,uuid"`
	BondTradeUUID        string `json:"bond_trade_uuid"        validate:"omitempty,uuid"`
	InvestorUUID         string `json:"investor_uuid"          validate:"omitempty,uuid"`
	MarketingAgentUUID   string `json:"marketing_agent_uuid"   validate:"omitempty,uuid"`
	StockTradeUUID       string `json:"stock_trade_uuid"       validate:"omitempty,uuid"`
	MutualFundTradeUUID  string `json:"mutual_fund_trade_uuid" validate:"omitempty,uuid"`
}

func (r *DocumentRequest) Normalize() {
	r.DocumentName = strings.TrimSpace(r.DocumentName)
	r.Description = strings.TrimSpace(r.Description)
	r.Status = strings.TrimSpace(r.Status)
}

// Owners lists the owner references as kind -> raw UUID (kind = table name).
func (r *DocumentRequest) Owners() map[string]string {
	return map[string]string{"bond": r.BondUUID, "bond_trade": r.BondTradeUUID, "investor": r.InvestorUUID,
		"marketing_agent": r.MarketingAgentUUID, "stock_trade": r.StockTradeUUID, "mutual_fund_trade": r.MutualFundTradeUUID}
}

// DocumentFile describes the stored file of a document.
type DocumentFile struct {
	UUID      uuid.UUID `json:"uuid"`
	Name      string    `json:"name"`
	MimeType  string    `json:"mime_type"`
	SizeBytes int64     `json:"size_bytes"`
}

// DocumentRights are the caller's rights on a document (role rights; ADMIN all),
// so the UI can show only the allowed actions.
type DocumentRights struct {
	Read     bool `json:"read"`
	Update   bool `json:"update"`
	Delete   bool `json:"delete"`
	Download bool `json:"download"`
}

type DocumentResponse struct {
	UUID                 uuid.UUID      `json:"uuid"`
	DocumentName         *string        `json:"document_name"`
	DocumentCategoryUUID *uuid.UUID     `json:"document_category_uuid"`
	DocumentCategoryName *string        `json:"document_category_name"`
	DocumentCategoryCode *string        `json:"document_category_code"`
	Description          *string        `json:"description"`
	Status               string         `json:"status"`
	ClientUUID           *uuid.UUID     `json:"client_uuid"`
	BondUUID             *uuid.UUID     `json:"bond_uuid"`
	BondTradeUUID        *uuid.UUID     `json:"bond_trade_uuid"`
	InvestorUUID         *uuid.UUID     `json:"investor_uuid"`
	MarketingAgentUUID   *uuid.UUID     `json:"marketing_agent_uuid"`
	StockTradeUUID       *uuid.UUID     `json:"stock_trade_uuid"`
	MutualFundTradeUUID  *uuid.UUID     `json:"mutual_fund_trade_uuid"`
	File                 *DocumentFile  `json:"file"`
	Rights               DocumentRights `json:"rights"`
	CreatedAt            time.Time      `json:"created_at"`
	UpdatedAt            time.Time      `json:"updated_at"`
}

// DocumentStatusName maps document_status (0 inactive, 1 active).
func DocumentStatusName(s *int16) string {
	if s != nil && *s == 0 {
		return "inactive"
	}
	return "active"
}

// DocumentFromRow converts a document row; category labels come from pfm_core.
func DocumentFromRow(r sqlc.GetDocumentForActorRow, categories map[uuid.UUID]sqlc.DocumentCategoryNamesRow) DocumentResponse {
	out := DocumentResponse{UUID: r.Uuid, DocumentName: r.DocumentName, DocumentCategoryUUID: r.DocumentCategoryUuid,
		Description: r.Description, Status: DocumentStatusName(r.DocumentStatus), ClientUUID: r.ClientUuid,
		BondUUID: r.BondUuid, BondTradeUUID: r.BondTradeUuid, InvestorUUID: r.InvestorUuid,
		MarketingAgentUUID: r.MarketingAgentUuid, StockTradeUUID: r.StockTradeUuid, MutualFundTradeUUID: r.MutualFundTradeUuid,
		Rights:    DocumentRights{Read: r.CanRead, Update: r.CanUpdate, Delete: r.CanDelete, Download: r.CanDownload},
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
	if r.DocumentCategoryUuid != nil {
		if c, ok := categories[*r.DocumentCategoryUuid]; ok {
			out.DocumentCategoryName, out.DocumentCategoryCode = c.DocumentCategoryName, c.DocumentCategoryCode
		}
	}
	if r.FileUuid != nil {
		out.File = &DocumentFile{UUID: *r.FileUuid, Name: deref(r.FileName), MimeType: deref(r.FileMimeType), SizeBytes: derefInt(r.FileSizeBytes)}
	}
	return out
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func derefInt(v *int64) int64 {
	if v == nil {
		return 0
	}
	return *v
}
