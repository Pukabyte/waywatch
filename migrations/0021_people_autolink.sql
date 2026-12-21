-- Automatic linking of accounts with the same name on different servers
-- (internal/people/autolink.go, docs/users.md). Additive only.

-- 1 when the account was linked by Waywatch itself, 0 when an administrator
-- linked it. Automatic linking never moves or overrides a linked account.
ALTER TABLE media_users ADD COLUMN auto_linked INTEGER NOT NULL DEFAULT 0;

-- Accounts an administrator unlinked (or whose person was deleted): automatic
-- linking never links them again. An explicit manual link removes the entry.
CREATE TABLE people_link_ignores (
    media_user_id INTEGER PRIMARY KEY REFERENCES media_users(id) ON DELETE CASCADE,
    created_at    INTEGER NOT NULL
);
