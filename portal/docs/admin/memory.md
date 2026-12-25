# Memory (swap, zram, kernel values)

![Memory (swap, zram, kernel values)](../bilder/de/dark/memory.webp)

The page **Settings > Memory** shows how the RAM is used and lets an administrator change swap and a short list of kernel memory settings: the **zram** device (size, algorithm), one **swap file** (create, resize, remove), selected `vm.*` values and the **I/O scheduler** of the disks. It also lists the processes that have the most pages in swap, with the container or service they belong to.

!!! warning "Default: off"
    Without `enabled = true` in the `[memory]` table of `/etc/nasportal/config.toml` the page only explains how to switch it on. The root helper reads nothing and refuses every plan, apply and undo, regardless of what the web process asks for. The page is for administrators only; tenant scopes (also a system administrator acting inside a tenant) get 403 on every `/api/memory` route, because the routes are not on the tenant allow-list.

```toml
[memory]
enabled = true
```

Restart `nasportal` and `nasportal-helper` after changing the file.

## How a change works

1. **Edit** the values on the page. Nothing happens yet.
2. **Check change** sends the request to `POST /api/memory/plan`. The helper reads the current state again and answers with the steps, warnings and refusals (blockers). Nothing is changed.
3. **Apply** asks for a confirmation. The helper only accepts the change when the confirmation equals the *title* of a fresh plan (for example `zram 2048 MiB zstd; vm.swappiness=100`), so a stale or invented request is refused. The change then runs as a job with a live log and is written to the audit log with the acting user.
4. **Undo last change** puts back the state before the last change: the values, the files and the swap file size. Only one level is kept.

## What can be changed

### zram

zram is configured through `systemd-zram-generator` (`/etc/systemd/zram-generator.conf`, section `[zram0]`). The page changes `zram-size` and `compression-algorithm` and keeps all other keys and sections. The first version of the file is kept as `zram-generator.conf.vor-ananas`.

| Rule | Value |
|---|---|
| Size | 64 MiB up to the smaller of RAM and 8 GiB; `off` removes the `[zram0]` section |
| Algorithm | only those offered by `/sys/block/zram0/comp_algorithm`; when the device does not exist the list is a guess and the plan says so |
| Safety | the device is emptied (`swapoff /dev/zram0`), so the data in it must fit into RAM: refused unless `MemAvailable` is at least the stored (uncompressed) data plus 256 MiB |
| Sequence | write file, `swapoff`, `systemctl daemon-reload`, restart `systemd-zram-setup@zram0.service`, start `dev-zram0.swap` |

The API also accepts a size in percent of the RAM (`mode: "percent"`), written as `min(ram * P / 100, 8192)`.

### Swap file

| Rule | Value |
|---|---|
| Path | btrfs: `/swap/swapfile` in its own subvolume `/swap` (created if missing), made with `btrfs filesystem mkswapfile`; ext4 and xfs: `/swapfile` (`fallocate`, mode 0600, `mkswap`) |
| Size | 256 MiB up to 16 GiB; `0` removes the file |
| Free space | after creating the file at least the smaller of 10 % of the file system and 5 GiB must stay free. A resize creates the new file next to the old one first, so both must fit for a moment |
| Safety | when the old file is in use, its content moves to RAM or to other swap (zram does not count) on `swapoff`: refused unless the used part plus 256 MiB fits into `MemAvailable` plus the free part of the other swap areas. Checked again right before the switch |
| Priority | 10 (below zram at 100) |
| fstab | only the own line `/swap/swapfile none swap sw,pri=10 0 0 # nasportal-memory` is added, replaced or removed (an unmarked line for the same file is taken over). The first version of `/etc/fstab` is kept as `fstab.vor-ananas`; every write is atomic |

The job creates the new file first and only switches (swapoff of the old one, rename, swapon) when that worked. If the job is stopped or fails before the switch, the old file stays in use and the new file is removed. Jobs cannot be cancelled by hand at the moment; they take seconds.

