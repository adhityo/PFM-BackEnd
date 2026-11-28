-- Document module (M6). Rights of a role: an active row in document_authorization_table
-- (per document) overrides the row in document_category_authorization_table (per category);
-- without any row the role has no right. `all_rights` (ADMIN) bypasses them.

-- name: GetDocumentForActor :one
SELECT d.id, d.uuid, d.document_name, d.document_category_uuid, d.description, d.document_status, d.client_uuid,
       d.bond_uuid, d.bond_trade_uuid, d.investor_uuid, d.marketing_agent_uuid, d.stock_trade_uuid, d.mutual_fund_trade_uuid,
       d.document_file_id, f.uuid AS file_uuid, f.original_name AS file_name, f.mime_type AS file_mime_type,
       f.size_bytes AS file_size_bytes, d.created_at, d.updated_at,
       (sqlc.arg('all_rights')::boolean OR COALESCE(da.read_auth, dca.read_auth, FALSE))::boolean AS can_read,
       (sqlc.arg('all_rights')::boolean OR COALESCE(da.update_auth, dca.update_auth, FALSE))::boolean AS can_update,
       (sqlc.arg('all_rights')::boolean OR COALESCE(da.delete_auth, dca.delete_auth, FALSE))::boolean AS can_delete,
       (sqlc.arg('all_rights')::boolean OR COALESCE(da.download_auth, dca.download_auth, FALSE))::boolean AS can_download
FROM document d
LEFT JOIN file_object f ON f.id = d.document_file_id
LEFT JOIN document_authorization_table da ON da.document_id = d.id AND da.role_uuid = sqlc.narg('role_uuid')
     AND da.deleted_at IS NULL AND COALESCE(da.status, 1) = 1
LEFT JOIN document_category_authorization_table dca ON dca.document_category_uuid = d.document_category_uuid
     AND dca.role_uuid = sqlc.narg('role_uuid') AND dca.deleted_at IS NULL AND COALESCE(dca.status, 1) = 1
WHERE d.uuid = sqlc.arg('uuid') AND d.deleted_at IS NULL
  AND (sqlc.narg('scope_client_uuid')::uuid IS NULL OR d.client_uuid = sqlc.narg('scope_client_uuid'));

-- name: ListDocumentsForActor :many
-- Only documents the role may read.
SELECT d.id, d.uuid, d.document_name, d.document_category_uuid, d.description, d.document_status, d.client_uuid,
       d.bond_uuid, d.bond_trade_uuid, d.investor_uuid, d.marketing_agent_uuid, d.stock_trade_uuid, d.mutual_fund_trade_uuid,
       d.document_file_id, f.uuid AS file_uuid, f.original_name AS file_name, f.mime_type AS file_mime_type,
       f.size_bytes AS file_size_bytes, d.created_at, d.updated_at,
       TRUE AS can_read,
       (sqlc.arg('all_rights')::boolean OR COALESCE(da.update_auth, dca.update_auth, FALSE))::boolean AS can_update,
       (sqlc.arg('all_rights')::boolean OR COALESCE(da.delete_auth, dca.delete_auth, FALSE))::boolean AS can_delete,
       (sqlc.arg('all_rights')::boolean OR COALESCE(da.download_auth, dca.download_auth, FALSE))::boolean AS can_download
FROM document d
LEFT JOIN file_object f ON f.id = d.document_file_id
LEFT JOIN document_authorization_table da ON da.document_id = d.id AND da.role_uuid = sqlc.narg('role_uuid')
     AND da.deleted_at IS NULL AND COALESCE(da.status, 1) = 1
LEFT JOIN document_category_authorization_table dca ON dca.document_category_uuid = d.document_category_uuid
     AND dca.role_uuid = sqlc.narg('role_uuid') AND dca.deleted_at IS NULL AND COALESCE(dca.status, 1) = 1
