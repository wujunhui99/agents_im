-- MCP session listeners, group listens, temp groups, and invite tokens.
-- Used by mcp-gateway for per-session private/group listen and temp group invites.

CREATE TABLE IF NOT EXISTS mcp_listeners (
    user_id TEXT NOT NULL,
    listener_id TEXT NOT NULL,
    private_listen BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, listener_id),
    CONSTRAINT mcp_listeners_listener_id_len CHECK (char_length(listener_id) BETWEEN 8 AND 128)
);

CREATE UNIQUE INDEX IF NOT EXISTS mcp_listeners_one_private
    ON mcp_listeners (user_id)
    WHERE private_listen;

CREATE TABLE IF NOT EXISTS mcp_group_listens (
    user_id TEXT NOT NULL,
    listener_id TEXT NOT NULL,
    group_id TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, listener_id, group_id),
    CONSTRAINT mcp_group_listens_fk
        FOREIGN KEY (user_id, listener_id)
        REFERENCES mcp_listeners (user_id, listener_id)
        ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS mcp_group_listens_by_group
    ON mcp_group_listens (user_id, group_id);

CREATE TABLE IF NOT EXISTS mcp_temp_groups (
    group_id TEXT PRIMARY KEY,
    creator_user_id TEXT NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS mcp_temp_groups_expires
    ON mcp_temp_groups (expires_at);

CREATE TABLE IF NOT EXISTS mcp_group_invites (
    token TEXT PRIMARY KEY,
    group_id TEXT NOT NULL,
    creator_user_id TEXT NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    max_uses INT NOT NULL DEFAULT 0,
    use_count INT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT mcp_group_invites_max_uses CHECK (max_uses >= 0),
    CONSTRAINT mcp_group_invites_use_count CHECK (use_count >= 0)
);

CREATE INDEX IF NOT EXISTS mcp_group_invites_group
    ON mcp_group_invites (group_id);
