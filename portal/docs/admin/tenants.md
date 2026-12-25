# Tenants

![Tenants](../bilder/de/dark/tenants.webp)

A tenant gives a family, a club or a small business a **closed area** on the device: own users, an own folder and own limits. A **tenant administrator** manages the own people. The device administrator ("sysadmin", a member of `auth.admin_groups`) keeps everything and can **enter** any tenant to help as its administrator.

Tenants cover user management, websites per tenant (see [Websites](hosting.md)), **files**, **disk limits**, **sign-in claims**, an **activity view**, a **list of apps** and a **second-factor reset**. Installing catalogue apps for a tenant is not available (see "Apps").

**Default: off.** Without the switch all tenant routes answer 404, only administrators can sign in, and all existing accounts and apps behave as before (they belong to the implicit tenant `system`, the device level).

## Switching on

```toml
[tenants]
enabled = true
base = "/volume1/tenants"     # one folder per tenant below it
```

Then `systemctl restart nasportal nasportal-helper`. The sysadmin gets the **Tenants** app (area *Access*); `/api/meta` says `capabilities.tenants = true`.

## Roles and permissions

| Role | Applies to | May |
|---|---|---|
| Sysadmin | device | everything; create, change and delete tenants; enter a tenant |
| Tenant admin | one tenant | manage the users of the own tenant (create, change, set a password, disable, delete, reset the second factor), see the activity and the app list; roles and permissions |
| Tenant user | one tenant | what the admin grants (permissions `hosting`, `files`, `apps`, `users`); always: the own password and two-factor login |

An account belongs to **exactly one** tenant; sysadmin accounts belong to none. Whoever is in an administrator group is a sysadmin even if listed as a member somewhere. The tenant admin has all permissions; users have the ticked ones. Permissions are **enforced** where the feature exists: user management (`users`), websites (`hosting`), files (`files`) and the app list (`apps`).

## Accounts on the device

Tenant users are real Linux accounts:

* Name `<tenant>.<name>`, for example `meier.anna`. The tenant part has no `.` (`[a-z][a-z0-9-]{1,23}`) and neither has the user part (`[a-z][a-z0-9_-]{1,23}`); at most 32 characters in total (limit of `useradd`).
* **No shell** (`/usr/sbin/nologin`), **no sudo**, no further group. The primary group is `t-<tenant>`.
* Home below `<base>/<tenant>/home/<name>` (mode 0700), no entry in the `[home]` share, **no Samba account**.
* New accounts get the default sign-in origin like all new accounts (home network only unless changed).
* The folder `<base>/<tenant>/` belongs to `root:t-<tenant>`, mode 0770. When `base` is on btrfs it is its own **subvolume**, so a disk limit can be enforced (see "Disk limits").

The accounts also appear in the normal user list of the sysadmin. They should not be changed there: all changes belong in *Tenants*.

## Where the rights are checked

1. **Browser**: hides what does not work (comfort only).
2. **Sign-in layer** (`internal/server`): resolves a `Scope` once per request (tenant, role, permissions, sysadmin, "acting as") and puts it into the request context. Everything but the device level may only call the small **allow-list** `tenantRoutes`; **every other route answers 403**. A new route is closed to tenants until it is listed there. A test walks all routes of the portal as a tenant user, a tenant admin and a sysadmin inside a tenant.
3. **Handlers** of the tenant API check `scope.RequireAdmin()` and `scope.RequirePermission(...)`; the tenant never comes from the request, always from the scope.
4. **Root helper** (`tenant.Service`, the file explorer, the hosting service): checks the right of the acting account again. A tenant admin can only touch users of the own tenant; names are built from tenant and user part; every account operation checks that the **primary group** is `t-<tenant>` and that the account is in no administrator group. Groups, `sudo`, `ssh` and paths outside `<base>/<tenant>/` cannot be reached this way. A tenant admin cannot disable, delete or demote himself.

## Entering a tenant

*Tenants → Enter* (`POST /api/tenants/{id}/enter`) switches the session into the tenant. The portal then shows **exactly what the tenant admin sees** and a **banner** with "Back to the device" (`POST /api/tenant/leave`). While inside, device pages and other tenants are closed (403). The desktop layout inside a tenant is not saved and does not overwrite the own one.

