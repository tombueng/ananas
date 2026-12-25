# Cloud sync (rclone)

![Cloud sync (rclone)](../bilder/de/dark/cloud-sync.webp)

**Cloud sync** copies or mirrors folders of your shares to cloud storage and back: S3 compatible storage (Amazon S3, Backblaze B2, Wasabi, MinIO), Google Drive, Microsoft OneDrive, Dropbox, WebDAV (Nextcloud and others) and SFTP. The page is **Backup > Cloud sync**; it has the tabs *Tasks*, *Connections* and *Log*.

!!! note "Not the cloud backup"
    [Cloud backup](cloud-backup.md) writes encrypted **Kopia snapshots** into a repository in the cloud: versions, deduplication, restore with Kopia. Cloud sync keeps **plain files** next to your own: what you see in the cloud is what is in the folder, and every provider's own app or web page can open it. Use the backup to protect against loss, and the sync to share, publish or move files. A mirror is **not** a backup (a mistake in the folder is mirrored too, see the guards below).

!!! warning "Default: off, and not on small devices"
    Without `enabled = true` in the `[cloudsync]` table of `/etc/nasportal/config.toml` the root helper reads nothing, writes nothing and refuses every plan, change and test, and the job units refuse to start. The page appears only on devices with **at least 3 GB of RAM** (the DS213j with 512 MB never offers it). The routes are for administrators only; tenant scopes (also a system administrator acting inside a tenant) get 403 on every `/api/cloudsync` route.

```toml
[cloudsync]
enabled = true
# status_file = "/run/ananas/cloud-sync.json"   # for nasmelder; "" = do not write
```

Restart `nasportal` and `nasportal-helper` after changing the file.

## rclone is not installed by the portal

The portal only looks for `/usr/bin/rclone`. If it is missing, the page says so:

```sh
sudo apt install rclone
```

**Version.** Debian 13 (trixie) ships **rclone 1.60.1**, which is old. It is enough for everything on this page (S3, B2, WebDAV, SFTP, `rclone authorize`), but two things are worth knowing:

* Google, Microsoft and Dropbox change their sign-in rules from time to time. A new `rclone authorize` on a PC with a current rclone (download from rclone.org) works best; the token it prints is just JSON and can be used by the old rclone on the NAS.
* Newer providers and options (for example the S3 provider `Backblaze`, or `--max-delete-size`) are not in 1.60. The page only uses what 1.60 has.

## Connections

A connection (called a *remote* in rclone) is a section in **`/etc/ananas/rclone.conf`** (root, mode 0600). The portal writes only this file; your own `~/.config/rclone/rclone.conf` is not read. Sections you made by hand (for example a `crypt` remote) stay untouched and are listed, but cannot be edited on the page; jobs may use them.

**The portal never shows a secret again.** Keys, tokens, passwords and `rclone obscure` values are written into the file and never returned: the page only shows *stored* next to the field, and an empty field on a change means "keep". Secrets are not in the audit log (the object `credentials` is masked), not in the job output, not in a log, not on any command line. The output of rclone is cleaned before it is shown (see *Masking*).

Names: `^[a-z][a-z0-9_-]{1,31}$`.

| Type | Fields | Notes |
|---|---|---|
| **S3 compatible** | provider (AWS, Wasabi, Minio, Ceph, DigitalOcean, Scaleway, Other), endpoint (`host[:port]`, https only; empty for AWS), region, bucket (optional), access key ID, secret access key | Backblaze B2 can also be used over its S3 interface with provider *Other*. Non-AWS providers need an endpoint. The jobs add `--s3-no-check-bucket`, so a key without the right to create buckets works |
| **Backblaze B2** | account ID (or application key ID), application key, bucket (optional) | native B2 API |
| **WebDAV** | URL (https only), vendor (nextcloud, owncloud, sharepoint, sharepoint-ntlm, fastmail, other), user, password | the password is passed to `rclone obscure -` on **standard input** and stored obscured |
| **SFTP** | host, port (22), user, private key (PEM) **or** password, key passphrase (optional), host key (**required**) | without a host key the connection is refused (`sftp_no_hostkey`): get it with `ssh-keyscan -t ed25519 <host>` and check the fingerprint with the provider; rclone then checks the server against `/etc/ananas/rclone-hosts/<name>` |
| **Google Drive** | token, client ID/secret (optional), scope, shared drive ID, root folder ID | OAuth, see below |
| **OneDrive** | token, client ID/secret (optional), drive ID and drive type | OAuth. Set the drive ID and type (`rclone config` shows them on a PC); without them a warning is shown |
| **Dropbox** | token, client ID/secret (optional) | OAuth |

