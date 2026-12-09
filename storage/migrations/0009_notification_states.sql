-- Canonical event state survives failed/disabled remote edits and is updated
-- atomically with the webhook journal and outbound snapshot.
CREATE TABLE notification_states (
    destination_id INTEGER NOT NULL REFERENCES destinations(id) ON DELETE CASCADE,
    message_key TEXT NOT NULL,
    scope TEXT NOT NULL,
    payload TEXT NOT NULL,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (destination_id, message_key, scope)
);
CREATE INDEX idx_notification_states_updated ON notification_states(updated_at);
