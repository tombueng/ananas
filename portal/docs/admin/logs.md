# Logs (log centre)

![Logs (log centre)](../bilder/de/dark/logs.webp)

The page **Logs** reads the logs of the whole device in one viewer: system services (journald), the kernel, Docker containers, the nginx logs and cron runs of hosted websites, sign-ins (SSH, portal, Samba) and the portal's own change log. It filters by period, level and text, follows live, exports to a text file, shows the health of the logs and, if switched on, changes the journald limits.

All of it is read-only except the *Health and settings* tab, and that part is **off by default**:

```toml
[logs]
manage = true                          # journald limits and "clean up now" (default false)
extra_units = ["nginx.service"]        # more systemd units administrators may read
samba_log = "/var/log/samba/log.smbd"  # read for the sign-in view; "" = not read
```

Reading needs no switch. Restart `nasportal` and `nasportal-helper` after changing the file.

## Who sees what

| Account | Sources |
|---|---|
| Device administrator | everything below |
| Tenant member with the permission *hosting* (also a system administrator acting inside a tenant) | only the logs of the tenant's own websites: `access`, `error`, cron runs and the containers of those sites |
| Everybody else | nothing |

The rule is enforced in the root helper from the *acting account*, not from what the web process asks for: system sources are for device administrators outside of a tenant, site logs and containers go through the same ownership check as the websites page. The administrator routes (`/api/logs/...`) are not on the tenant allow-list, so a tenant scope gets 403; tenants use `/api/hosting/logs/...`.

## Sources

| Source | Where it comes from | Limits |
|---|---|---|
| `unit:<name>` | `journalctl -u <name>` (a `.timer` also reads its `.service`) | only units from the built-in list (`ssh`, `docker`, `nasportal`, `nasportal-helper`, `cron`), `[services].units` and `[logs].extra_units`; the name is checked against the list and the syntax, arguments are passed as a list, there is no shell |
| `kernel` | `journalctl -k` | |
| `container:<name>` | Docker API (`logs`, last 2000 lines with timestamps) | administrators: names from the container list; tenants: containers of their own sites |
| `site:<id>:access`, `site:<id>:error` | `<site folder>/logs/access.log` and `error.log` of nginx | the file is opened *inside* the site folder with `os.Root`: no `..`, no symlink (a container controls the content of `logs/`, so a link to `/etc/shadow` is refused), only regular files; only the last 4 MiB are read, by seeking from the end; a first line that starts in the middle is dropped |
| `site:<id>:cron` | recorded cron runs of the site (the last 20 per job) | |
| `auth` | `journalctl -u ssh.service -u sshd.service` (accepted / failed / invalid user), the portal's change log (`login`, `login.password`, passkey sign-ins) and the Samba log (`authentication for user [x] ... succeeded / FAILED`) | the Samba log is the one file from `[logs].samba_log`, which must lie below `/var/log` |
| `audit` | the change log of the portal (without the sign-ins) | |

Samba writes authentication results only at log level 2 or higher (`log level = 2` in `smb.conf`); at the default level the Samba part stays empty.

## Filters and search

* **Period**: last hour, day, week or a custom period. A period with an end disables *Follow live*.
* **Level**: errors (priority 0 to 3), warnings (up to 4), info (up to 6), all. Sources without a level get one: nginx access by status (5xx error, 4xx warning), nginx error log by its own level, containers by words in the line (`error`, `fatal`, `warn`, `debug`), sign-ins by result (a failure is a warning), cron runs by status.
* **Text**: case-insensitive substring of the message and the program name, searched on the server. The search runs on the masked text, so a hidden value cannot be found by searching for it.
* **Boot** (journal sources): all, current, previous.
* **Entries**: 200 to 5000 (the maximum of one answer). Older entries are loaded page by page with the cursor of the answer.
* **Follow live**: while the page is visible, the page asks every 2 seconds for entries after the newest one (`after` cursor). There is no WebSocket: lines are small and the poll is cheap. It stops when the page is hidden.
* **View**: wrap lines, monospace, local time or UTC, highlighting of the search text.