*Bucket* is only remembered by the portal (in its own state, not in `rclone.conf`): the connection test lists inside that bucket, which keys that may not list all buckets need.

### OAuth services: paste the token

There is **no browser flow on the NAS.** You create the token once on a PC with a browser:

1. Install rclone on the PC (rclone.org/downloads) and run, depending on the service

    ```sh
    rclone authorize "drive"      # Google Drive
    rclone authorize "onedrive"   # Microsoft OneDrive
    rclone authorize "dropbox"    # Dropbox
    ```

    If you want your own application (recommended for heavy use, because the shared rclone client is rate limited), add the client ID and secret: `rclone authorize "drive" "<client_id>" "<client_secret>"` and enter the same two values in the form.
2. The browser opens, you sign in and allow access. The terminal prints the token as one line of JSON between *Paste the following into your remote machine* and *End paste*.
3. Copy the JSON (`{"access_token":"…","token_type":"Bearer","refresh_token":"…","expiry":"…"}`) into the field **Token** of the new connection. The portal checks it: it must be JSON with `access_token`, a `refresh_token` (Google Drive, OneDrive) and an `expiry` that is a time. Text around the JSON is ignored.
4. *Test* the connection.

rclone renews the access token itself and writes it back into `/etc/ananas/rclone.conf`. That is why the job units may write `/etc/ananas` (and nothing else outside their own folders). If a refresh token is revoked or expires (Google *testing* apps expire after 7 days), run `rclone authorize` again and paste the new token with *Change*.

### Only managed connections are run

A job (which runs as root) only uses connections of the types of the forms (`s3`, `b2`, `webdav`, `sftp`, `drive`, `onedrive`, `dropbox`). A hand-written entry of another type (`local`, `alias`, `union`, `crypt`, `combine` ...) is listed but **not run, not tested and not accepted for a job** (`remote_unmanaged`): it could reach files of this device. The same holds for an entry of a managed type with an option that starts a program: any key named `ssh`, `password_command`, `pass_command`, or containing `command`, `cmd`, `shell`, `exec`, `script`, `program` or `helper`; and for an `sftp` entry without a host key (`known_hosts_file`). The check is made when a job is saved, in the plan of every run, and again by `nasportal cloudsync run` itself (a connection edited after the job was saved is never started); the list shows such a connection as not managed. Fix: create the connection again on the Connections tab.

### Test

*Test* runs `rclone lsd <name>:[bucket] --max-depth 1` with a timeout of 30 seconds and shows the first folders, or the error. The message is shortened and masked. The test is written to the audit log (it reaches out to the cloud with the stored credentials) but changes nothing.

## Tasks

A task connects a **NAS folder** (a share, optionally a sub folder) with a **cloud folder** of a connection.

| Direction | rclone | What happens |
|---|---|---|
| **Upload (copy)**, default | `rclone copy NAS → cloud` | new and changed files go up. **Nothing is ever deleted**, on neither side |
| **Mirror** | `rclone sync NAS → cloud` | the cloud folder becomes equal to the NAS folder: files that are gone from the NAS are **deleted in the cloud**. Only with the safeguards below |
| **Download (copy)** | `rclone copy cloud → NAS` | new and changed files come down into the chosen NAS folder. Nothing is deleted. Files with the same name are overwritten in that folder |

`bisync` (two-way) is not available.

### Which NAS folders are allowed