A sysadmin acting in a tenant does **not** get the tenant's files (the file routes answer 403 for "acting"): the files are only reachable with the rights of the tenant's own accounts. For maintenance use the device explorer (place *volume1*).

Every change inside a tenant is in the change log with `user` (the real person), `tenant` and `acting_as` (`admin`). Entering and leaving are logged as `tenant.enter` and `tenant.leave`. Changes of a tenant admin carry `tenant` and no `acting_as`. Passwords are never logged.

## Managing tenants

| Action | Effect |
|---|---|
| Create | ID (fixed), name, limits, optionally the first administrator. Creates group `t-<id>` and folder `<base>/<id>` |
| Edit | name, limits (`users`, `disk_gb`, `ram_mb`, `cpu_percent`, `sites`, `apps`; 0 = unlimited), **disabled** |
| Disable | nobody of the tenant can sign in; running sessions end at once; accounts and data stay |
| Delete | only without users, with the ID typed. The group is removed, **the folder and its data stay** (archive or delete by hand). Creating a tenant whose folder `<base>/<id>` exists is refused ("folder exists – remove it or choose another ID"), so a new tenant never inherits the data of a deleted one |

The user limit (`users`) is enforced when users are created; `disk_gb` as a btrfs quota (see below); `sites` and the memory/CPU of websites by the [hosting](hosting.md) feature. `apps` and the app memory are stored for the app install, which does not exist yet.

## Files

Tenant users with the permission `files` use the **Files** app (the file explorer) with exactly **one root, "My area"** = `<base>/<tenant>`:

* The **root helper** decides the roots, never the browser: for an account that is a member of a tenant (`tenant.FileRoot`) it hands the explorer child the single root `mine` and nothing else – no Samba share, no place, no system path. A device administrator account keeps the old behaviour. The route `share` parameter is checked against that one root (any other name: 404).
* The tenant folder must be a real directory directly below `base` (not a symbolic link), the account's primary group must be `t-<tenant>`, and tenant and membership must be active; otherwise the helper refuses.
* Every action runs in the short-lived explorer child with the **UID, GID and groups of the tenant account** (the same safe path as for sysadmins; never root writing into a foreign folder). The Linux permissions of the tenant folder decide.
* Path checks are those of the explorer: paths are relative to the root, `..` and absolute paths are refused, and everything is resolved with `openat2(RESOLVE_BENEATH)`, so neither `..` nor a symbolic link leads out of the tenant folder.
* Preview, download (folders as ZIP), upload, new folder, rename, move, copy and delete work. There is **no recycle bin** and no time travel: deleting asks first and is final.
* Writes are audited as `file.*` with the tenant. When the disk limit is reached the write fails with "no space left".
* The header of the app shows used / limit of the tenant (`GET /api/tenant/usage`).

Routes (all with permission `files`, not for a sysadmin acting inside the tenant): `GET /api/explorer/shares|list|search|file|zip`, `HEAD /api/explorer/file`, `POST /api/explorer/upload|folder|rename|move|delete`.

## Security of the tenant folder

Members can write in `<base>/<tenant>` (group `t-<id>`), and the root helper works below it (website folders, home folders, deleting). Members must not be able to redirect that work with a symbolic link:

