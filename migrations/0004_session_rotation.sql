ALTER TABLE sessions ADD COLUMN rotated_at TEXT NOT NULL DEFAULT '';
UPDATE sessions SET rotated_at = created_at;
