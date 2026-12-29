-- Conversation bodies have a separate retention policy from permanent usage
-- and financial records. There is intentionally no cascading usage foreign key:
-- bounded asynchronous capture may finish before its billing row is inserted.
CREATE TABLE IF NOT EXISTS usage_conversations (
    request_id TEXT NOT NULL,
    api_key_id BIGINT NOT NULL,
    user_id BIGINT NOT NULL,
    ciphertext TEXT,
    created_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    deleted_at TIMESTAMPTZ,
    PRIMARY KEY (request_id, api_key_id, user_id),
    CONSTRAINT usage_conversations_request_id_length CHECK (octet_length(request_id) BETWEEN 1 AND 512),
    CONSTRAINT usage_conversations_ciphertext_length CHECK (ciphertext IS NULL OR octet_length(ciphertext) <= 3145728),
    CONSTRAINT usage_conversations_body_state CHECK (ciphertext IS NOT NULL OR deleted_at IS NOT NULL)
);

CREATE INDEX IF NOT EXISTS usage_conversations_expires_at_idx
    ON usage_conversations (expires_at);
