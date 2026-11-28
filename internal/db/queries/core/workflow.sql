-- Task, newsletter/notification and synchronization (M6), outside the scaffolded CRUD.

-- name: GetTaskClientUUID :one
-- The client of a task as referenced from other databases (users, documents).
SELECT c.uuid FROM task t LEFT JOIN client c ON c.id = t.client_id WHERE t.uuid = $1 AND t.deleted_at IS NULL;

-- name: SetTaskDocumentStatus :exec
UPDATE task_document SET status = CASE WHEN document_uuid IS NULL THEN 0 ELSE 1 END WHERE id = $1;

-- name: GetDocumentCategoryUUID :one
SELECT uuid FROM document_category WHERE id = $1;

-- name: DocumentOwnerClient :one
-- The client (as UUID) of the row a document is attached to; the nil UUID when it has none.
SELECT COALESCE(CASE sqlc.arg('kind')::text
  WHEN 'bond' THEN (SELECT c.uuid FROM bond x LEFT JOIN client c ON c.id = x.client_id WHERE x.uuid = sqlc.arg('owner'))
  WHEN 'bond_trade' THEN (SELECT c.uuid FROM bond_trade x JOIN bond b ON b.id = x.bond_id LEFT JOIN client c ON c.id = b.client_id
                          WHERE x.uuid = sqlc.arg('owner'))
  WHEN 'investor' THEN (SELECT c.uuid FROM investor x LEFT JOIN client c ON c.id = x.client_id WHERE x.uuid = sqlc.arg('owner'))
  WHEN 'marketing_agent' THEN (SELECT c.uuid FROM marketing_agent x LEFT JOIN client c ON c.id = x.client_id WHERE x.uuid = sqlc.arg('owner'))
  WHEN 'stock_trade' THEN (SELECT c.uuid FROM stock_trade x JOIN portfolio p ON p.id = x.portfolio_id LEFT JOIN client c ON c.id = p.client_id
                           WHERE x.uuid = sqlc.arg('owner'))
  WHEN 'mutual_fund_trade' THEN (SELECT c.uuid FROM mutual_fund_trade x JOIN portfolio p ON p.id = x.portfolio_id
                                 LEFT JOIN client c ON c.id = p.client_id WHERE x.uuid = sqlc.arg('owner'))
END, '00000000-0000-0000-0000-000000000000')::uuid AS client_uuid;

-- name: DocumentCategoryNames :many
SELECT uuid, document_category_name, document_category_code FROM document_category WHERE uuid = ANY(sqlc.arg('uuids')::uuid[]);

-- name: CountTaskDocumentsByDocument :one
-- Documents (pfm_document) still referenced by a task requirement cannot be deleted.
SELECT count(*) FROM task_document WHERE document_uuid = $1 AND deleted_at IS NULL;

-- ---------------------------------------------------------------- tasks

-- name: LockTask :one
SELECT id, status, updated_at FROM task WHERE uuid = $1 AND deleted_at IS NULL FOR UPDATE;

-- name: SetTaskStatus :exec
UPDATE task SET status = sqlc.arg('status'), updated_by = sqlc.arg('actor') WHERE id = sqlc.arg('id');

-- name: ListMyTasks :many
-- Tasks assigned to a user (GET /me/tasks), soonest deadline first.
SELECT a.uuid AS assignment_uuid, a.status AS assignment_status, a.assignment_date, a.notes, a.updated_at,
       t.uuid AS task_uuid, t.task_subject, t.description, t.priority_level, t.status AS task_status,
       t.task_start_date, t.task_end_date, c.uuid AS client_uuid, c.client_name
FROM task_assignment a
JOIN task t ON t.id = a.task_id AND t.deleted_at IS NULL
LEFT JOIN client c ON c.id = t.client_id
WHERE a.user_uuid = sqlc.arg('user_uuid') AND a.deleted_at IS NULL
  AND (sqlc.narg('status')::smallint IS NULL OR COALESCE(a.status, 0) = sqlc.narg('status'))
ORDER BY t.task_end_date ASC NULLS LAST, t.priority_level DESC NULLS LAST, a.id DESC
LIMIT sqlc.arg('limit') OFFSET sqlc.arg('offset');

-- name: CountMyTasks :one
SELECT count(*)
FROM task_assignment a JOIN task t ON t.id = a.task_id AND t.deleted_at IS NULL
WHERE a.user_uuid = sqlc.arg('user_uuid') AND a.deleted_at IS NULL
  AND (sqlc.narg('status')::smallint IS NULL OR COALESCE(a.status, 0) = sqlc.narg('status'));

