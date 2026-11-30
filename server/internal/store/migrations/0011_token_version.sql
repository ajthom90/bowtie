-- Bumped whenever a user's sessions must end (password or role change).
-- Access tokens carry the version they were issued under; a mismatch is 401.
ALTER TABLE users ADD COLUMN token_version INTEGER NOT NULL DEFAULT 0;
