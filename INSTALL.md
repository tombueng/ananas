# Installation and risks

AnaNAS is experimental software that manages a whole machine: users, shares, disks, networking, containers and updates. Read this page completely before you install it on a machine that holds data you care about.

> [!CAUTION]
> **Have a backup. Make a backup of your data before you install, and keep a copy on another device.** Nothing replaces it. The sections below make the installation safe, but they cannot protect you from a failing disk, a wrong click or a bug.

> [!WARNING]
> **Experimental software**, tested on two devices only. Read the risks below and try it on a spare machine or VM first.

## What the installation does and does not do

- It installs programs and services (`nasportal`, optional `nasmelder`, `ananas-chronik`) and starts them. **It does not format, partition or delete anything.**
- **Existing disks and data are taken over as they are.** The portal works with the folders and volumes that are already mounted on the machine (by default below `/volume1`; change `accounts.home_base`, `stacks.roots` and the other paths in the configuration if your data lives elsewhere). Existing Linux users and groups, Samba and NFS shares, Docker stacks and VMs are shown and can be managed; they are not recreated.
- Only the **storage assistant** can erase or format a disk. It shows what will happen and asks you to type the device name and serial number first. If you want to keep a disk's data, simply never use that assistant on it.
- Settings you change later (shares, users, network, firewall, updates) write the configuration files of the matching services. For most changes a copy of the file goes to `/var/lib/nasportal-helper/backup`, and every change is recorded in `/var/log/nasportal/audit.log`. Network changes roll back by themselves unless you confirm them from the new address.

## Trying it without risk

Rank your options by how much they can break, and start at the top:

| Step | What you do | Risk to your data and device |
|---|---|---|
| 1. Demo | `make mock` starts the portal with invented data on your computer | none |
| 2. Virtual machine or spare PC | Install Debian 13 and AnaNAS there, use test data | none for your NAS; delete the VM to go back |
| 3. The NAS box with its **original disks removed** | Put a spare disk or USB stick in, install Debian there, try everything; put the original disks back to return | the original disks are not touched. Only works if the box can start Debian without changing its internal flash, which depends on the model. If you have to change the flash, keep a copy of it first and treat the step as step 4 |
| 4. The NAS box with its **original disks** | Debian replaces the firmware on the box | the point of no easy return, see "Going back" |

Only step 4 is hard to undo. Everything before it can be tried and thrown away. If a device needs its boot flash rewritten to start Debian, a way back exists only if you saved the old flash content beforehand, and it is specific to the model.

## Going back

There are two different ways back. Know which one you mean before you start.

**1. Back from AnaNAS to plain Debian: easy.** Removing the portal (table below) leaves the Debian system, your data, shares and users as they are.

**2. Back to the original firmware of a NAS box: not automatic, and not always possible.** AnaNAS runs on a Debian system that is already installed. It cannot restore the firmware that was on the box before. How to get that back depends on the device (usually: reinstall the manufacturer's firmware with its own tools), and that reinstall may erase the data disks. This repository has no generic guide for installing Debian on a particular box or for returning to the original firmware, so do not rely on a quick way back. Keep the original firmware's configuration export, a full backup of your data, and a note of how the box is flashed or booted before you replace anything.

| What | How |
|---|---|
| Stop using the portal | `sudo apt remove nasportal` removes the programs and keeps `/etc/nasportal`, your data, shares and users |
| Remove it completely | `sudo apt purge nasportal` also removes the portal's configuration |
| Undo a single change | copy the file back from `/var/lib/nasportal-helper/backup` (the audit log names the action and the time) |
| Network change went wrong | wait: it is reverted automatically after a short time; by hand: `sudo nasportal net-rollback <id>` |
| Everything created through the portal | shares, users, containers and files stay on the machine and keep working with the system tools; remove them yourself if you want them gone |

## Risks that remain

- **A root helper runs on your machine.** The web process is unprivileged; a separate helper does the allowed operations with root rights from a fixed list. A bug there is a bug with root rights.
- **The portal changes the system** when you tell it to: Samba, NFS, nginx, nftables, systemd, WireGuard, SSH, network, users, packages, reboots. Not every change can be undone automatically.
- **The storage assistant can destroy the data of the disk you point it at.** Read the plan and the device name before you confirm.
- **Exposure.** The portal listens on port 5001 with a self-signed certificate at first. Do not forward it to the internet. For access from outside use a VPN or the built-in gateway with access rules and two-factor sign-in.
- **Backups are your responsibility.** The software can create encrypted backups, but test a restore (there is a restore test) and keep a second copy somewhere else.
- **Tested on two devices only** (DS218+, DS213j). Other hardware may behave differently; see [HARDWARE.md](HARDWARE.md).
- **No warranty** (see the license).

Recommended path: try the demo (`make mock`), install on a spare machine or a virtual machine, then on the machine with your data, after the backup.

## Requirements

- Debian 13 (or a derivative) with systemd, on `amd64`, `arm64` or `armhf`.
- Root access (`sudo`). At least 512 MB RAM (the portal itself needs about 15 MB); Docker and libvirt are needed only for the container and VM pages. Btrfs gives you snapshots and quotas, but is optional.
- A Linux account in the `sudo` or `administrators` group to sign in with.

## Try the demo (no installation)

```bash
git clone https://github.com/tombueng/ananas.git
cd ananas/portal
make mock
```

Open `https://localhost:5001` and sign in with `admin` / `admin`. The demo uses invented data and does not touch the machine it runs on. Building needs Go 1.25 or newer and Node.js with npm.

## Install from packages

Build the packages (or take them from a release):

```bash
cd portal && make debs        # nasportal
cd ../melder && make debs     # nasmelder (alerts), optional
cd ../chronik && make debs    # ananas-chronik (history), optional
```

Install on the target machine:

```bash
sudo apt install ./nasportal_<version>_<arch>.deb
sudo systemctl status nasportal nasportal-helper
```

Open `https://<machine>:5001`, accept the self-signed certificate and sign in. The first start offers a setup wizard.

## After installing

1. Set up a backup plan (Backup page) and run a restore test before you rely on anything.
2. Check *Settings → Updates*: enable automatic security updates if you want them.
3. Review the listening ports and the firewall page. Keep the portal reachable from the home network only.
4. Set the configuration (`/etc/nasportal/config.toml`) for your layout. Several defaults assume the data volume is mounted at `/volume1`; see the [configuration reference](portal/docs/reference/config.md).

## Uninstall

```bash
sudo apt remove nasportal        # keeps /etc/nasportal and your data
sudo apt purge nasportal         # also removes the configuration of the portal
```

See "Going back" above for what stays on the machine.

## More

[Installation on other hardware](portal/docs/admin/installation.md) · [Admin manual](portal/docs/admin/index.md) · [Troubleshooting](portal/docs/admin/troubleshooting.md)
