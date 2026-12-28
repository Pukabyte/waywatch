-- Contact details of media server accounts (docs/users.md). Additive only.

-- The WHMCS client an account belongs to (internal/people/whmcs.go).
ALTER TABLE media_users ADD COLUMN whmcs_client_id INTEGER;

-- The account's email address (internal/people/email.go). email_manual is 1
-- when an administrator typed it: reading addresses from the server never
-- replaces it, and turning that off keeps it.
ALTER TABLE media_users ADD COLUMN email TEXT NOT NULL DEFAULT '';
ALTER TABLE media_users ADD COLUMN email_manual INTEGER NOT NULL DEFAULT 0;