The same rules as for the [SFTP access](sftp.md): the folder must be below the data volume (`/volume1`) and below a share with a fixed folder. Refused: the whole volume, `homes`, system folders (`_vm`, `_docker-data`, `_apps`, `docker`, `.ananas`, `lost+found`) and everything that starts with `_`, `.`, `@` or `#`; names with other characters than letters, digits, space and `. _ + - ( )`; `..`, a leading `/`, backslashes, NUL and line breaks. The folder is resolved to its real path: **a symbolic link that leaves the share (or the volume) is refused**. rclone runs without `--links` and **never with `--copy-links`**; symbolic links inside the folder are skipped. The path is checked again before every run, so a folder that was replaced by a link later is not followed.

Cloud paths: letters, digits, space and `. _ + @ = , ( ) # ~ -`, separated by `/`; no `..`, no colon, no backslash, no control characters. For S3 and B2 the first part is the bucket (`bucket/folder`).

### Safeguards of the mirror

* **Dry run first.** A mirror task cannot be *armed* before a dry run (`--dry-run`) was made **and looked at**: the page shows the numbers (new, changed, to delete) and the first 50 files of each kind, and the confirmation text of *Arm* contains those numbers (`Arm mirror job x: … (dry run: 2 new, 1 changed, 12 to delete)`), so it cannot be given blindly. The dry run must belong to the task as it is now (a change of folder, filters or limits makes it stale **and disarms the task**) and must not be older than 7 days. A task that is not armed does not run, not by hand and not by its timer, and has no timer.
* **`--max-delete`.** Before a mirror run the number of files in the cloud folder is counted (`rclone size --json`). At most **10 %** of them (rounded up, at least 1), **but no more than 100** files may be deleted per run; both numbers are settings of the task. If rclone would delete more, it stops with an error. An empty or missing cloud folder allows no deletion at all. If the count fails, the run does not start.
* **Backup folder.** By default (can be switched off) deleted and overwritten files are not lost but **moved to `<cloud folder>-deleted/<YYYY-MM-DD>`** (`--backup-dir`), next to the target, never inside it. For S3 and B2 the target must therefore be at least `bucket/folder`. The portal never cleans these folders up; use a lifecycle rule of the provider.
* The target of a mirror may not be the root of a connection.

### Filters, limits, schedule

* **Filters:** include and exclude patterns (one per line, at most 20 each; letters, digits, space and `. _ * ? / [ ] { } + , ! @ = ( ) # ~ -`, no `..`), maximum file size (`500M`, `2G`) and minimum age (`15m`, `1h`, `2d`; younger files are left for the next run). The patterns become `--filter "- …"` and `--filter "+ …"`; when includes exist, everything else is excluded. Folders the NAS makes for itself (`@eaDir`, `#recycle`, `.snapshots`, `lost+found`, `.Trash-*`) are always excluded.
* **Bandwidth** (`--bwlimit`): default `07:00,5M 23:00,off` (5 MiB/s by day, unlimited at night). Plain rates (`5M`, `500k`, `off`), up/down rates (`1M:500k`) and timetables (`08:00,2M 23:00,off`) are accepted; anything else is refused.
* **Parallelism:** `--transfers 2` and `--checkers 4` by default (1 to 8 and 1 to 16). Keep it low on small devices.
* **Schedule:** none, daily (`HH:MM`) or weekly (weekday and `HH:MM`).

### Running

* **Run now** and **Dry run** need a confirmation like every change; **Cancel** stops a running task (`systemctl stop`; rclone gets SIGTERM and finishes cleanly).
* **Last run:** duration, transferred bytes and files, checks, deletes, errors and **checksum errors** (rclone reports a file as corrupted on transfer or a hash that differs).
* **Log:** the last 200 lines of each run (the last 10 runs are kept), with secrets masked.

## How it runs

**Scheduler: one systemd timer per task.** A timer survives a restart of the helper and of the portal, catches up after a reboot (`Persistent=true`) and spreads the start (`RandomizedDelaySec=10min`). The helper writes:

