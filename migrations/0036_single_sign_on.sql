-- Single sign-on: which identity of the OpenID Connect provider an account
-- belongs to (issuer and subject). NULL for accounts with only a password.
ALTER TABLE accounts ADD COLUMN sso_subject TEXT;
CREATE UNIQUE INDEX idx_accounts_sso_subject ON accounts(sso_subject) WHERE sso_subject IS NOT NULL;
