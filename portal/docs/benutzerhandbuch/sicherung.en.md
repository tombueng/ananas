# Backup

![Backup](../bilder/en/dark/backup.webp)

Snapshots protect against mistakes. Only a copy somewhere else protects against drive failure, theft or fire. This page shows honestly what exists today and, above all, **what the backup is doing right now**.

## Outgoing backup: what is happening now?

For every backup job a sentence at the top says how things stand, for example *nas1 is backing up to nas2 right now*. Below it:

- **From and To:** which machine and which folders are backed up and where the data goes. With several folders you open the list.
- **Started:** since when the run has been working.
- **How much, how fast:** *X of Y backed up (Z %)* with a bar, below it *still to examine A, of which about B will probably be transferred (estimate)* and *transferred so far C*. Y is the sum of the source sizes the backup script estimates with `kopia snapshot estimate`; finished folders count with their actual size. B takes the share of new data in the folders already done and applies it to the rest, so it is only an estimate and is missing until a folder is done. If the size is not known yet the page says so instead of showing zeros. **Speed** shows *average* (transferred data divided by the time the backup was working), *now* (last 5 minutes) and *peak* (since the pass began) plus a rough time left. Everything stays visible while *paused* and after an abort (state when it stopped).
- **Limit and priority:** The backup tunnel is throttled so that video calls do not suffer: to 50 % by day and 80 % from 1 to 6 o'clock of the line's upload rate (set in `/etc/default/tunnel-drossel`); when both NAS are on the same network it is unthrottled. No **priority marking** (DSCP, priority classes) is set: video calls are protected by the limit, not by priority. Only the tunnel's queue is checked; the portal cannot see whether the router prioritises.
- **Transfer rate, last 24 hours:** chart of the rate at the tunnel interface (5-minute average) with the limit as a dashed line. Everything that goes through the tunnel is measured, not only this backup.
- **Now: source n of m:** Kopia backs up the folders one after the other. The bar shows how far the folder in progress is. Next to it: *examined* (what Kopia checked), *of that newly read* (what had changed and had to be read), *transferred* (what actually went to the remote site), the speed and the time left **for this folder**.
- **Whole run:** with older backup scripts without a size estimate: how much of the total is done. The total is then the size of the last complete run.
- **Sources:** all folders with size, share and state (done, running, open) and what has been transferred.

