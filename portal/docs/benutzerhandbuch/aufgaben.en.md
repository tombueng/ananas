# Tasks

![Tasks](../bilder/en/dark/tasks.webp)

Tasks are scheduled jobs of the NAS (systemd timers), such as the hourly snapshots (*btrbk*), the weekly SSD trim (*fstrim*) or your own scripts such as *ladebericht*.

## What the page shows

| Column | Meaning |
|---|---|
| Last | when the task last started |
| Next run | when it starts again; empty if switched off |
| Result | *successful*, *failed (code)* or *running* |
| active | whether the task runs automatically |

## Operating

- **Run now** starts the task immediately, regardless of the schedule.
- The **active** switch turns the task on or off (`systemctl enable/disable --now`). Switching off asks first.
- **Log** shows the output of the last runs on the [Logs](protokolle.md) page.

If a task *failed*, the reason is almost always in the log.

!!! note "Which tasks appear"
    Only timers listed in `[tasks] timers` in `/etc/nasportal/config.toml` can be operated here – so nobody can start arbitrary system services through the portal.
