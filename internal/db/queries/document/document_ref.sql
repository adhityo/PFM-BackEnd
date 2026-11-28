-- Lookups of documents from other modules (task_document, M6).

-- name: GetDocumentRef :one
SELECT id, uuid, client_uuid, document_category_uuid FROM document WHERE uuid = $1 AND deleted_at IS NULL;
