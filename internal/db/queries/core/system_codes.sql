-- Reference rows the program relies on by code (service/system_codes.go),
-- inserted by `migrate seed` when missing; existing rows keep their names.

-- name: EnsureTradeType :execrows
INSERT INTO trade_type (uuid, trade_type_code, trade_type_name, created_by, updated_by)
SELECT sqlc.arg('uuid'), sqlc.arg('code')::text, sqlc.arg('name')::text, 'system', 'system'
WHERE NOT EXISTS (SELECT 1 FROM trade_type WHERE trade_type_code = sqlc.arg('code')::text AND deleted_at IS NULL);

-- name: EnsureAssetClass :execrows
INSERT INTO asset_class (uuid, asset_class_code, asset_class_name, created_by, updated_by)
SELECT sqlc.arg('uuid'), sqlc.arg('code')::text, sqlc.arg('name')::text, 'system', 'system'
WHERE NOT EXISTS (SELECT 1 FROM asset_class WHERE asset_class_code = sqlc.arg('code')::text AND deleted_at IS NULL);
