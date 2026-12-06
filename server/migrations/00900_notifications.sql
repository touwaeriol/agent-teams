-- +goose Up
-- System notifications (#135): what waits on the user (cards, acceptance, notify_user) is pushed to
-- their devices (APNs, Web Push) and the open SSE streams, and withdrawn once it is handled.

-- One row per user who changed the defaults.
CREATE TABLE at_user_notification_prefs (
    user_id TEXT PRIMARY KEY REFERENCES at_users(id) ON DELETE CASCADE,
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    types JSONB NOT NULL DEFAULT '{"question":true,"approval":true,"acceptance":true,"ai_request":true}',
    dnd JSONB NOT NULL DEFAULT '{"enabled":false,"start":"23:00","end":"08:00","timezone":"Asia/Shanghai"}',
    muted_projects JSONB NOT NULL DEFAULT '[]',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- A device's push address, sealed with credvault (PushDeviceAAD). A device registered from a login
-- session goes with it: signing out or revoking the session removes it.
CREATE TABLE at_push_devices (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES at_users(id) ON DELETE CASCADE,
    session_id TEXT REFERENCES at_sessions(token_hash) ON DELETE CASCADE,
    platform TEXT NOT NULL CHECK (platform IN ('ios','web','desktop','android')),
    device_name TEXT NOT NULL DEFAULT '',
    token_hash TEXT NOT NULL,
    apns_env TEXT NOT NULL DEFAULT '',
    sealed JSONB NOT NULL,
    last_active_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    disabled_at TIMESTAMPTZ,
    last_error TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (user_id, token_hash)
);
CREATE INDEX at_push_devices_session ON at_push_devices (session_id);

-- One thing waiting on the user (source_id: q:<conv>:<id>, review:<thread>, msg:<id>), notified at
-- most once while open; collapse_key (conv:<id>) groups a conversation's items into one notification.
CREATE TABLE at_notification_items (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES at_users(id) ON DELETE CASCADE,
    project_id TEXT NOT NULL REFERENCES at_projects(id) ON DELETE CASCADE,
    conversation_id TEXT NOT NULL,
    thread_id TEXT,
    thread_no INT,
    collapse_key TEXT NOT NULL,
    kind TEXT NOT NULL,
    source_id TEXT NOT NULL,
    summary TEXT NOT NULL,
    url TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('pending','sent','suppressed','resolved')),
    notified_at TIMESTAMPTZ,
    resolved_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (user_id, source_id)
);
CREATE INDEX at_notification_items_open ON at_notification_items (user_id, collapse_key) WHERE status <> 'resolved';
CREATE INDEX at_notification_items_project ON at_notification_items (project_id) WHERE status <> 'resolved';

-- Every push sent to a device (send, dismiss, test) and how it went.
CREATE TABLE at_notification_audit (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES at_users(id) ON DELETE CASCADE,
    device_id TEXT REFERENCES at_push_devices(id) ON DELETE SET NULL,
    platform TEXT NOT NULL,
    project_id TEXT,
    thread_no INT,
    collapse_key TEXT NOT NULL,
    action TEXT NOT NULL CHECK (action IN ('send','dismiss','test')),
    kind TEXT NOT NULL,
    source_ids JSONB NOT NULL DEFAULT '[]',
    status TEXT NOT NULL CHECK (status IN ('sent','failed','token_invalid')),
    status_code INT NOT NULL DEFAULT 0,
    error TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX at_notification_audit_user ON at_notification_audit (user_id, created_at DESC);

-- +goose Down
DROP TABLE at_notification_audit;
DROP TABLE at_notification_items;
DROP TABLE at_push_devices;
DROP TABLE at_user_notification_prefs;
DELETE FROM at_settings WHERE key IN ('push_vapid', 'push_apns');