-- name: LockMyAssignment :one
SELECT a.id, a.status, a.updated_at FROM task_assignment a
JOIN task t ON t.id = a.task_id AND t.deleted_at IS NULL
WHERE a.uuid = sqlc.arg('uuid') AND a.user_uuid = sqlc.arg('user_uuid') AND a.deleted_at IS NULL
FOR UPDATE OF a;

-- name: CompleteAssignment :one
UPDATE task_assignment SET status = 1, notes = COALESCE(sqlc.narg('notes'), notes), updated_by = sqlc.arg('actor')
WHERE id = sqlc.arg('id')
RETURNING updated_at;

-- ---------------------------------------------------------------- newsletter & notification

-- name: LockNewsletter :one
SELECT id, uuid, newsletter_name, status, document_file_uuid, email_template_file_uuid, updated_at
FROM newsletter WHERE uuid = $1 AND deleted_at IS NULL FOR UPDATE;

-- name: InvestorRecipients :many
-- Newsletter recipients of one type within a client, with an email address.
SELECT uuid, COALESCE(investor_name, '')::text AS name, email::text AS email, mobile_phone AS phone
FROM investor WHERE client_id = $1 AND deleted_at IS NULL AND COALESCE(trim(email), '') <> ''
ORDER BY investor_name LIMIT 10000;

-- name: AgentRecipients :many
SELECT uuid, COALESCE(marketing_agent_name, '')::text AS name, email::text AS email, handphone AS phone
FROM marketing_agent WHERE client_id = $1 AND deleted_at IS NULL AND COALESCE(trim(email), '') <> ''
ORDER BY marketing_agent_name LIMIT 10000;

-- name: MemberRecipients :many
-- Active and retired members only.
SELECT uuid, COALESCE(member_name, '')::text AS name, email::text AS email, mobile_phone AS phone
FROM member WHERE client_id = $1 AND deleted_at IS NULL AND status IN (1, 2) AND COALESCE(trim(email), '') <> ''
ORDER BY member_name LIMIT 10000;

-- name: InsertNotification :one
-- No row (pgx.ErrNoRows) when the recipient already has a notification of this newsletter.
INSERT INTO notification (uuid, newsletter_id, client_id, recipient_type, reference_id, recipient_name, recipient_email,
                          recipient_handphone, message, status, total_counter, tracking_token_hash, created_by, updated_by)
SELECT sqlc.arg('uuid'), sqlc.arg('newsletter_id')::bigint, sqlc.arg('client_id'), sqlc.arg('recipient_type'), sqlc.arg('reference_id')::text,
       sqlc.arg('recipient_name'), sqlc.arg('recipient_email'), sqlc.narg('recipient_handphone'), sqlc.narg('message'), 0, 0,
       sqlc.arg('token_hash'), sqlc.arg('actor'), sqlc.arg('actor')
WHERE NOT EXISTS (SELECT 1 FROM notification x WHERE x.newsletter_id = sqlc.arg('newsletter_id')::bigint
                    AND x.reference_id = sqlc.arg('reference_id')::text AND x.deleted_at IS NULL)
RETURNING id;

-- name: MarkNewsletterSent :exec
UPDATE newsletter SET status = 1, updated_by = sqlc.arg('actor') WHERE id = sqlc.arg('id');

-- name: LockNotification :one
SELECT n.id, n.recipient_name, n.recipient_email, n.updated_at, nl.uuid AS newsletter_uuid, nl.newsletter_name,
       nl.email_template_file_uuid
FROM notification n JOIN newsletter nl ON nl.id = n.newsletter_id
WHERE n.uuid = $1 AND n.deleted_at IS NULL
FOR UPDATE OF n;

-- name: SetNotificationToken :exec
UPDATE notification SET tracking_token_hash = sqlc.arg('token_hash'), updated_by = sqlc.arg('actor') WHERE id = sqlc.arg('id');

-- name: NotificationByToken :one
-- Public download link: the token hash finds the notification and its newsletter file.
SELECT n.id, n.recipient_name, nl.document_file_uuid
FROM notification n JOIN newsletter nl ON nl.id = n.newsletter_id AND nl.deleted_at IS NULL
WHERE n.tracking_token_hash = $1 AND n.deleted_at IS NULL
FOR UPDATE OF n;

