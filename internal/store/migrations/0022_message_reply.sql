-- A planner reply can name the user message it answers, and how far along it is.
ALTER TABLE messages ADD COLUMN in_reply_to TEXT NOT NULL DEFAULT '';
ALTER TABLE messages ADD COLUMN reply_status TEXT NOT NULL DEFAULT '';
