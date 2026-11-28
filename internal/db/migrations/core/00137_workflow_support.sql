-- Dukungan M6 (task, newsletter/notifikasi, sinkronisasi):
-- task dan notifikasi milik satu client (kosong = internal/global); notifikasi membawa token unduh
-- (hash) untuk tautan publik; data sinkronisasi terhubung ke request-nya.
-- +goose Up
-- +goose StatementBegin
ALTER TABLE task ADD COLUMN client_id BIGINT;
ALTER TABLE task ADD CONSTRAINT fk_task_client_id FOREIGN KEY (client_id) REFERENCES client (id);
CREATE INDEX idx_task_client_id ON task (client_id);
ALTER TABLE task ALTER COLUMN status SET DEFAULT 0;
CREATE UNIQUE INDEX uq_task_assignment_user ON task_assignment (task_id, user_uuid) WHERE deleted_at IS NULL;

ALTER TABLE newsletter ALTER COLUMN status SET DEFAULT 0;

ALTER TABLE notification ADD COLUMN client_id BIGINT;
ALTER TABLE notification ADD CONSTRAINT fk_notification_client_id FOREIGN KEY (client_id) REFERENCES client (id);
CREATE INDEX idx_notification_client_id ON notification (client_id);
ALTER TABLE notification ADD COLUMN tracking_token_hash CHAR(64);  -- sha256 hex token tautan unduh publik
CREATE UNIQUE INDEX uq_notification_tracking_token_hash ON notification (tracking_token_hash) WHERE tracking_token_hash IS NOT NULL;

ALTER TABLE synchronization_request ALTER COLUMN status SET DEFAULT 0;
ALTER TABLE synchronization_request ADD COLUMN attempts SMALLINT NOT NULL DEFAULT 0;
ALTER TABLE synchronization_request ADD COLUMN last_error VARCHAR(500);
ALTER TABLE synchronization_request ADD COLUMN processed_at TIMESTAMPTZ;
CREATE INDEX idx_synchronization_request_status ON synchronization_request (status);

ALTER TABLE synchronized_data ADD COLUMN synchronization_request_id BIGINT;
ALTER TABLE synchronized_data ADD CONSTRAINT fk_synchronized_data_synchronization_request_id
    FOREIGN KEY (synchronization_request_id) REFERENCES synchronization_request (id);
CREATE INDEX idx_synchronized_data_synchronization_request_id ON synchronized_data (synchronization_request_id);
ALTER TABLE synchronized_data ADD COLUMN reference_uuid UUID;  -- uuid data sumber (investor, agen, obligasi, subscription)
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE synchronized_data DROP COLUMN IF EXISTS reference_uuid;
ALTER TABLE synchronized_data DROP COLUMN IF EXISTS synchronization_request_id;
DROP INDEX IF EXISTS idx_synchronization_request_status;
ALTER TABLE synchronization_request DROP COLUMN IF EXISTS processed_at;
ALTER TABLE synchronization_request DROP COLUMN IF EXISTS last_error;
ALTER TABLE synchronization_request DROP COLUMN IF EXISTS attempts;
ALTER TABLE synchronization_request ALTER COLUMN status DROP DEFAULT;
DROP INDEX IF EXISTS uq_notification_tracking_token_hash;
ALTER TABLE notification DROP COLUMN IF EXISTS tracking_token_hash;
ALTER TABLE notification DROP COLUMN IF EXISTS client_id;
ALTER TABLE newsletter ALTER COLUMN status DROP DEFAULT;
DROP INDEX IF EXISTS uq_task_assignment_user;
ALTER TABLE task ALTER COLUMN status DROP DEFAULT;
ALTER TABLE task DROP COLUMN IF EXISTS client_id;
-- +goose StatementEnd
