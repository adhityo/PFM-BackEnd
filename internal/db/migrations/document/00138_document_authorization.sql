-- Otorisasi dokumen (M6): kolom *_auth legacy (VARCHAR, arti tidak terdokumentasi) menjadi BOOLEAN
-- ('1', 'true', 't', 'y', 'yes' = boleh; selain itu tidak). Satu baris hak per role per kategori dan per
-- dokumen. Dokumen membawa client pemiliknya (diturunkan dari data yang dirujuk) untuk scope client.
-- +goose Up
-- +goose StatementBegin
ALTER TABLE document ADD COLUMN client_uuid UUID;  -- client @ pfm_core (tanpa FK lintas database)
CREATE INDEX idx_document_client_uuid ON document (client_uuid);
ALTER TABLE document ALTER COLUMN document_status SET DEFAULT 1;

ALTER TABLE document_category_authorization_table
    ALTER COLUMN create_auth TYPE BOOLEAN USING COALESCE(lower(trim(create_auth)) IN ('1', 'true', 't', 'y', 'yes'), FALSE),
    ALTER COLUMN read_auth TYPE BOOLEAN USING COALESCE(lower(trim(read_auth)) IN ('1', 'true', 't', 'y', 'yes'), FALSE),
    ALTER COLUMN update_auth TYPE BOOLEAN USING COALESCE(lower(trim(update_auth)) IN ('1', 'true', 't', 'y', 'yes'), FALSE),
    ALTER COLUMN delete_auth TYPE BOOLEAN USING COALESCE(lower(trim(delete_auth)) IN ('1', 'true', 't', 'y', 'yes'), FALSE),
    ALTER COLUMN download_auth TYPE BOOLEAN USING COALESCE(lower(trim(download_auth)) IN ('1', 'true', 't', 'y', 'yes'), FALSE);
ALTER TABLE document_category_authorization_table
    ALTER COLUMN create_auth SET DEFAULT FALSE, ALTER COLUMN create_auth SET NOT NULL,
    ALTER COLUMN read_auth SET DEFAULT FALSE, ALTER COLUMN read_auth SET NOT NULL,
    ALTER COLUMN update_auth SET DEFAULT FALSE, ALTER COLUMN update_auth SET NOT NULL,
    ALTER COLUMN delete_auth SET DEFAULT FALSE, ALTER COLUMN delete_auth SET NOT NULL,
    ALTER COLUMN download_auth SET DEFAULT FALSE, ALTER COLUMN download_auth SET NOT NULL;
CREATE UNIQUE INDEX uq_document_category_authorization_role ON document_category_authorization_table (document_category_uuid, role_uuid)
    WHERE deleted_at IS NULL;

ALTER TABLE document_authorization_table
    ALTER COLUMN create_auth TYPE BOOLEAN USING COALESCE(lower(trim(create_auth)) IN ('1', 'true', 't', 'y', 'yes'), FALSE),
    ALTER COLUMN read_auth TYPE BOOLEAN USING COALESCE(lower(trim(read_auth)) IN ('1', 'true', 't', 'y', 'yes'), FALSE),
    ALTER COLUMN update_auth TYPE BOOLEAN USING COALESCE(lower(trim(update_auth)) IN ('1', 'true', 't', 'y', 'yes'), FALSE),
    ALTER COLUMN delete_auth TYPE BOOLEAN USING COALESCE(lower(trim(delete_auth)) IN ('1', 'true', 't', 'y', 'yes'), FALSE),
    ALTER COLUMN download_auth TYPE BOOLEAN USING COALESCE(lower(trim(download_auth)) IN ('1', 'true', 't', 'y', 'yes'), FALSE);
ALTER TABLE document_authorization_table
    ALTER COLUMN create_auth SET DEFAULT FALSE, ALTER COLUMN create_auth SET NOT NULL,
    ALTER COLUMN read_auth SET DEFAULT FALSE, ALTER COLUMN read_auth SET NOT NULL,
    ALTER COLUMN update_auth SET DEFAULT FALSE, ALTER COLUMN update_auth SET NOT NULL,
    ALTER COLUMN delete_auth SET DEFAULT FALSE, ALTER COLUMN delete_auth SET NOT NULL,
    ALTER COLUMN download_auth SET DEFAULT FALSE, ALTER COLUMN download_auth SET NOT NULL;
CREATE UNIQUE INDEX uq_document_authorization_role ON document_authorization_table (document_id, role_uuid)
    WHERE deleted_at IS NULL;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS uq_document_authorization_role;
ALTER TABLE document_authorization_table
    ALTER COLUMN create_auth DROP NOT NULL, ALTER COLUMN create_auth DROP DEFAULT,
    ALTER COLUMN read_auth DROP NOT NULL, ALTER COLUMN read_auth DROP DEFAULT,
    ALTER COLUMN update_auth DROP NOT NULL, ALTER COLUMN update_auth DROP DEFAULT,
    ALTER COLUMN delete_auth DROP NOT NULL, ALTER COLUMN delete_auth DROP DEFAULT,
    ALTER COLUMN download_auth DROP NOT NULL, ALTER COLUMN download_auth DROP DEFAULT;
ALTER TABLE document_authorization_table
    ALTER COLUMN create_auth TYPE VARCHAR(255) USING create_auth::text,
    ALTER COLUMN read_auth TYPE VARCHAR(255) USING read_auth::text,
    ALTER COLUMN update_auth TYPE VARCHAR(255) USING update_auth::text,
    ALTER COLUMN delete_auth TYPE VARCHAR(255) USING delete_auth::text,
    ALTER COLUMN download_auth TYPE VARCHAR(255) USING download_auth::text;
DROP INDEX IF EXISTS uq_document_category_authorization_role;
ALTER TABLE document_category_authorization_table
    ALTER COLUMN create_auth DROP NOT NULL, ALTER COLUMN create_auth DROP DEFAULT,
    ALTER COLUMN read_auth DROP NOT NULL, ALTER COLUMN read_auth DROP DEFAULT,
    ALTER COLUMN update_auth DROP NOT NULL, ALTER COLUMN update_auth DROP DEFAULT,
    ALTER COLUMN delete_auth DROP NOT NULL, ALTER COLUMN delete_auth DROP DEFAULT,
    ALTER COLUMN download_auth DROP NOT NULL, ALTER COLUMN download_auth DROP DEFAULT;
ALTER TABLE document_category_authorization_table
    ALTER COLUMN create_auth TYPE VARCHAR(255) USING create_auth::text,
    ALTER COLUMN read_auth TYPE VARCHAR(255) USING read_auth::text,
    ALTER COLUMN update_auth TYPE VARCHAR(255) USING update_auth::text,
    ALTER COLUMN delete_auth TYPE VARCHAR(255) USING delete_auth::text,
    ALTER COLUMN download_auth TYPE VARCHAR(255) USING download_auth::text;
ALTER TABLE document ALTER COLUMN document_status DROP DEFAULT;
DROP INDEX IF EXISTS idx_document_client_uuid;
ALTER TABLE document DROP COLUMN IF EXISTS client_uuid;
-- +goose StatementEnd
