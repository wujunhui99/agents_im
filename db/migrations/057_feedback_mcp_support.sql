-- MCP submit_feedback idempotency and daily quota support.
--
-- Human web submissions leave client_request_id NULL and keep the existing
-- behavior. MCP submissions always set a client-generated key; the partial
-- unique index makes retries idempotent under concurrency without changing the
-- existing feedback_id primary key.

ALTER TABLE feedback ADD COLUMN client_request_id TEXT;

ALTER TABLE feedback ADD CONSTRAINT feedback_client_request_id_check
    CHECK (client_request_id IS NULL OR (length(trim(client_request_id)) > 0 AND length(client_request_id) <= 64));

CREATE UNIQUE INDEX idx_feedback_user_client_request_id
    ON feedback (user_id, client_request_id)
    WHERE client_request_id IS NOT NULL;

CREATE INDEX idx_feedback_user_created_at_client_request
    ON feedback (user_id, created_at DESC)
    WHERE client_request_id IS NOT NULL;