-- name: RecordNotificationDownload :exec
WITH counted AS (
    UPDATE notification n SET total_counter = COALESCE(n.total_counter, 0) + 1, status = 1 WHERE n.id = sqlc.arg('notification_id')
    RETURNING n.id AS notification_id)
INSERT INTO notification_download_counter (uuid, notification_id, ip_address, recipient_name, status, created_by, updated_by)
SELECT sqlc.arg('uuid'), counted.notification_id, sqlc.narg('ip_address'), sqlc.narg('recipient_name'), 1, 'public', 'public'
FROM counted;

-- ---------------------------------------------------------------- synchronization

-- name: LockSyncRequest :one
SELECT id, status, updated_at FROM synchronization_request WHERE uuid = $1 AND deleted_at IS NULL FOR UPDATE;

-- name: RetrySyncRequest :exec
UPDATE synchronization_request SET status = 0, last_error = NULL, updated_by = sqlc.arg('actor') WHERE id = sqlc.arg('id');

-- name: ClaimSyncRequests :many
-- Pending requests (and ones stuck processing after a worker crash) for the
-- worker; SKIP LOCKED lets several workers run.
SELECT id, uuid, data_type, source_data FROM synchronization_request
WHERE deleted_at IS NULL AND (status = 0 OR (status = 1 AND updated_at < now() - interval '30 minutes'))
ORDER BY id LIMIT sqlc.arg('batch') FOR UPDATE SKIP LOCKED;

-- name: StartSyncRequest :exec
UPDATE synchronization_request SET status = 1, attempts = attempts + 1, destination = sqlc.narg('destination'),
       synchronization_type = COALESCE(synchronization_type, 'PUSH'), updated_by = 'system'
WHERE id = $1;

-- name: FinishSyncRequest :exec
UPDATE synchronization_request
SET status = sqlc.arg('status'), total_synchronized_data = sqlc.arg('total'), last_error = sqlc.narg('last_error'),
    processed_at = now(), updated_by = 'system'
WHERE id = sqlc.arg('id');

-- name: InvestorSyncCandidates :many
-- Rows not yet synchronized; the payload holds non-sensitive identifying fields only.
SELECT uuid, COALESCE(investor_number, '')::text AS number, COALESCE(investor_name, '')::text AS name,
       jsonb_build_object('investor_number', investor_number, 'investor_name', investor_name, 'email', email) AS payload
FROM investor WHERE deleted_at IS NULL AND NOT is_synchronized ORDER BY id LIMIT 5000;

-- name: AgentSyncCandidates :many
SELECT uuid, COALESCE(marketing_agent_number, '')::text AS number, COALESCE(marketing_agent_name, '')::text AS name,
       jsonb_build_object('marketing_agent_number', marketing_agent_number, 'marketing_agent_name', marketing_agent_name) AS payload
FROM marketing_agent WHERE deleted_at IS NULL AND NOT is_synchronized ORDER BY id LIMIT 5000;

-- name: BondSyncCandidates :many
SELECT uuid, COALESCE(bond_code, '')::text AS number, COALESCE(bond_name, '')::text AS name,
       jsonb_build_object('bond_code', bond_code, 'bond_name', bond_name, 'coupon', coupon,
                          'issuance_date', issuance_date, 'maturity_date', maturity_date) AS payload
FROM bond WHERE deleted_at IS NULL AND remote_product_id IS NULL ORDER BY id LIMIT 5000;

-- name: BondTradeSyncCandidates :many
-- Approved subscriptions only.
SELECT uuid, COALESCE(certificate_number, '')::text AS number, COALESCE(investor_name, '')::text AS name,
       jsonb_build_object('certificate_number', certificate_number, 'nominal', nominal, 'trade_date', trade_date) AS payload
FROM bond_trade WHERE deleted_at IS NULL AND NOT is_synchronized AND bond_trade_status = 1 ORDER BY id LIMIT 5000;

-- name: InsertSynchronizedData :exec
INSERT INTO synchronized_data (uuid, synchronization_request_id, reference_uuid, data_number, data_name, data_json,
                               description, status, created_by, updated_by)
VALUES (sqlc.arg('uuid'), sqlc.arg('request_id'), sqlc.arg('reference_uuid'), sqlc.arg('data_number'), sqlc.arg('data_name'),
        sqlc.arg('data_json'), sqlc.narg('description'), sqlc.arg('status'), 'system', 'system');

-- name: SyncDestination :one
SELECT proxy_api_url FROM configuration WHERE deleted_at IS NULL ORDER BY id LIMIT 1;
