# Storage

![Storage](../bilder/en/dark/storage.webp)

This page shows the drives with their SMART values and all mounted file systems.

## Drives

Each drive shows bay, device name (`/dev/sda`), model and type (SSD or hard disk).

| Value | Meaning |
|---|---|
| SMART OK | The drive's self-diagnosis reports no errors. |
| SMART failed | The drive expects to fail. Back up and replace it now. |
| Sleeping – not woken up | The hard disk sleeps. The portal does not wake it just for a status page. |
| Power-on hours | Total running time of the drive. |
| Bad sectors | Reallocated, pending and uncorrectable sectors together. Should be 0. If it grows, replace the drive. |
| Wear | SSDs only: used share of the write endurance the vendor guarantees. The portal warns from 80 %. |

SMART values are re-read at most every 10 minutes.

### Self test

**Short test** (about 2 minutes) and **Long test** (several hours, reads every sector) start the drive's built-in self test. The drive stays usable. Progress and the result of the last test are shown under *Self test*. Sleeping hard disks are not woken for this.

## File systems

For each file system: mount point, type, device and usage. The bar turns yellow from 85 % and red from 95 %.

For **Btrfs** the page also shows how often data and metadata are stored (×1 = single, ×2 = duplicated) and how much space is not yet allocated.

### Check (scrub)

**Start check** makes btrfs read all data and compare it with its checksums. Creeping read errors show up before you need the data. The check keeps running in the kernel even if you close the page; progress refreshes every few seconds. Recommendation: once a month. *no errors found* is the result you want.

### Trim SSD

**Trim SSD** (`fstrim`) tells the SSD which blocks are free. This happens weekly anyway (see [Tasks](aufgaben.md)).

!!! note "Display only"
    For now, set up drives, RAID and encryption on the console. Samba shares are on the [Shares](freigaben.md) page, older states on the [Snapshots](snapshots.md) page.

## Quotas per share

A quota limits how much space a share may use. It is off by default and works only for shares that are a Btrfs subvolume of their own. The table **Quotas per share** is below the file systems.

1. Choose **Turn on quotas …** (once per file system). Btrfs then counts usage per share and rereads the whole file system to do so. On large volumes this loads the drives for minutes to hours. While the *rescan* runs the figures are incomplete.
2. For a share choose **Set limit …** and enter the size, for example `500 GB` or `1.5 TB` (at least 1 GB). Optionally **Warn at (%)** (default 90).
3. The table shows **Used**, **Limit**, **Share of limit** and the state *fine*, *nearly full* or *full*. **Change limit …** and **Remove limit** are there too.

When the limit is reached, writes fail with "Disk quota exceeded". A limit below the current usage makes the folder full at once; the portal warns about this.

Quotas **per user** do not exist: Btrfs counts per share, not per file owner. Only a home folder that is a subvolume of its own gets a limit.

## If something does not work

- **"Not on Btrfs":** Quotas exist on Btrfs only (not on the DS213j).
- **"Share is not a subvolume":** A plain folder cannot be limited. The portal never converts one itself because data would be copied.
- **The figures are missing:** The rescan is still running, or quotas are not turned on yet.
- **The limit cannot be set:** The input must be a number with GB or TB.
