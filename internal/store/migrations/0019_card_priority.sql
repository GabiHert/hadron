-- Cards gain a priority: high, normal or low. It decides which idle sessions Hadron puts to sleep
-- first to save memory; high ones never sleep on their own.
ALTER TABLE cards ADD COLUMN priority TEXT NOT NULL DEFAULT 'normal' CHECK (priority IN ('high', 'normal', 'low'));
