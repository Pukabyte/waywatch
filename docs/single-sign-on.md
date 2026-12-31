# Single sign-on

People can sign in to Waywatch through an OpenID Connect (OIDC) provider, such
as Authentik, Authelia, Keycloak, Pocket ID, Google or Microsoft Entra ID.
Password sign-in keeps working next to it.

LDAP is not built in. Put a provider that reads your directory (Authentik,
Authelia, Keycloak) in front of it.

## Set it up

1. Set `WAYWATCH_BASE_URL` to the address people open, for example
   `https://waywatch.example.com`.
2. At the provider, create a client (application) for a web app with the
   authorization code flow and this redirect address:

   ```text
   https://waywatch.example.com/api/v1/auth/oidc/callback
   ```

   Allow the scopes `openid`, `profile` and `email`.
3. Give Waywatch the client and restart it:

   ```yaml
   environment:
     WAYWATCH_BASE_URL: https://waywatch.example.com
     WAYWATCH_OIDC_ISSUER: https://auth.example.com/application/o/waywatch/
     WAYWATCH_OIDC_CLIENT_ID: waywatch
     WAYWATCH_OIDC_CLIENT_SECRET: ...
     WAYWATCH_OIDC_NAME: Authentik
   ```

   The issuer must be written exactly as the provider does, including a slash
   at the end if it has one. It is the `issuer` value at
   `<issuer>/.well-known/openid-configuration`.

The sign-in page now has a second button.

## Who gets which account

- **Existing accounts** are connected by their owner: sign in with the
  password, then **Settings → My account → Single sign-on → Connect**.
  Waywatch never connects an account because the name or email address is the
  same: somebody who can choose those at the provider could take the account.
- **People without an account** are turned away, unless
  `WAYWATCH_OIDC_CREATE_ROLE` names a role. They then get an account with that
  role and access to all servers; change either under **Settings → Accounts**.
  Everybody your provider lets through gets in this way, so limit who may use
  the client there. Roles that can manage accounts, and *admin*, are refused.

Permissions always come from the Waywatch role; groups from the provider are
not read.

## Good to know

- Two-factor sign-in that is turned on in Waywatch is asked after single
  sign-on too. Leave it off for accounts whose provider already asks.
- Disabling an account in Waywatch closes it. Removing somebody at the provider
  stops new sign-ins, but an open session lasts until it ends (30 days, or 7
  without use), so disable the account in Waywatch as well.
- Signing out of Waywatch does not sign out of the provider.
- An account that single sign-on created has no usable password. If the provider
  is gone, `waywatch recover-account <username>` on the host gives it one.
- When something fails, the sign-in page names the kind of problem and the log
  has the details (`single sign-on failed`).

This was tested against a simulated provider in the test suite, not yet against
each product named above.
