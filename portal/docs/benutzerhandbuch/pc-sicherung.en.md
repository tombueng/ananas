# PC backup

![PC backup](../bilder/en/dark/client-backup.webp)

Here you back up Windows, Mac and Linux PCs to the NAS. This is a backup of the **files** in the user folders (Desktop, Documents, Pictures, Music, Videos), not an image of the whole computer. It is only visible to administrators and **switched off** by default: an administrator has to switch it on in the configuration (see the admin manual). Until then the page only shows a note.

## How it works

On request a small backup server (Kopia) runs on the NAS. Every PC gets its **own account** with its own password and sends its data encrypted, once a day. The data is kept as versions: daily for 14 days, weekly for 8 weeks, monthly for 12 months (adjustable).

The server only accepts connections from the home network and the tunnel, never from the internet. It only runs while you have started it. A PC that is on the road therefore backs up again when it is back home and the server is running.

## Setting up in four steps

1. **Create the repository** (once, button on the page). The repository password stays on the NAS; keep a copy in your password manager.
2. **Start the server.** The first start creates the certificate; the page then shows its **fingerprint**.
3. **Add a device:** pick a name (for example `laptop-anna`). The **password appears only once.** Copy it into your password manager before you close the window.
4. **Set up:** choose the system, copy or download the script and run it on the PC. It installs Kopia (if possible), asks for the password, connects the PC to the server and creates the daily backup (Windows: Task Scheduler, Mac: launchd, Linux: systemd timer, each at 12:30 and catching up if the PC was off). At the end you can start the first backup right away.

The password is not in the script and not in any address. Kopia stores it on the PC in its configuration so the backup runs without you.

## The device list

| Column | Meaning |
|---|---|
| Last snapshot | when the device last completed a backup |
| Size | size of the newest snapshots (before encryption and compression) |
| State | *ok*, *outdated* (no snapshot for more than 3 days), *no snapshot yet* (just added) or *locked* |

An outdated device is shown as a notice at the top, as an event in the history and as a warning in Pulse. A notebook that was away for a week turns green again as soon as it backs up.

## Actions

- **New password:** if the password is lost. Run the script on the PC again.
- **Lock:** the device can no longer connect (lost, stolen). **Its snapshots stay.** *Unlock* creates a new password.
- **Delete:** removes the account and the device from the list. You type the name to confirm. With the tick box all snapshots of the device are deleted too; that cannot be undone.
- **Retention:** how many daily, weekly and monthly versions Kopia keeps. It takes effect at the next snapshot of each device.

## Getting files back

On the PC: `kopia snapshot list`, then `kopia restore <snapshot id> <target folder>`. The Kopia app (KopiaUI) does it graphically. An administrator can also restore files on the NAS (admin manual).

## Limits

- No image of the whole computer, no backup of databases or running programs.
- If a PC is stolen, lock it; otherwise someone with its password could read **its** snapshots. Other devices are not affected.
- The backup is only as good as the repository password, which you keep apart from the NAS: without it the snapshots cannot be opened.
