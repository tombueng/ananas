# Shares

![Shares](../bilder/en/dark/shares.webp)

This page shows the Samba shares of the NAS – the folders Windows, macOS and Linux see on the network –, who is connected right now, and lets you create, change and remove shares.

## Setting up management (once)

As long as all shares are in a single `smb.conf`, the portal can only show them. **Set up management** splits the file once:

- `[global]` stays in `/etc/samba/smb.conf`, which gets `include = /etc/samba/freigaben.conf` at the end,
- every share goes to its own file below `/etc/samba/freigaben.d/`,
- `freigaben.conf` holds one `include` line per share.

`smb.conf` is backed up first (`/var/lib/nasportal/backup/…`). `testparm -s` must report **exactly the same** configuration before and after – otherwise the portal restores the old state and changes nothing. Clients notice nothing.

## The list

Each share is one row with **State** (light and word, for example *ready*, *1 connected*, *disabled*), **Access** (who may enter) and **Protection** (labels *Snapshots* and *Recycle bin*). A crossed-out eye marks hidden shares. Above the list you filter by name or choose *All*, *Visible*, *Hidden*. Below the list you see who is connected, encrypted or only signed.

Shares labelled *by hand* are not part of the settings managed by the portal and can only be viewed here.

## Adding a share

To add a share:

1. Press **Create share** (or `Ctrl` + `K` and *Create share*).
2. Enter a name: letters, digits, dot, dash and underscore.
3. Under *Protection* switch on **Previous versions** (hourly snapshots) and **Recycle bin**; under *Visibility* decide whether it appears in the network neighbourhood.
4. Under *Who may open the share?* add people or groups; empty means all signed-in users.
5. Press **Create share**.

What happens in the background:

**Add share** asks for name, description and the properties below. The portal creates `/volume1/<name>` as a btrfs subvolume (own snapshots possible), sets the permissions, writes the configuration file, checks it with `testparm` and reloads Samba. Existing connections stay.

## Editing a share

A click on the row or **Edit** opens the drawer on the right with three tabs:

- **Settings:** description, visible, read only, recycle bin, previous versions and *Who may open the share?* (`valid users`). Other settings in the file stay unchanged.
- **Permissions:** file permissions per user or group – *Read/write*, *Read* or *No access*. They apply to the share folder and are inherited by new files. *Apply to all existing files and folders below* transfers them to the whole content in the background (this takes a few minutes with many files; progress is shown live).
- **Remove:** takes the share out of Samba – **the data stays**. Only then can the data be removed with **Delete data permanently**; you have to type the name. Only btrfs subvolumes directly below `/volume1` that no share uses any more are deleted.

Every change is backed up and checked with `testparm` first. If Samba rejects the new configuration, the old one stays active. All actions are listed in the [change log](protokolle.md).

!!! note "home and homes"
    The shares *home* and *homes* belong to the user accounts and cannot be removed. The content of *home* (per user `/volume1/homes/<name>`) is created by the [Users](benutzer.md) page.

!!! tip "Two layers"
    *Who may open the share?* is decided by Samba when connecting. The *permissions* are the file permissions below. In most cases it is enough to maintain the permissions and leave *Who may …* empty.

## Connected

The table lists every open share with user, computer (IP address), protocol and since when it is connected. A user with several shares open appears several times.

| Shown | Meaning |
|---|---|
| encrypted | Data travels encrypted (SMB3 encryption). |
| signed | Data is protected against tampering but readable. |
| not encrypted | Neither encrypted nor signed – acceptable only on your own home network. |
| Protocol | `SMB3_11` is current. `SMB2_…` points to an old device. |

The list comes from `smbstatus`. If Samba is not running, it says *Connections not available*.

## Labels

| Label | Meaning |
|---|---|
| read only | The share is write-protected. File permissions in the folder apply on top. |
| hidden (crossed-out eye) | Not shown in the network neighbourhood. Reachable as `\\nas1\Name`. |
| guest access | Reachable without signing in. Usually unwanted at home. |
| Recycle bin | Deleted files go to the folder `#recycle` instead of vanishing. |
| Snapshots | Windows shows older versions from [time travel](snapshots.md) under *Properties → Previous versions*. |
| disabled | The share is configured but switched off. |

**Access** names who may open the share: single users, groups or *all signed-in users* if nothing is restricted.

If the portal helper does not respond, shares can only be viewed; a notice at the top says so.

## Turning on Time Machine and NFS

Both switches are on the **Settings** tab of the share and are off by default. While they are off, the share stays unchanged. They apply only to shares managed by the portal.

**Time Machine (for Macs):**

1. Open the share and turn on **Offer as Time Machine target**.
2. Optionally enter a **maximum size** (for example `500 GB` or `2 TB`) so the backup does not take all the space. Empty means unlimited.
3. Look at the **preview of the configuration** and save.
4. On the Mac choose the target in the Time Machine settings. If the Mac does not find it (Avahi must be running on the NAS), choose *Connect to Server* and `smb://nas1/<share>`.

**NFS (for Linux and other Unix machines):**

1. Turn on **Share via NFS (NFSv4 only)**.
2. Under **Allowed networks** enter one network per line, for example `192.168.1.0/24`. No `*`, no host names.
3. **Read only** stays on as long as the machine does not need to write. For write access turn it off and confirm explicitly.
4. Save. If the package `nfs-kernel-server` is missing on the NAS, the portal says so and writes nothing.

The portal checks everything before saving. If NFS or Samba refuse the new setting, the old one returns.

## If something does not work

- **The Mac does not find the Time Machine target:** Bonjour (Avahi) is not running on the NAS. Connect by hand with `smb://…`.
- **Time Machine is greyed out:** The share's file system has no extended attributes; it must be on Btrfs or ext4.
- **NFS cannot be saved:** *Package not installed*, or the network entry is invalid (it must be a network with a mask, such as `192.168.1.0/24`).
- **A share can only be viewed:** It is listed *by hand* in the Samba configuration and does not belong to the portal.
