# App access policy

Applies to apps that sign in through the portal (OIDC clients):
`allowed_users`, `mfa`, `mfa_origins` in `[[oidc.clients]]`, edited on the
sign-in service page, matrix view "Who may do what", and sign-in
of standard users (normal accounts) to apps that name them, see below. Not
covered: gateway services and VMs.

Goal: in user management, decide who may use which app, require MFA for
certain apps or from certain networks, and set things per user or per app.

## Rules
- `[[oidc.clients]] allowed_groups`: user must be in one group (empty = all).
- `auth.totp_required_groups`: MFA required at portal login for groups.
- `internal/access`: per user, from which origins (lan/tunnel/internet) the
  portal login is allowed. Gateway: per service network allow lists.
- Administrators sign in to apps by the app rules; tenant accounts only to apps
  that name their tenant; standard users only with `[oidc] allow_standard_users`
  (see "Standard users").

## Policy object (one per app, stored with the client)
```
allowed_groups = [...]
allowed_users  = [...]            # single users in addition to groups
mfa            = "never|always|from_origins"
mfa_origins    = ["tunnel","internet"]   # used when mfa = from_origins
```
Evaluation at `/oidc/authorize` (internal/server/oidc.go, step 4):
1. user allowed? (users OR groups OR no restriction) else `access_denied`
2. MFA needed? (always, or session origin in mfa_origins) and session AMR has
   neither `otp` nor `trusted_device` → step-up: end session, redirect to
   login with `mfa=1` (login then demands TOTP, ignores trusted device);
   user without TOTP → page "set up MFA first".
3. audit event with reason; AMR/ACR claim `acr` set to what was done.

## Standard users
Class of account: regular (UID 1000-59999), no admin group, no tenant account
(tenant state or group `t-<id>`), not locked/expired. Off by default
(`[oidc] allow_standard_users = false`, enforced in the server).

Policy per app (`oidc.Client.AllowedStandard`): the login is in `allowed_users`
(case-insensitive) OR the account has a group of `allowed_groups` that is not
an admin group. No list, or `allowed_tenants` set: closed. Administrators keep
`AllowedIn` (empty list = everybody); tenant accounts keep `allowed_tenants`.

Separation from the portal: the sign-in creates `auth.Session.AppOnly` under
its own cookie; `authed` and `/api/auth/verify` read only the portal cookie and
also refuse `AppOnly` sessions; `/api/login` accepts a standard user only for
the `/oidc/authorize` target of an app that names it, else it answers like a
wrong password; passkey and TOTP steps go through the same check
(`finishLogin`). `accountValid` keeps a portal verdict and an app verdict per
account. The token endpoint (`PeekCode`) and userinfo check account and policy
again. No refresh tokens exist.

Second factor: `mfa`/`mfa_origins` unchanged (TOTP at the login page, passkey if
present, same limits and guard). Self-service for the second factor, password
and passkeys of standard users is not available (no portal access for them).

## Limits
- standard users cannot set up their own TOTP/passkeys/password (needs a
  narrow self-service page on the sign-in service, authenticated by the app
  session only); without it `mfa = always` apps stay closed to accounts without
  a second factor.
- step-up flow needs the login page parameter `mfa=1`.
