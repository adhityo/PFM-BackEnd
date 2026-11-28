-- name: GetUserAuthByLogin :one
SELECT u.id, u.uuid, u.username, u.email, u.status, u.password_hash, u.failed_login_count,
       u.locked_until, u.role_id, r.role_code, u.client_uuid, r.uuid AS role_uuid
FROM app_user u
LEFT JOIN role r ON r.id = u.role_id AND r.deleted_at IS NULL
WHERE (lower(u.username) = lower(sqlc.arg('login')::text) OR lower(u.email) = lower(sqlc.arg('login')::text))
  AND u.deleted_at IS NULL
ORDER BY u.id
LIMIT 1;

-- name: GetUserAuthByID :one
SELECT u.id, u.uuid, u.username, u.email, u.status, u.password_hash, u.failed_login_count,
       u.locked_until, u.role_id, r.role_code, u.client_uuid, r.uuid AS role_uuid
FROM app_user u
LEFT JOIN role r ON r.id = u.role_id AND r.deleted_at IS NULL
WHERE u.id = $1 AND u.deleted_at IS NULL;

-- name: RecordLoginFailure :one
UPDATE app_user
SET failed_login_count = CASE WHEN failed_login_count + 1 >= sqlc.arg('max_attempts')::int THEN 0
                              ELSE failed_login_count + 1 END,
    locked_until       = CASE WHEN failed_login_count + 1 >= sqlc.arg('max_attempts')::int
                              THEN now() + make_interval(secs => sqlc.arg('lock_seconds')::int)
                              ELSE locked_until END
WHERE id = sqlc.arg('id')
RETURNING failed_login_count, locked_until;

-- name: RecordLoginSuccess :exec
UPDATE app_user
SET failed_login_count = 0, locked_until = NULL, last_login_at = now()
WHERE id = $1;

-- name: GetUserByUUID :one
SELECT u.*, r.uuid AS role_uuid, r.role_code
FROM app_user u
LEFT JOIN role r ON r.id = u.role_id
WHERE u.uuid = $1 AND u.deleted_at IS NULL
  AND (sqlc.narg('scope_client_uuid')::uuid IS NULL OR u.client_uuid = sqlc.narg('scope_client_uuid'));