### Kernel values

An allow-list with limits; nothing else can be written. The standard is what the kernel uses unless the value was changed by the portal: the value that was in place before the first change is remembered and "Set to standard" returns to it. For `vm.swappiness` set by the older swap script the standard is 60.

| Key | Limits | Standard | Note |
|---|---|---|---|
| `vm.swappiness` | 0 to 200 | 60 | 0 avoids swap until RAM is almost full (warning) |
| `vm.vfs_cache_pressure` | 1 to 1000 | 100 | |
| `vm.dirty_ratio` | 1 to 60 | 20 | above 40 a warning about data loss at a power cut |
| `vm.dirty_background_ratio` | 1 up to `vm.dirty_ratio` | 10 | checked against the value after the change |
| `vm.page-cluster` | 0 to 6 | 3 | |
| `vm.min_free_kbytes` | 128 KiB up to 5 % of RAM | `sqrt(RAM KiB * 16)`, 128 KiB to 256 MiB | above 2.5 % of RAM a warning |
| `vm.overcommit_memory` | 0, 1, 2 | 0 | 2 warns clearly: programs, containers and VMs may fail to start |

Persistence: `/etc/sysctl.d/91-ananas-memory.conf` (sorts after the older `90-ananas-swap.conf`, so it wins). When `vm.swappiness` is set or reset, its line in `90-ananas-swap.conf` is removed so the value is not defined twice; everything else in that file stays. "Set to standard" removes the line and sets the standard at run time. If a file becomes empty, it is removed.

### I/O scheduler

Only whole disks named `sd*`, `nvme*n*` or `vd*` (never `zram`, `loop`, `dm`), and only schedulers listed in `/sys/block/<disk>/queue/scheduler`. The value is written at run time and kept for the next start in `/etc/udev/rules.d/60-ananas-ioscheduler.rules`. "Set to standard" removes the rule and restores the scheduler that was active before the first change; when it is not known (a rule that was not written by the portal), the scheduler stays until the next start and the plan says so.

## Undo

Before the first step of a change the helper stores the previous state in its state folder (`<helper.state_dir>/memory/last.json`, mode 0600): the content of every file the change touches (or that it did not exist), the run-time values of the kernel settings and schedulers, whether zram was active and the size of the swap file. `memory.revert` restores files first, then run-time values, then zram and the swap file; the same safety checks apply (zram data must fit into RAM, used swap must fit). A successful undo removes the stored state; a second undo is not possible. A change that failed half way can be undone as well.

## Privileges and sandbox

The helper runs with read-only `/proc/sys` and `/sys` (`ProtectKernelTunables`). The programs that write there (`sysctl -w`, `tee` into `/sys/block/*/queue/scheduler`, `swapon`, `swapoff`) therefore run in a transient unit started with `systemd-run --wait --pipe`, like the energy page does. No argument is ever passed to a shell; keys, devices and algorithm names are validated against the allow-list and a strict name pattern before they reach a program. No Python or curl is needed on the device; the DS213j runs the same armhf build.

## Helper operations and API

| Operation | Route | Audited |
|---|---|---|
| `memory.status` | `GET /api/memory` | no |
| `memory.plan` | `POST /api/memory/plan` | no |
| `memory.apply` (job) | `POST /api/memory/apply` | yes |
| `memory.revert` (job) | `POST /api/memory/revert` | yes |

See the [API reference](../reference/api.md) for the bodies. `capabilities.memory` in `/api/meta` is `true` only when `[memory] enabled` is set.

## Limits

- The standard of `vm.min_free_kbytes` is the kernel formula; the exact boot value may differ by a few KiB on devices with unusual memory layouts.
- Jobs cannot be cancelled by hand (they can be stopped by a restart of the helper before the switch of a swap file).
- ZFS, tmpfs and other file systems cannot hold the swap file; the page then says so.