* The tenant folder is `root:t-<id>` with mode **1770**: the **sticky bit** keeps members from renaming or replacing the root-owned entries `home` and `sites` (and each other's top-level entries). Existing tenant folders get the bit when the helper first uses the tenant service and after each tenant change (idempotent; only folders owned by root with the group `t-<id>`, nothing else about the mode changes).
* Everything the helper does as root below a tenant folder is **link-safe**: the folder is opened without following links (`openat` with `O_NOFOLLOW`, component by component, `internal/fsx/safe.go`) and then created, chown-ed, chmod-ed, written or deleted relative to that descriptor. A link anywhere on the way makes the operation fail; recursive deleting removes links without following them and does not cross file system boundaries. This covers creating and deleting websites (`Prepare`, `Remove`), creating tenant accounts (home folders), deleting home folders and creating the tenant folder.
* **The explorer does not show `sites`.** The explorer root is still the tenant folder, but its top-level entry `sites` (the website folders `sites/<id>/{www,data,logs}`) does not exist for it: it is not listed, found by search, zipped, opened, read, renamed, moved or copied from or to, and no entry of that name can be created at the top level (`DenyTop` of the root, checked in the path resolution of the explorer child, not only in the listing; a path `sites/...` answers "not found"). Reason: a PHP file in `www` runs with the database access of the site, and the dumps in `data/dumps` hold the data, so the right `files` must not mean `hosting` plus the databases. Tenant users with the right `hosting` manage the files of their sites in the Websites page and with the SFTP accounts of the site (see [Websites](hosting.md)), not in the explorer. The Linux rights of the folder are unchanged (a member with a shell would still see it; tenant users have none). `home` stays visible. Moving the explorer root to a separate `files` folder is still in the backlog.

## Disk limits

`disk_gb` becomes a **btrfs qgroup limit** on the tenant subvolume (`tenant:<id>` in [Quotas](quotas.md)). It only **holds** when btrfs quotas are switched on for the volume, and they are off by default:

* The tenants page has the section **Disk limits (quotas)**. While quotas are off it says so, and every limit is marked *not enforced*; a tenant user sees "limit stored but not enforced" next to the storage bar.
* **Plan** (`GET /api/tenants/quotas`, nothing happens): the command `btrfs quota enable -- <mount>`, the warning that a **rescan** follows (on a small device with a large volume it can load the disk for minutes up to hours), and the undo `btrfs quota disable -- <mount>` (drops **all** limits of the file system, also those of shares and homes).
* **Switch on** (`POST /api/tenants/quotas/enable`, `{"confirm": true}`): enables quotas on the mount of the tenant folders (taken from the helper's own overview, never from the request) and then applies the stored limit of every tenant (`tenant.quota_sync`). Without `confirm` it answers 400. Audited as `quota.enable` and `tenant.apply`.
* **Apply stored limits** (`POST /api/tenants/quotas/sync`): repeats the second step. Needed because a limit set while quotas were off could not be applied.
* **Switch off** (`POST /api/tenants/quotas/disable`, `{"confirm": true}`; helper operation `quota.disable`, also `POST /api/quotas/disable` for the device level): the undo.
* Per tenant the page shows used / limit / percent and a warning from the threshold (default 90 %, `[quotas] warn_percent`). A tenant without a subvolume (base not on btrfs) says "cannot be enforced".

Tenant users see only the numbers of their own tenant (`GET /api/tenant/usage`).

## Sign-in claims (OpenID)

The portal as an identity provider ([OIDC](oidc.md)) knows tenant accounts:

* A **tenant account** can only sign in to an app whose entry in the sign-in service lists its tenant: `allowed_tenants = ["meier"]` (also in the editor of the sign-in service). An app **without** that list stays closed to tenant accounts; an app **with** it is closed to device administrators and other tenants. The group/user rule (`allowed_groups`, `allowed_users`) applies on top. A tenant account never needs to be in an administrator group.
* ID token and userinfo of a tenant account carry `tenant` (ID), `tenant_role` (`admin` or `user`) and `permissions` (list), and `groups` always contains `t-<id>`. The claims come with the scope `profile`, `groups` or the scope `tenant`. Accounts without a tenant get no such claim.
* Without `[tenants] enabled` none of this exists. Trusted devices and passkeys are not available to tenant accounts (see "Second factor").

## Activity

`GET /api/tenant/activity` (tenant admin, also a sysadmin inside a tenant; the device-level sysadmin may add `?tenant=<id>` or see all tenants): entries of the change log with `tenant == the own`, newest first, with filters `user`, `kind` (`users`, `sites`, `files`, `tenant`, `access`, `account`, `other`), `from` and `to` (dates) and `limit`. Only names and targets are copied from the entries (never the raw parameters; secrets are already masked when the log is written). When a sysadmin acted in the tenant a tenant admin sees "Device administration" instead of the name and cannot filter for it.

## Apps

The device offers the **data model and the list**, not the install:

* A catalogue template may carry `tenant_ok = true` in `meta.toml`. `Validate` then requires: no `[service]`, exactly one port (the web port), compose without `privileged`, `network_mode`, `cap_add`, `devices`, `pid`, `ipc`, `security_opt`, `extra_hosts`, `group_add`, `build`, no Docker socket, no `/proc`, `/sys`, `/dev`, no root user, volumes only `./folders` or named volumes (never host paths), no variable naming a host folder. A template that breaks this is invalid and not offered at all. The test `TestTenantAppAllowList` names the allowed apps, so a new one is a decision.
* Allowed: **bytestash** (code snippets), **cyberchef** (stateless tool), **drawio** (diagrams), **memos** (notes), **privatebin** (encrypted pastes, read-only container), **trilium** (notes/wiki). Reason: web only, data below the app folder, no privilege, no outgoing control of the host.
* Tenant admins (permission `apps`) see them under *My users → Apps* (`GET /api/tenant/apps`: name, description, memory, status; nothing of the device state). `install_available` is `false`.
* **Not available**: the install itself (compose project `t-<tenant>-<app>`, folder `<base>/<tenant>/apps/<app>`, memory from the tenant limits, a gateway entry with the tenant's domain only, a sign-in client with `allowed_tenants`). The catalogue manager is tied to one `apps_dir`, one project name per app id and a global port range; adding a tenant namespace means changes in ports, gateway and sign-in set-up and is a larger step.

## SFTP and Samba for tenant users

Tenant users have **no Samba and no SFTP access**. The device SFTP service ([SFTP](sftp.md)) accepts account names of the form `[a-z][a-z0-9_-]{1,30}` only; `<tenant>.<name>` contains a dot and is refused (a test pins this; the behaviour is unchanged). The websites of a tenant have their own SFTP accounts (see [Websites](hosting.md)). If the main administration wants to give a tenant user SFTP access on purpose, the options are (none is built, none is a switch in the interface):

1. SFTP accounts of a tenant website (already possible, limited to the site folder).
2. A normal device account (no tenant) that the administrator adds to `t-<tenant>` and publishes with the device SFTP service with the tenant folder as its mount. That account then has the rights of a tenant member on the files and no tenant scope in the portal.
3. Relax the name rule of `internal/sftp` for tenant accounts and add the tenant check there (code change, review needed).

## Second factor

* **One-time code (TOTP)** works for tenant accounts like for all accounts (the routes `/api/account/totp/*` are on the allow-list for the own account).
* A tenant admin can **reset the second factor** of the users of the own tenant (`POST /api/tenant/users/{name}/second-factor/reset`, action `user.mfa_reset`): removes the code secret and any passkeys, ends the user's sessions and trusted devices, and is in the change log. Not for the own account (use the account settings) and not across tenants.
* **Passkeys** and **trusted devices** are not available to tenant accounts: the passkey sign-in and the trusted-device check only accept administrator accounts.

## State

`tenants.json` in the state directory of the helper (`helper.state_dir`, default `/var/lib/nasportal-helper`), written atomically, mode 0640, only the helper writes. An unreadable file is never overwritten: the tenant features answer "unavailable" until it is repaired.

```json
{ "version": 1,
  "tenants": [ { "id": "meier", "name": "Familie Meier", "created": "…", "limits": { "users": 5, "disk_gb": 50, … }, "disabled": false } ],
  "members": [ { "user": "meier.anna", "tenant": "meier", "role": "admin", "permissions": ["hosting","files","apps","users"] } ] }
```

## Backup and restore

With the accounts (`/etc/passwd`, `/etc/group`, `/etc/shadow`) and `tenants.json` a tenant is completely described; the folder `<base>/<id>/` holds the data. The file belongs into the backup of the helper state. The second-factor secrets and passkeys of tenant accounts are in the normal TOTP directory.

## API summary

| Route | Who | What |
|---|---|---|
| `GET /api/tenant/usage` | every member | storage of the own tenant: used, limit, percent, state, whether it is enforced |
| `GET /api/tenant/activity` | tenant admin; sysadmin | activity view with filters |
| `GET /api/tenant/apps` | tenant admin (permission `apps`) | allowed apps, limits, `install_available: false` |
| `POST /api/tenant/users/{name}/second-factor/reset` | tenant admin (permission `users`) | remove the second factor of a user of the own tenant |
| `GET\|POST /api/explorer/…` | permission `files` | the file explorer on the single root `mine` |
| `GET /api/tenants/quotas` | sysadmin (device level) | plan and state of the disk limits |
| `POST /api/tenants/quotas/enable\|disable\|sync` | sysadmin (device level) | confirmed, audited |
| `POST /api/quotas/disable` | administrator | the undo of `POST /api/quotas/enable` |
