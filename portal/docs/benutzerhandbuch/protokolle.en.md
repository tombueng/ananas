# Logs

![Logs](../bilder/en/dark/logs.webp)

The page has three tabs:

- **System log** – the latest journal entries of the most important services (described below),
- **Change log** – every change made through the portal,
- **Background jobs** – long actions such as updates or permission transfers with their output.

## Change log

Every action that changes something – adding a user, setting a password, changing a share, stopping a container, setting the fan … – is listed with time, user, IP address, details and result. Passwords are never logged. Failed attempts are highlighted red. The file is `/var/log/nasportal/audit.log` on the NAS (one JSON line per action).

## Background jobs

Long actions keep running in the background even if you close the window. The top bar shows how many are running. Here you see all jobs since the portal last started and can reopen their output. The output is also kept in `/var/log/nasportal/jobs/`.

## System log

Read the latest entries in the system log (*journal*) of the most important services – without a console. Which services appear is set by the `units` list in the `[services]` section of the configuration.

## Using it

- Pick the **service** on the left (at the top on a phone).
- **Level:** *All*, *Warnings and errors* or *Errors only*.
- **Filter text** searches message and program name.
- **Lines:** 100 to 1000 of the newest entries.
- **Refresh every 10 s** fetches new entries automatically while the page is visible.
- **Copy** puts the shown lines on the clipboard, e.g. for an error report.

The newest entries are at the bottom. **Errors** are highlighted red, **warnings** yellow. For a timer such as `btrbk.timer` the page also shows the log of its service (`btrbk.service`), because that is where the run reports what it did.

Search (`Ctrl`+`K`) jumps straight to a service's log, e.g. with “Log: smbd”.

## Levels

| Level | Meaning |
|---|---|
| emergency, alert, critical, error | Something went wrong. Read the message; the cause is often right there. |
| warning | Unusual, but the service keeps running. |
| notice, info | Normal operation. |
| debug | Details for troubleshooting, shown faded. |

## More on the console

```
journalctl -u smbd -f            # follow live
journalctl -u smbd --since today
journalctl -b -p err             # all errors since boot
```