| File | Content |
|---|---|
| `/etc/systemd/system/ananas-cloudsync@.service` | template: `Type=oneshot`, `ExecStart=/usr/bin/nasportal cloudsync run %i --config /etc/nasportal/config.toml` and the limits below |
| `/etc/systemd/system/ananas-cloudsync@<job>.service.d/10-job.conf` | per job: `ReadOnlyPaths=<NAS folder>` (upload, mirror) or `ReadWritePaths=<NAS folder>` (download) |
| `/etc/systemd/system/ananas-cloudsync@<job>.timer` | only with a schedule, and for a mirror task only while it is armed |
| `<helper state>/cloudsync/jobs.json` | the tasks (no secrets), `remotes.json` (bucket and test result of a connection), `runs/<job>/`, `dryrun/<job>.json`, `locks/` |

**Process start:** the unit starts `nasportal cloudsync run <job>`. That small program reads the stored task, checks again that the folder and the connection are fine, counts the target for `--max-delete`, builds the rclone command line as a **list** (no shell) and runs `/usr/bin/rclone`. Nothing in the unit holds a command line or a secret, so a timer needs only the task name. *Run now* is `systemctl start --no-block ananas-cloudsync@<job>.service`; the dry run is a transient unit `ananas-cloudsync-dry-<job>` made with `systemd-run` and the same limits (the same way the memory page starts programs that need more rights than the helper's own sandbox).

**Limits of every run:** `Nice=10`, `IOSchedulingClass=idle` (the same as `nice -n 10 ionice -c3`), `CPUQuota=60%`, `MemoryMax=1G`, `ProtectSystem=strict`, `ProtectHome=yes`, `PrivateTmp=yes`, `NoNewPrivileges=yes`, `ProtectKernel*`, only `AF_UNIX/AF_INET/AF_INET6`. Writable: the state folder of the module, `/run/ananas` (status file) and `/etc/ananas` (token renewal), plus the target folder of a download. A run holds a lock (`flock`) per task, so a task never runs twice at the same time.

### Masking

Everything that rclone prints goes through one filter before it is stored or shown: the secrets of the connection (all values in its section, and the parts of a token) wherever they appear, PEM private keys, `Authorization:` lines, JSON fields like `"access_token":"…"`, `label = value` and `label: value` where the label ends in `token`, `secret`, `key`, `pass`, `password`, `credential`, `bearer`, `key_id`, passwords inside URLs, AWS access key IDs and Google/JWT tokens. The command line of rclone holds no secret, and rclone runs at log level `INFO` (`DEBUG` only for a dry run, which is never stored line by line).

### Status file for nasmelder

`/run/ananas/cloud-sync.json` (mode 0644, written atomically at every change, at the start and end of every run and whenever the page reads the status):

```json
{
  "updated": 1796302800,
  "enabled": true,
  "jobs": [
    {"name": "fotos-nach-b2", "direction": "upload", "last_ok": true, "last_result": "ok", "last_error": "",
     "last_end": 1796270000, "age": 32800, "running": false, "armed": true, "schedule": "*-*-* 02:30:00"}
  ]
}
```

`last_result` is `ok`, `error`, `aborted`, `skipped` (a mirror task that was not armed) or `never`; `age` is the number of seconds since the last run ended (`-1`: never). `age` is as of `updated`.

## Reference

* Configuration: [`[cloudsync]`](../reference/config.md). API: [`/api/cloudsync`](../reference/api.md).
* Helper operations: `cloudsync.status`, `cloudsync.plan`, `cloudsync.apply`, `cloudsync.test` (audited), `cloudsync.dryrun`, `cloudsync.log`. Changes are `request.action` of `plan`/`apply`: `remote_save`, `remote_delete`, `job_save`, `job_delete`, `job_arm`, `job_disarm`, `job_run`, `job_dryrun`, `job_cancel`.
* Code: `internal/cloudsync`, helper glue `internal/priv/cloudsync.go`, routes `internal/server/cloudsync.go`, page `web/src/pages/CloudSync.svelte`.
