-- State of long-lived items (pull requests) outlives the message references.
ALTER TABLE notification_states ADD COLUMN keep_until INTEGER NOT NULL DEFAULT 0;
