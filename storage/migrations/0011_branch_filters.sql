-- Branch patterns of a subscription, separated by spaces; empty means all.
ALTER TABLE subscriptions ADD COLUMN branches TEXT NOT NULL DEFAULT '';
