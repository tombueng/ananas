# Automatic updates

One section, **Automatic updates**, on the page *Updates & restart* (`/system#auto-updates`) shows and sets the three kinds of automatic updates of the NAS. The principle: everything is **automatic by default**. The section (`GET /api/updates/auto` too) is for **administrators only**; changing something asks for confirmation in a dialog, and the request must carry the name of the action in `confirm` (`updates.app_mode:<project>`, `updates.ha_settings`, `updates.ha_run`; the page sends it after the dialog), otherwise it answers 400. Every change is written to the change log (audit) with the acting user. Tenant users do not see it and every route answers 403 for them.

## Placement

The section sits on the system page next to the Debian package updates, the automatic restart time and the power schedules, with a link to the update history. It uses the same job dialog, confirmation dialog and audit log as the rest of the page.

## Apps and containers (ananas-appupdate)

Shown only when the device has Docker (`capabilities.docker`; the DS213j has none) and `ananas-appupdate` has written its status file.

- **Per project:** mode (*Automatic*, *Report only*, *Off*), source (catalogue or configured), last result and the pending images.
- **Results:** `current` (up to date), `updated`, `notify_only` (update available, waits), `rolled_back`, `error`, `off`, `idle`.
- **Last run and next run:** the time of the status file and the next trigger of `ananas-appupdate.timer` (read only).
- **Changing the mode** writes `<state_dir>/modes.json` (`/var/lib/ananas-appupdate/modes.json`, `{"project": "auto|notify|off"}`) atomically (temporary file in the same directory, `rename`, mode 0644, owner root; other entries stay). `ananas-appupdate` reads the file at the start of its next run; it wins over the configuration file. Until then the row says "applies from the next run". `state_dir` and the status file come from `/etc/ananas-appupdate/config.toml` when it names them (absolute paths only), else the defaults.
- **No "update now" button.** The page states that the run starts by itself at the timer time.
- **Safety text** on the page matches the implementation: before an automatic update the data folders get a read-only Btrfs snapshot (kept `keep_days`, 14 by default); if the new version does not run stably within `check_time` (10 minutes by default) the update is rolled back (data from the snapshot, previous version); database major versions and projects that already have a problem are only reported.

## Home Assistant (ananas-ha-update)

Shown only when `/usr/local/sbin/ananas-ha-update` exists (the DS218+).

- **State:** result of the last run (`current`, `updated`, `failed`, `rolled_back`, `failed_rollback_failed`, `check`, `running`), time, backup name, steps with errors, what is pending and what is switched off. A check (`--check`) overwrites `status.json`; the script keeps the last real run under `previous`, so the page still shows it.
- **Settings:** master switch (enables or disables `ananas-ha-update.timer`), the parts *Apps*, *Supervisor*, *Core*, *Operating system*, and the time of the nightly run (HH:MM, 00:00–23:59). The parts go to `/etc/ananas/ha-update.json` (`{"apps":true,"supervisor":true,"core":true,"os":true,"time":"02:30"}`, atomic). The script reads it on every start; a missing file or key means "update it", and parts that are off are listed under `skipped` in the status file. The time goes to the drop-in `/etc/systemd/system/ananas-ha-update.timer.d/zeit.conf` (`OnCalendar=` reset, then `OnCalendar=*-*-* HH:MM`), followed by `daemon-reload` and a timer restart. Removing the drop-in restores 02:30.
- **Check now** runs `ananas-ha-update --check` as a job (read only; it talks to the VM through the guest agent and installs nothing).
- **Update now** (confirmation) starts `systemctl start --no-block ananas-ha-update.service`, the same service as the timer. A second start while it runs answers 409. The result appears in the status; the page polls every 5 s meanwhile.

## Device (Debian)

Read only: security updates allowed (from `apt-config dump`, origins with "security"), run interval (`apt-daily-upgrade.timer`, hourly on both devices), automatic restart when needed and its time (04:30), the allowed sources, next run. The restart time is set in *Automatic restart* on the same page.

## Helper operations

| Operation | Kind | What it does |
|---|---|---|
| `updates.auto_status` | read | all three parts |
| `updates.app_mode` | audited | `{project, mode}`; project `^[a-z0-9][a-z0-9_.-]{0,63}$` and present in the status file, mode `auto`, `notify` or `off` |
| `updates.ha_settings` | audited | parts, time, timer on/off |
| `updates.ha_check` | audited, job | `ananas-ha-update --check` |
| `updates.ha_run` | audited | start the update service |

Anything else is refused by the helper ("unknown operation"). All paths are resolved below a root directory (`/`), so tests run in a temporary tree. The routes are listed in the [API reference](../reference/api.md).