-- name: ListUsers :many
SELECT u.*, r.uuid AS role_uuid, r.role_code
FROM app_user u
LEFT JOIN role r ON r.id = u.role_id
WHERE u.deleted_at IS NULL
  AND (sqlc.narg('scope_client_uuid')::uuid IS NULL OR u.client_uuid = sqlc.narg('scope_client_uuid'))
  AND (sqlc.narg('q')::text IS NULL
       OR u.username ILIKE '%' || sqlc.narg('q') || '%' ESCAPE '\'
       OR u.email ILIKE '%' || sqlc.narg('q') || '%' ESCAPE '\'
       OR u.first_name ILIKE '%' || sqlc.narg('q') || '%' ESCAPE '\')
  AND (sqlc.narg('role_id')::bigint IS NULL OR u.role_id = sqlc.narg('role_id'))
  AND (sqlc.narg('status')::smallint IS NULL OR u.status = sqlc.narg('status'))
ORDER BY
  CASE WHEN sqlc.arg('sort')::text = 'username'    THEN u.username END ASC,
  CASE WHEN sqlc.arg('sort')::text = '-username'   THEN u.username END DESC,
  CASE WHEN sqlc.arg('sort')::text = 'created_at'  THEN u.created_at END ASC,
  CASE WHEN sqlc.arg('sort')::text = '-created_at' THEN u.created_at END DESC,
  u.id DESC
LIMIT sqlc.arg('limit') OFFSET sqlc.arg('offset');

-- name: CountUsers :one
SELECT count(*)
FROM app_user u
WHERE u.deleted_at IS NULL
  AND (sqlc.narg('scope_client_uuid')::uuid IS NULL OR u.client_uuid = sqlc.narg('scope_client_uuid'))
  AND (sqlc.narg('q')::text IS NULL
       OR u.username ILIKE '%' || sqlc.narg('q') || '%' ESCAPE '\'
       OR u.email ILIKE '%' || sqlc.narg('q') || '%' ESCAPE '\'
       OR u.first_name ILIKE '%' || sqlc.narg('q') || '%' ESCAPE '\')
  AND (sqlc.narg('role_id')::bigint IS NULL OR u.role_id = sqlc.narg('role_id'))
  AND (sqlc.narg('status')::smallint IS NULL OR u.status = sqlc.narg('status'));

-- name: CreateUser :one
INSERT INTO app_user (uuid, username, email, first_name, description, status, role_id, client_uuid,
                      is_supervisor, activation_key_hash, activation_key_expires_at, activation_key_issued_at, created_by, updated_by)
VALUES (sqlc.arg('uuid'), sqlc.arg('username'), sqlc.arg('email'), sqlc.narg('first_name'), sqlc.narg('description'),
        sqlc.arg('status'), sqlc.arg('role_id'), sqlc.narg('client_uuid'), sqlc.arg('is_supervisor'),
        sqlc.arg('activation_key_hash'), sqlc.arg('activation_key_expires_at'), now(), sqlc.arg('actor'), sqlc.arg('actor'))
RETURNING id, uuid, created_at, updated_at;

-- name: UpdateUser :one
UPDATE app_user
SET email = sqlc.arg('email'), first_name = sqlc.narg('first_name'), description = sqlc.narg('description'),
    status = sqlc.arg('status'), role_id = sqlc.arg('role_id'), client_uuid = sqlc.narg('client_uuid'),
    is_supervisor = sqlc.arg('is_supervisor'), updated_by = sqlc.arg('actor')
WHERE uuid = sqlc.arg('uuid') AND updated_at = sqlc.arg('expected_updated_at') AND deleted_at IS NULL
RETURNING id, updated_at;

-- name: UpdateOwnProfile :one
-- Self-service profile (PUT /me): only the fields a user may change on their
-- own account; role, status, client and supervisor stay with administrators.
UPDATE app_user
SET email = sqlc.arg('email'), first_name = sqlc.narg('first_name'), updated_by = sqlc.arg('actor')
WHERE id = sqlc.arg('id') AND updated_at = sqlc.arg('expected_updated_at') AND deleted_at IS NULL
RETURNING updated_at;

-- name: SoftDeleteUser :one
UPDATE app_user
SET deleted_at = now(), deleted_by = sqlc.arg('actor')
WHERE uuid = sqlc.arg('uuid') AND updated_at = sqlc.arg('expected_updated_at') AND deleted_at IS NULL
RETURNING id;

-- name: ResetUserCredential :one
-- Like SetUserPassword, keeps an administrative lock: only /unlock lifts it.
UPDATE app_user
SET password_hash = NULL, activation_key_hash = sqlc.arg('activation_key_hash'),
    activation_key_expires_at = sqlc.arg('activation_key_expires_at'), activation_key_issued_at = now(), password_changed = FALSE,
    failed_login_count = 0, locked_until = CASE WHEN locked_until >= '9999-01-01' THEN locked_until END,
    updated_by = sqlc.arg('actor')
WHERE uuid = sqlc.arg('uuid') AND updated_at = sqlc.arg('expected_updated_at') AND deleted_at IS NULL
RETURNING id, updated_at;

-- name: SetUserLockedUntil :one
UPDATE app_user
SET locked_until = sqlc.narg('locked_until'), failed_login_count = 0, updated_by = sqlc.arg('actor')
WHERE uuid = sqlc.arg('uuid') AND updated_at = sqlc.arg('expected_updated_at') AND deleted_at IS NULL
RETURNING id, updated_at;

-- name: GetUserByActivationKeyHashForUpdate :one
SELECT id, uuid, username, activation_key_expires_at
FROM app_user
WHERE activation_key_hash = $1 AND deleted_at IS NULL
FOR UPDATE;

-- name: SetUserPassword :exec
-- Clears a lockout from failed logins, but never an administrative lock
-- (locked_until 9999-12-31, see service.lockForever): only /unlock lifts it.
UPDATE app_user
SET password_hash = sqlc.arg('password_hash'), activation_key_hash = NULL, activation_key_expires_at = NULL,
    activation_key_issued_at = NULL,
    password_changed = TRUE, last_password_change = now(), failed_login_count = 0,
    locked_until = CASE WHEN locked_until >= '9999-01-01' THEN locked_until END,
    updated_by = sqlc.arg('actor')
WHERE id = sqlc.arg('id') AND deleted_at IS NULL;

-- name: CountActiveUsersByRole :one
SELECT count(*) FROM app_user WHERE role_id = $1 AND deleted_at IS NULL;

-- name: GetUserAuthByUUID :one
SELECT u.id, u.uuid, u.username, u.email, u.status, u.password_hash, u.failed_login_count,
       u.locked_until, u.role_id, r.role_code, u.client_uuid, r.uuid AS role_uuid
FROM app_user u
LEFT JOIN role r ON r.id = u.role_id AND r.deleted_at IS NULL
WHERE u.uuid = $1 AND u.deleted_at IS NULL;

-- name: CountActiveUsersByClient :one
-- Cross-database guard: a client (pfm_core) may not be deleted while users reference it.
SELECT count(*) FROM app_user WHERE client_uuid = $1 AND deleted_at IS NULL;

-- name: GetUserForPasswordReset :one
-- Self-service reset (forgot password): active, non-deleted accounts that are
-- not administratively locked.
SELECT id, uuid, username, email, first_name, activation_key_issued_at
FROM app_user
WHERE lower(email) = lower(sqlc.arg('email')::text) AND deleted_at IS NULL AND status = 1
  AND (locked_until IS NULL OR locked_until < '9999-01-01')
ORDER BY id
LIMIT 1;

-- name: SetPasswordResetKey :exec
-- Keeps the current password valid until the reset link is used.
UPDATE app_user
SET activation_key_hash = sqlc.arg('key_hash'), activation_key_expires_at = sqlc.arg('expires_at'),
    activation_key_issued_at = now()
WHERE id = sqlc.arg('id') AND deleted_at IS NULL;

-- name: GetAssignee :one
-- A user to whom a task is assigned (M6): must exist; status and client are checked by the service.
SELECT id, uuid, username, email, first_name, status, client_uuid FROM app_user WHERE uuid = $1 AND deleted_at IS NULL;
