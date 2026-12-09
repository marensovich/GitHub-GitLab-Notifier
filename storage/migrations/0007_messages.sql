-- One editable notification per event key and destination. The actual chat,
-- thread and format prevent an ID from being reused in another target.
CREATE TABLE messages (
    destination_id INTEGER NOT NULL REFERENCES destinations(id) ON DELETE CASCADE,
    message_key TEXT NOT NULL,
    message_id TEXT NOT NULL,
    chat_id TEXT NOT NULL,
    thread_id TEXT NOT NULL DEFAULT '',
    format TEXT NOT NULL DEFAULT '',
    state_json TEXT NOT NULL DEFAULT '{}',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (destination_id, message_key)
);
CREATE INDEX idx_messages_updated ON messages(updated_at);