The history service works out speed and time left from its own measurements of the last half hour (Kopia's own time estimate is not needed); for the first minutes of a folder they are not shown yet. The time left **for this folder** is the reliable figure. Under *Whole run*, when the total is known, there is also a **rough time left** for the whole run: the rest of this folder plus the folders still to do at the same speed. Unchanged data goes faster, so the run often ends sooner.

During a run the page asks every 5 seconds. If Kopia reports nothing for more than five minutes a note says so; with a very large file that is normal.

| State | Meaning |
|---|---|
| **running** | A run is working right now. |
| **waiting** | No run, the last one was fine. The next time is shown below. |
| **paused** | An administrator has stopped the job. Nothing runs and the schedule is off until it is resumed. |
| **failed** | The last run ended with an error. The note names the log. The next run continues where the error happened. |
| **never ran** | There is no successful run yet. |

!!! note "First full backup"
    The first run transfers everything and can take days on a DSL line. It is marked *First full backup*. Only after it, the off-site backup counts as present; until then the portal points this out.

### Pausing and resuming a backup

**Pause** stops a job, for example when the line is needed for something else. The page asks first: the run in progress is stopped and the schedule is suspended. On **Resume**, Kopia continues at the last saved point; data already sent is not sent again, only small parts of the folder that was in progress are examined once more.

While the job is paused the top says clearly *Paused since …*, with the point where it was stopped. After 24 hours the note turns amber, and nasmelder reports the pause as a warning so it is not forgotten. Only administrators may pause and resume; both are written to the change log.

### Last 30 days

Figures for **Yesterday**, **Day before yesterday** and the **last 30 days** (newly added and actually transferred data) and a bar chart per day. A red triangle marks days with a failed run. Move the mouse over a bar, or select the chart with the Tab key and walk through the days with the arrow keys. Below, **Runs** lists every single run with start, duration and result.

The data comes from the history service *ananas-chronik*. If it is missing the page says so and shows only the receiving side below.

## Who backs up where (without the history service)

Without the history service the page shows the two sites, this NAS and the remote site, with one line per direction:

- **green:** this direction works. Below it: when something was last written.
- **amber, dashed:** this direction is missing.

## Incoming backups: receiving for another site

Another site writes its encrypted Kopia backup over SFTP into its own folder on this NAS. For each receiving folder the page shows:

| Field | Meaning |
|---|---|
| Used | Space the backup needs on the drive and the number of files. Measured hourly in the background. |
| Last written | When Kopia last changed something. |
| Last sign-in | When the remote site last signed in with its SSH key, with address. |
| Account | The remote site's account and how many keys are on file. |
| Protecting snapshots | Hourly snapshots of the receiving folder. Even if someone takes over the remote site and deletes everything there, the old versions stay here. |

*Connected, but nothing written* means: the remote site signs in, but its backup does not finish. Check over there.

## 3-2-1, counted honestly

Three copies on two kinds of media, one of them off-site. Snapshots live on the same drive as the data and therefore do not count as a copy.

## Cloud backup (second target)

For the copy off site there is a cloud storage as a second target next to the second NAS. The *Cloud backup* block on this page is only visible to administrators and **switched off** until it is switched on in the configuration (see the admin manual, "Cloud backup").

The assistant has three steps:

1. **Connection:** pick the provider (S3 compatible, Backblaze B2, Wasabi, MinIO, SFTP or an rclone remote), enter bucket and access keys and press *Test connection*. The test tells whether the bucket is reachable and empty, whether a repository already exists there, or what is wrong (key rejected, bucket missing, network). The keys are only handed to a file that only root can read and are never shown again.
2. **What and when:** choose the folders that really matter (documents, photos, app data), not necessarily everything. *Show sizes* shows how much data that is; **the portal does not quote a price**, please check with your provider. Default: weekly on Sunday at 03:00, upload at most 20 Mbit/s so your line stays free.
3. **Check and create:** everything is encrypted on the NAS before it is uploaded; the provider cannot read anything.

!!! warning "The repository password"
    When the repository is created a password is shown **once**. **If it is lost, the data in the cloud is lost.** Copy it into your password manager right away.

The run then appears at the top with the other jobs (progress, history, pause) as job `cloud`; *Back up now* starts it at once. The weekly restore test checks it too, but only restores small files so that no download fees arise.

## Bringing something back

- **From time travel:** single files and folders, the fastest way. See [Time travel](snapshots.md).
- **From the remote site:** if the drive fails, with Kopia from the repository at the remote site. Possible once the first complete run has finished.

## The restore test

A backup is only worth something if you can restore from it. So **every week** the NAS really restores three random files per job from the latest state and compares them with the originals. The NAS reports the result (see [Notifications](meldungen.md)):

- If it works, there is only an info message, at most once a week.
- If it fails, or no successful test exists for 14 days, the NAS reports **critical**, also at night.

You see the test in the notifications. The administrator starts it by hand when needed (`sudo ananas-restore-test`). The test does not fetch files over 64 MB.

## Backing up apps: database dumps

If a database is running during the backup, its state may be half-written. So **before every run** the NAS writes a copy of the database into the app's `.ananas-dump` folder for every catalogue app that needs it, and leaves out caches and thumbnails. What each app gets is shown on its card in the [catalogue](katalog.md) under *Backup*. A failed dump does not stop the backup; the NAS reports it as critical and keeps the older dump. You restore the database by hand: fetch the dump from the backup, stop the app and import it (instructions in the admin manual).

## Backing up configuration

Before the portal changes a settings file (shares, network, sign-in service, gateway), it keeps a copy of the old version. If the service refuses the new version, the portal returns to the old one by itself.

## If something does not work

- **The backup is not running but not paused:** The last run failed or the remote site is unreachable. The notice names the log; the next run continues there.
- **The notice "Restore test failed":** Target unreachable, wrong password or a file differs. The administrator checks the tunnel and the space first (`journalctl -u ananas-restore-test`).
- **The backup is paused and nobody knows why:** Press *Resume*. After 24 hours of pause the NAS sends a warning.
- **It says only *Estimated*, the time left is missing:** In the first minutes of a folder there is no reliable speed yet.

## Configuration backup

Every device backs up all settings (portal, Samba, nginx, WireGuard, compose files without data, VM definitions, package list) encrypted to `/var/backups/ananas-config` every day at 00:50 and keeps the last 8. The passphrase lives only on the device (`/root/ananas-config-backup.pass`) and should also be kept apart from the device. `ananas-config-restore --plan <file>` shows what would be restored.
