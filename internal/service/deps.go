package service

import (
	"pfm-backend/internal/platform/audit"
	"pfm-backend/internal/platform/database"
)

// Deps are the shared dependencies of scaffolded resources and their hooks.
// TX is pfm_core, where every scaffolded table lives; Security (pfm_security)
// and Docs (pfm_document) are used only for cross-database integrity checks
// (no FK across databases).
type Deps struct {
	TX       *database.TxManager
	Security *database.TxManager
	Docs     *database.TxManager
	DocAudit *audit.Recorder // audit of pfm_document tables (written in their own transaction)
	Files    *FileService
}
