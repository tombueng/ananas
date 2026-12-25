# Time travel

![Time travel](../bilder/en/dark/snapshots.webp)

Snapshots are read-only states of your shares at a certain point in time. The program **btrbk** creates them every hour and removes old ones according to a fixed plan. A new snapshot takes almost no space; it only grows as files change.

## What is kept

The compartments at the top show the retention as slots: months on the left, then weeks, days and the last 24 hours on the right. Each green slot is an existing version, hollow slots are still filling up. You see at a glance how far back you can travel.

## How to bring a file back

1. Press **Browse** at the share (or pick an older version in the list).
2. Go to the folder, select the file or folder and press **Restore**.
3. The copy then lies next to the original. The jobs tray shows the progress.

## What the page shows

- **Number** of all snapshots and of the shares that are covered.
- **Retention**, e.g. *24 hourly, 14 daily, 8 weekly, 6 monthly*: every hour is kept for the last 24 hours, then one state per day for 14 days, one per week for 8 weeks and one per month for 6 months.
- **Schedule:** when btrbk last ran and when the next run is due (`btrbk.timer`).
- Per share the **newest** and **oldest** snapshot and a **timeline**. The timeline is compressed: the last day gets as much room as the half year behind it, so you can see snapshots thin out with age.
- **Show all** expands the complete list with date and directory name.

## Warning “outdated”

If a share's newest snapshot is older than 3 hours, the page marks it as *outdated* and the overview shows a notice. btrbk normally runs every hour – so something is wrong:

```
systemctl status btrbk.timer btrbk.service
journalctl -u btrbk.service -n 50
```

btrbk's log is also on the [Logs](protokolle.md) page under `btrbk.timer`.

## Browsing and restoring

**Browse** (at the newest snapshot of a share or via the folder icon in the list) opens the snapshot like a file manager. **Restore** brings back a file or a whole folder:

- The copy is placed **next to** the original, as `name (wiederhergestellt 2025-01-15 1030).pdf`. Nothing is ever overwritten.
- If the original folder no longer exists, the copy goes to the top level of the share.
- Copying uses btrfs reflinks: it is fast and initially needs no extra space. Large folders run in the background with live progress.

## Snapshot now

- **Snapshot now** at a share immediately creates a read-only snapshot with a btrbk name (e.g. `share.20250115T1030`). btrbk removes it later according to its retention.
- **Snapshot all now** runs `btrbk run` for all shares, as the timer does every hour.

## More ways to get files back

- **Windows:** right-click the folder in the share → *Properties* → *Previous versions*. This works for shares with the label *Previous versions* (see [Shares](freigaben.md)).
- **On the NAS:** snapshots are normal read-only folders below `/volume1/.snapshots/<share>.<date>`. Copy back from there, e.g. `cp -a /volume1/.snapshots/share.20250115T0400/Folder /volume1/share/`.

!!! warning "Not a backup"
    Snapshots live on the same SSD as the data. If the SSD fails, the snapshots are gone too. A backup to another device (Kopia, another site) is still needed.
