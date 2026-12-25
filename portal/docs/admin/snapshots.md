# Time travel: what changed between the backup points

The page **Files > Time travel** lists, for every share, the snapshots that btrbk keeps (newest first). Each row says in plain words what changed since the snapshot before it, for example `+120 new, 85 changed, 10 deleted (-100 GB)`, or `No changes (only time stamps or permissions of 197 items)`. A click opens the details directly below the row: which folders were affected (**Where?**), a flat list of the files (**What?**) and, per file, a button to get it back. The folder view of the old tree (the former page) is still there as a second way: **View in folder**.

The summary is read-only. It never changes a share or a snapshot. It is on by default and has no switch of its own; it needs `[snapshots] dir` like the rest of the page.

## How it is calculated

For two neighbouring snapshots the helper runs

```
btrfs send --no-data -q -p <older> <newer> | btrfs receive --dump
```

This reads only metadata. It takes about 0.1 s whether the share holds 1 MB or 100 GB. The output is a list of operations (`mkfile`, `rename`, `unlink`, `update_extent`, `utimes`, `chmod`, `set_xattr`, ...), which `internal/snapdiff` classifies:

| Kind | Meaning |
|---|---|
| new | a file, link or folder that did not exist before |
| changed | the content changed (`update_extent`, `truncate`, `clone`, `write`), also when an editor saved by writing a new file over the old one; moved and changed counts as changed |
| deleted | the entry is gone; for a deleted folder the files in it are counted from the older snapshot |
| moved or renamed | a folder moved with 10 000 files is **one** rename |
| only time stamp / permissions | only `utimes`, `chmod`, `chown`, extended attributes or ACLs: **not a change**. These are counted once ("197 items, hidden") and can be shown on request |

Details that decide the numbers:

* btrfs send builds new files under temporary names (`o1234-5678-0`) and renames them. The temporary names are resolved, so a new file is one new file. Swaps through a temporary name and hard-link moves (`link` plus `unlink`, as PostgreSQL does with its WAL files) are recognised as moves.
* Content operations on a file whose size **and** modification time (to the nanosecond) are the same in both snapshots count as "only metadata". btrfs reports extents that were rewritten by defragmentation or deduplication, without any change of content. A program that overwrites a file with the same size and sets the time stamp back is therefore not seen (limit, see below).
* The folders in the list of a pair: a new, deleted or moved folder is one item with its number of files and its size; the files inside are listed as well.
* Sizes and dates are read with `lstat` from both snapshots (read-only, no symbolic link is followed). File names are shown unchanged, cut at 1024 characters; names that are not valid UTF-8 are shown with replacement characters and cannot be restored from the list (`bad_name`): use the folder view.

### Result per pair

`from`, `to`, `counts` (`created`, `modified`, `deleted`, `renamed`, `metadata_only`, plus `dirs_created`, `dirs_deleted`), `bytes` (`added` = new data plus growth, `removed` = deleted data plus shrinkage, `delta`), `top` (up to 8 folders by the data that came or went, found at the main folders and refined by up to two levels where one folder holds 60 % of the changes; `.` is the top level of the share), `flags`, `items` (at most 2000, deleted first, then the biggest) with `truncated` for the rest, and `meta` (at most 500 ignored entries) with `meta_truncated`.

### Plausibility hints (`flags`)

| Code | Condition | Text on the page |
|---|---|---|
| `mass_delete` | at least 500 files, or at least 10 GiB, or at least 10 % of the files of the older snapshot (and at least 10) deleted | Many files deleted - please check |
| `mass_change` | at least 1000 files changed in content and at least 20 % of the files. Counting the files of a share stops at 200 000; above that the percentage cannot be measured and 100 000 changed files raise the flag | Very many files changed - please check |
| `big_growth` | at least 20 GiB of new files | Very much new data |
| `many_renames_same_ext` | at least 20 files got the same new extension and that is at least 80 % of the renamed files | Many files renamed alike - please check |
| `nothing` | no real change | "No changes" |
| `partial` | the stream was cut (see limits); numbers are minimums | Evaluation incomplete |

A row with a hint is highlighted (colour, warning icon and words, never colour alone). The hints are an aid for a quick look, not a virus scanner: legitimate work (a big copy, a conversion) raises them too.

## Cache and background work

Snapshots are read-only, so the result for a pair never changes. It is stored below `<helper.state_dir>/snapdiff/` (`/var/lib/nasportal-helper/snapdiff`, root only, 0700):

* `<from>__<to>.json`: the summary (small, read often).
* `<from>__<to>.items.json`: the lists (read when a row is opened). This is a deviation from "one file per pair": the summary is polled by the page and must stay cheap. The list file is written first, so a summary file always has its list.

Files are written atomically (temporary file, rename), 0600, and carry a format version; a result of another version is computed again. Files of snapshots that btrbk has deleted are removed (checked at most every 10 minutes together with leftovers of interrupted writes).

The first call for a share starts a **worker inside the helper** (not an entry of the job list): newest pair first, then backwards; at most one `btrfs` process at a time, with `nice -n 19` and `ionice -c 3` when available; 120 s per pair; at most 30 minutes per run. The page shows `computed of total` and polls every 3 s while work is running. After a restart nothing is lost: finished pairs are on disk and the next call goes on. A pair that failed (timeout, `btrfs` error) is shown as failed and is not tried again for an hour; the button **Evaluate again** (`POST /api/snapshots/changes/compute`) tries at once, but not more often than every 30 seconds per share (a burst of clicks does not keep the disk busy; there is only one worker, so at most one `btrfs` process runs however often it is called). The call changes nothing on the shares and is therefore not written to the audit log. No new snapshot is ever created for the calculation.

## Getting files back

* **deleted**: Restore copies the file or folder from the earlier snapshot back to its original folder (or the share root when the folder is gone) as `name (wiederhergestellt <date> <time>).ext`.
* **changed**: Get previous version puts the version of the earlier snapshot next to the current file in the same way. The current file stays as it is.
* **moved**: Get old version restores the old path of the earlier snapshot.
* Nothing is overwritten, the existing restore is used unchanged (`POST /api/snapshots/restore`).

## Empty folders in the folder view

The folder view tells why a folder looks empty: "This folder was empty at this point in time", or "separate sub-volume" when btrfs shows a nested subvolume as an empty folder (inode number 2; its content is not part of the snapshot). Read errors (no permission, I/O error) are shown as errors with the message, never as an empty list; entries that disappeared while listing are counted and reported as a warning.

## Limits

* Only "since the previous snapshot". The comparison of the newest snapshot with the **live** share is not offered: btrfs cannot send a live subvolume without a new snapshot, and `btrfs subvolume find-new` knows neither deletions nor renames. The newest snapshot is at most an hour old.
* At most 3 000 000 stream operations and 300 000 remembered paths per pair, 300 000 `lstat` calls or walked entries, 200 000 entries per folder walk. Beyond that the result is marked `partial` (numbers are minimums) or `sizes_partial` (sizes are minimums). The limits keep the helper below its 512 MiB memory limit.
* No content preview or diff of a file, no search across all snapshots, only administrators (tenant scopes get 403).
* Content that was rewritten with the same size and time stamp is not seen as a change.