WHERE d.deleted_at IS NULL
  AND (sqlc.arg('all_rights')::boolean OR COALESCE(da.read_auth, dca.read_auth, FALSE))
  AND (sqlc.narg('scope_client_uuid')::uuid IS NULL OR d.client_uuid = sqlc.narg('scope_client_uuid'))
  AND (sqlc.narg('q')::text IS NULL OR d.document_name ILIKE '%' || sqlc.narg('q') || '%' ESCAPE '\')
  AND (sqlc.narg('document_category_uuid')::uuid IS NULL OR d.document_category_uuid = sqlc.narg('document_category_uuid'))
  AND (sqlc.narg('client_uuid')::uuid IS NULL OR d.client_uuid = sqlc.narg('client_uuid'))
  AND (sqlc.narg('bond_uuid')::uuid IS NULL OR d.bond_uuid = sqlc.narg('bond_uuid'))
  AND (sqlc.narg('bond_trade_uuid')::uuid IS NULL OR d.bond_trade_uuid = sqlc.narg('bond_trade_uuid'))
  AND (sqlc.narg('investor_uuid')::uuid IS NULL OR d.investor_uuid = sqlc.narg('investor_uuid'))
  AND (sqlc.narg('marketing_agent_uuid')::uuid IS NULL OR d.marketing_agent_uuid = sqlc.narg('marketing_agent_uuid'))
  AND (sqlc.narg('stock_trade_uuid')::uuid IS NULL OR d.stock_trade_uuid = sqlc.narg('stock_trade_uuid'))
  AND (sqlc.narg('mutual_fund_trade_uuid')::uuid IS NULL OR d.mutual_fund_trade_uuid = sqlc.narg('mutual_fund_trade_uuid'))
ORDER BY
  CASE WHEN sqlc.arg('sort')::text = 'document_name' THEN d.document_name END ASC,
  CASE WHEN sqlc.arg('sort')::text = '-document_name' THEN d.document_name END DESC,
  CASE WHEN sqlc.arg('sort')::text = 'created_at' THEN d.created_at END ASC,
  d.created_at DESC, d.id DESC
LIMIT sqlc.arg('limit') OFFSET sqlc.arg('offset');

-- name: CountDocumentsForActor :one
SELECT count(*)
FROM document d
LEFT JOIN document_authorization_table da ON da.document_id = d.id AND da.role_uuid = sqlc.narg('role_uuid')
     AND da.deleted_at IS NULL AND COALESCE(da.status, 1) = 1
LEFT JOIN document_category_authorization_table dca ON dca.document_category_uuid = d.document_category_uuid
     AND dca.role_uuid = sqlc.narg('role_uuid') AND dca.deleted_at IS NULL AND COALESCE(dca.status, 1) = 1
WHERE d.deleted_at IS NULL
  AND (sqlc.arg('all_rights')::boolean OR COALESCE(da.read_auth, dca.read_auth, FALSE))
  AND (sqlc.narg('scope_client_uuid')::uuid IS NULL OR d.client_uuid = sqlc.narg('scope_client_uuid'))
  AND (sqlc.narg('q')::text IS NULL OR d.document_name ILIKE '%' || sqlc.narg('q') || '%' ESCAPE '\')
  AND (sqlc.narg('document_category_uuid')::uuid IS NULL OR d.document_category_uuid = sqlc.narg('document_category_uuid'))
  AND (sqlc.narg('client_uuid')::uuid IS NULL OR d.client_uuid = sqlc.narg('client_uuid'))
  AND (sqlc.narg('bond_uuid')::uuid IS NULL OR d.bond_uuid = sqlc.narg('bond_uuid'))
  AND (sqlc.narg('bond_trade_uuid')::uuid IS NULL OR d.bond_trade_uuid = sqlc.narg('bond_trade_uuid'))
  AND (sqlc.narg('investor_uuid')::uuid IS NULL OR d.investor_uuid = sqlc.narg('investor_uuid'))
  AND (sqlc.narg('marketing_agent_uuid')::uuid IS NULL OR d.marketing_agent_uuid = sqlc.narg('marketing_agent_uuid'))
  AND (sqlc.narg('stock_trade_uuid')::uuid IS NULL OR d.stock_trade_uuid = sqlc.narg('stock_trade_uuid'))
  AND (sqlc.narg('mutual_fund_trade_uuid')::uuid IS NULL OR d.mutual_fund_trade_uuid = sqlc.narg('mutual_fund_trade_uuid'));

-- name: CategoryCreateRight :one
-- Whether a role may create documents of a category (category rights only).
SELECT EXISTS (SELECT 1 FROM document_category_authorization_table
               WHERE document_category_uuid = sqlc.arg('category_uuid') AND role_uuid = sqlc.arg('role_uuid')
                 AND create_auth AND deleted_at IS NULL AND COALESCE(status, 1) = 1);

-- name: LockDocument :one
SELECT id, updated_at FROM document WHERE uuid = $1 AND deleted_at IS NULL FOR UPDATE;

-- name: InsertDocument :one
INSERT INTO document (uuid, document_name, document_category_uuid, description, document_file_id, document_status,
                      client_uuid, bond_uuid, bond_trade_uuid, investor_uuid, marketing_agent_uuid, stock_trade_uuid,
                      mutual_fund_trade_uuid, created_by, updated_by)
VALUES (sqlc.arg('uuid'), sqlc.arg('document_name'), sqlc.arg('document_category_uuid'), sqlc.narg('description'),
        sqlc.arg('document_file_id'), sqlc.arg('document_status'), sqlc.narg('client_uuid'), sqlc.narg('bond_uuid'),
        sqlc.narg('bond_trade_uuid'), sqlc.narg('investor_uuid'), sqlc.narg('marketing_agent_uuid'),
        sqlc.narg('stock_trade_uuid'), sqlc.narg('mutual_fund_trade_uuid'), sqlc.arg('actor'), sqlc.arg('actor'))
RETURNING id;

-- name: SnapshotDocument :exec
-- Before an update: previous values next to the new ones (document_data_history).
INSERT INTO document_data_history (uuid, document_id, document_name, document_category_uuid, description, document_status,
                                   document_file_id, previous_document_name, previous_document_category_uuid,
                                   previous_description, previous_document_file_id, bond_trade_uuid, investor_uuid,
                                   marketing_agent_uuid, mutual_fund_trade_uuid, stock_trade_uuid, created_by, updated_by)
SELECT sqlc.arg('uuid'), d.id, sqlc.arg('document_name'), sqlc.arg('document_category_uuid'), sqlc.narg('description'),
       sqlc.arg('document_status'), sqlc.arg('document_file_id'), d.document_name, d.document_category_uuid,
       left(d.description, 255), d.document_file_id, d.bond_trade_uuid, d.investor_uuid, d.marketing_agent_uuid,
       d.mutual_fund_trade_uuid, d.stock_trade_uuid, sqlc.arg('actor'), sqlc.arg('actor')
FROM document d WHERE d.id = sqlc.arg('id');

-- name: UpdateDocument :exec
UPDATE document
SET document_name = sqlc.arg('document_name'), document_category_uuid = sqlc.arg('document_category_uuid'),
    description = sqlc.narg('description'), document_status = sqlc.arg('document_status'),
    document_file_id = sqlc.arg('document_file_id'), updated_by = sqlc.arg('actor')
WHERE id = sqlc.arg('id');

-- name: SoftDeleteDocument :exec
UPDATE document SET deleted_at = now(), deleted_by = sqlc.arg('actor') WHERE id = sqlc.arg('id');

-- name: GetFileObjectByID :one
SELECT * FROM file_object WHERE id = $1 AND deleted_at IS NULL;
