# AnaNAS

**A web desktop and toolset that turns a Debian machine into a complete home NAS.** Files, shares, snapshots, storage, containers, VMs, a catalog of 104 one-click apps, single sign-on, backup between two sites, monitoring and more, in one fast interface that runs happily on a 2-core Celeron.

> [!CAUTION]
> **Have a backup. Make a backup of your data before you install or change anything, and keep a copy on another device.**
> AnaNAS manages users, shares, disks and the network of a whole machine. Installing AnaNAS on a Debian system that already runs formats nothing and deletes nothing: existing disks and data stay as they are and are taken over as they are. Installing Debian itself on a NAS box is a different step and may erase its disks. Still, mistakes and bugs happen, and a backup you have never restored is not a backup. Details, and what "going back" does and does not mean: [INSTALL.md](INSTALL.md#going-back).

> **It replaces the vendor firmware, it does not run on top of it.** AnaNAS is the web interface of a plain Debian 13 system that runs directly on the machine. On a ready-made NAS box the original firmware is no longer in use; on a mini PC, a Raspberry Pi or any other Debian machine there never was one. Nothing of the old firmware is needed at runtime, and going back to it is not a one-click step: removing AnaNAS is easy, restoring the original firmware is device-specific and may erase disks. AnaNAS expects a working Debian installation. Getting Debian onto a particular NAS box is hardware-specific and there is no generic guide yet; [INSTALL.md](INSTALL.md) covers installing AnaNAS on an existing Debian system, and [HARDWARE.md](HARDWARE.md) explains how to contribute device reports.

> [!WARNING]
> **Experimental software.** AnaNAS is young and has been tested only on two devices (DS218+ and DS213j), both owned by the author. It has no track record, no security audit and no long-term support promise. Expect bugs, missing pieces and changes that break things between versions.
> Use it for a home or hobby setup you can rebuild, not as the only place your data lives. Do not use it where data loss or downtime would be costly, and do not expose it to the internet without understanding the risks in [INSTALL.md](INSTALL.md). Your feedback and bug reports are what turns it into something dependable.

<p align="center">
  <img src="portal/docs/bilder/en/dark/dashboard.webp" alt="Desktop with widgets" width="900">
</p>

## What you get

| | |
|---|---|
| **Desktop in the browser** | Windows, taskbar, launcher, widgets, search, notifications and keyboard control; 20 themes, light and dark; German and English; installable as an app; one page at a time on phones |
| **Files** | File manager that works with the signed-in user's own Linux rights: upload, move, preview, share links, trash, SFTP access |
| **Shares** | SMB, NFS and Time Machine shares; Windows, macOS and Linux clients work without changes |
| **Time travel** | Btrfs snapshots with schedule, retention and a timeline; restore single files or whole folders |
| **Storage** | Disks, SMART health, usage, quotas, an assistant for adding a second disk and for RAID1 |
| **Containers and VMs** | Docker stacks and libvirt VMs: start, stop, logs, resources, snapshots |
| **App catalog** | 104 ready-made apps (photos, documents, home automation, media, notes, passwords, downloads and more), installed with one click, with folders, ports and sign-in set up for you; [the full list with links to the makers](APPS.md) |
| **Single sign-on** | One account for all apps (OpenID Connect), passkeys, two-factor codes, trusted devices, access rules per app and per network |
| **Gateway** | Publish apps and VMs under their own addresses with certificates, limits and access control in front |
| **Backup** | Encrypted, deduplicated backup between two sites over WireGuard, restore tests, computer backup, cloud backup |
| **Monitoring** | Health summary with suggested fixes, alerts by mail, ntfy and other channels, history of backups, updates and load up to a year |
| **Hardware** | Temperatures, fan, LEDs and buttons on supported devices; power schedules, UPS, Wake-on-LAN |
| **Multi-tenant and hosting** | Separate spaces for several households or customers; small web hosting with databases and SFTP |

All of it is explained page by page in the [user manual](portal/docs/benutzerhandbuch/index.md) and the [admin manual](portal/docs/admin/index.md); the complete illustrated list is in [portal/docs/features.md](portal/docs/features.md).

## Screenshots

All screenshots come from the built-in demo mode with invented data.

| | | |
|---|---|---|
| ![Files](portal/docs/bilder/en/dark/files.webp) | ![Shares](portal/docs/bilder/en/dark/shares.webp) | ![Snapshots](portal/docs/bilder/en/dark/snapshots.webp) |
| ![Storage](portal/docs/bilder/en/dark/storage.webp) | ![Containers](portal/docs/bilder/en/dark/containers.webp) | ![App catalog](portal/docs/bilder/en/dark/catalog.webp) |
| ![Backup](portal/docs/bilder/en/dark/backup.webp) | ![Single sign-on](portal/docs/bilder/en/dark/sign-in-service.webp) | ![Gateway](portal/docs/bilder/en/dark/gateway.webp) |
| ![Virtual machines](portal/docs/bilder/en/dark/vms.webp) | ![Cloud sync](portal/docs/bilder/en/dark/cloud-sync.webp) | ![Memory](portal/docs/bilder/en/dark/memory.webp) |

Light theme: ![Dashboard, light](portal/docs/bilder/en/light/dashboard.webp)

## Supported apps

104 ready-made apps, each made by an independent project: photos (PhotoPrism), documents (Paperless-ngx), files (Nextcloud, File Browser), passwords (Vaultwarden), media (Jellyfin, Plex, Navidrome), home helpers (Mealie, Grocy), media, notes, passwords, downloads, game servers and more. **[The complete list with links to the makers: APPS.md](APPS.md).**

## The programs

| Program | What it does |
|---|---|
| [nasportal](portal/README.md) | The web desktop (Go backend, Svelte frontend below 300 KB, about 15 MB RAM). An unprivileged web process plus a root helper with a fixed list of allowed operations |
| [nasmelder (Pulse)](melder/README.md) | Checks the system and sends alerts only when something is wrong |
| [ananas-chronik](chronik/README.md) | Keeps the history of backups, updates and load |
| [ananas-appupdate](appupdate/README.md) | Finds and applies updates of Docker apps |

## Install

Short version for Debian 13 (**read the risks and make a backup first**: [INSTALL.md](INSTALL.md)):

```bash
sudo apt install ./nasportal_<version>_<arch>.deb
```

The installation does not touch disks or data and can be undone with `sudo apt remove nasportal`.

Then open `https://<your-nas>:5001` and sign in with a Linux account from the `sudo` group. Try it first without touching a system: `cd portal && make mock` starts the demo mode with invented data (sign in with `admin` / `admin`).

## Try it safely, and the way back

| Step | What you do | Risk |
|---|---|---|
| 1. Demo | `cd portal && make mock` (invented data) | none |
| 2. Virtual machine or spare PC | Debian 13 + AnaNAS with test data | none for your NAS |
| 3. NAS box with its **original disks removed** | install Debian on a spare disk or USB stick; put the original disks back to return | original disks untouched, but only possible if the box starts Debian without changing its internal flash |
| 4. NAS box with its **original disks** | Debian replaces the firmware | **hard to undo** |

- **Removing AnaNAS from Debian is easy:** `sudo apt remove nasportal` keeps your data, shares and users.
- **Going back to the original firmware is not a one-click step.** It is device-specific, needs a copy of the old boot flash made *before* you change anything, and the reinstall may erase the data disks. This repository has no generic guide for it.

Details: [Trying it without risk](INSTALL.md#trying-it-without-risk) and [Going back](INSTALL.md#going-back).

## Other hardware

AnaNAS is plain Debian plus systemd. It should run on any x86-64 PC or mini server, on a Raspberry Pi 3, 4 or 5 (64-bit), and on other ARM boards and NAS devices, probably with some adjustments (paths, disk layout, device-specific functions). Only the two devices above are tested. Older NAS models with PowerPC or ARMv5 processors cannot run it at all; the table "[Which older devices could work](HARDWARE.md#which-older-devices-could-work)" lists model by model what should work, what is unclear and what is ruled out.

The functions that depend on the device are LEDs, fans, temperature sensors, buttons and how disks are wired and named. **If you run AnaNAS on another device, please send in its data** so that these functions can be supported: run `tools/hardware-report.sh` and attach the output to a "Hardware report" issue. See [HARDWARE.md](HARDWARE.md).

## Contributing

Testers, translators, documentation writers and developers are welcome. Start with [CONTRIBUTING.md](CONTRIBUTING.md). Security issues: [SECURITY.md](SECURITY.md).

## License

Copyright (C) 2026 tombueng and the AnaNAS contributors. Released under the GNU General Public License, version 3 or later; see [LICENSE](LICENSE) and [NOTICE](NOTICE). Licenses of bundled third-party software are listed in each program's `THIRD_PARTY.md`.

This software comes without any warranty. You are responsible for your data and your backups.