Several sources are merged by time. Every source is read up to a limit (20,000 journal lines, 4 MiB of a file, 2000 container lines); when that limit cuts the period, the answer carries a warning that the page shows.

## Masking

Before a line leaves the server, credentials are hidden (`***`): values after `password`, `passwd`, `secret`, `token`, `api key`, `access key`, `private key`, `credential` and `session id`; `Authorization` and `Cookie` headers; `Bearer` tokens; JWTs; `user:password@` in URLs; private key blocks; long hex or base64 strings after words such as `key`, `secret`, `token`, `hash`, `signature`. Masking is a safety net, not a guarantee: an application can log a secret in a form that nothing recognises.

## Errors and warnings of the last 24 hours

At the top (administrators): per service the number of errors (priority 0 to 3), warnings (4) and the latest message. A click on a service opens its log, filtered to warnings and errors. The server reads `journalctl -p warning --since=@<24 h ago> -o json` (at most 20,000 lines; when the journal has more, the table says that only the newest were counted), counts in Go and keeps the result for 60 seconds. Services that are not readable sources are listed but not clickable.

## Export

*Export* downloads the entries of the current filter as `logs-<time>.txt`, **newest first**, one line per entry (`time level [source] program[pid]: message`; continuation lines of a multi-line entry are indented). The export is streamed in pages of 5000 entries and stops at **20 MiB** with a note at the end; narrow the period or the filter for more.

## Health and settings

Read-only (always):

* the size of the journal (`journalctl --disk-usage`), the number of files, the storage mode and the limits in force,
* the ten largest files below `/var/log` (names and sizes, never the content),
* logrotate: installed, timer state, time of the last run, result, number of rules,
* the Docker log driver and size limit from `/etc/docker/daemon.json`, with a hint when `json-file` has no `max-size`.

The portal does not change the Docker daemon or logrotate; the page only explains how.

Changeable with `[logs] manage = true`, for administrators:

| Setting | Range | Written to |
|---|---|---|
| `SystemMaxUse` | 50 MiB to 8 GiB | `/etc/systemd/journald.conf.d/90-ananas.conf` |
| `MaxRetentionSec` | 1 day to 2 years | the same drop-in |
| `Storage=` | shown only | `/etc/systemd/journald.conf` is never touched |

A change works like the memory page: *Check* (dry run with steps, warnings and refusals), a confirmation (the title of a fresh plan, for example `journald: SystemMaxUse=500M, MaxRetentionSec=30d (restart journald)`), a job with a live log, an entry in the audit log, and *Undo last change* (the drop-in as it was before; one level). `systemctl restart systemd-journald` runs only when *Restart* is ticked in the confirmed plan; otherwise the limits apply at the next start. Warnings: the limit is below the current size (the oldest entries go at the restart), a retention under 7 days, another file that overrides the portal, a journal kept in RAM only.

**Clean up now** (`journalctl --vacuum-size=` and/or `--vacuum-time=`) first shows how much it would free: only archived files count, oldest first for the size limit, those older than the cut-off for the time limit; the files journald writes to are never deleted. The deletion cannot be undone and needs the confirmation of the preview.

## API

See [API](../reference/api.md): `/api/logs/sources`, `/query`, `/export`, `/overview`, `/health`, `/settings/plan|apply|revert`, `/vacuum/plan|apply` and the tenant routes `/api/hosting/logs/sources|query|export`. Helper operations: `logs.sources`, `logs.query`, `logs.overview`, `logs.health`, `logs.plan`, `logs.apply`, `logs.revert`, `logs.vacuum_plan`, `logs.vacuum` (the last three and `logs.revert` are written to the audit log).

## Not covered

* The helper's sandbox must let the helper read `/var/log` and the site folders and write `/etc/systemd/journald.conf.d`; the packaged unit has no `ProtectSystem`, so it can.
* Nginx logs of the device (outside hosted sites), `auth.log` and other files below `/var/log` cannot be read, only listed by size.
* Log lines of a container that was removed are gone with the container.
