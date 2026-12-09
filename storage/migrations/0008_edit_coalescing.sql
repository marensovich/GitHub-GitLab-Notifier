-- Scheduling metadata is separate from retry_at: new content must never
-- shorten a messenger's retry-after deadline.
ALTER TABLE outbox ADD COLUMN message_key TEXT NOT NULL DEFAULT '';
ALTER TABLE outbox ADD COLUMN edit_scope TEXT NOT NULL DEFAULT '';
ALTER TABLE outbox ADD COLUMN is_edit INTEGER NOT NULL DEFAULT 0;
ALTER TABLE outbox ADD COLUMN is_final INTEGER NOT NULL DEFAULT 0;
ALTER TABLE outbox ADD COLUMN edit_started_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE outbox ADD COLUMN retry_at INTEGER NOT NULL DEFAULT 0;
UPDATE outbox SET retry_at = next_attempt_at WHERE attempts > 0 OR last_error != '';
CREATE INDEX idx_outbox_coalescing ON outbox(destination_id, message_key, thread_id, edit_scope, state);
CREATE INDEX idx_messages_destination_updated ON messages(destination_id, updated_at);

-- Several webhook deliveries may now share one outbound snapshot.
CREATE TABLE outbox_deliveries (
    outbox_id INTEGER NOT NULL REFERENCES outbox(id) ON DELETE CASCADE,
    delivery_id INTEGER NOT NULL REFERENCES deliveries(id) ON DELETE CASCADE,
    PRIMARY KEY (outbox_id, delivery_id)
);
INSERT INTO outbox_deliveries(outbox_id, delivery_id)
    SELECT id, delivery_id FROM outbox WHERE delivery_id IS NOT NULL;
CREATE INDEX idx_outbox_deliveries_delivery ON outbox_deliveries(delivery_id);
