# SFTP access (shares, from outside)

The tab **Shares > SFTP access** lets people outside the home network fetch and bring files over SFTP: phone apps, customers, devices that can do SFTP. Each person uses an account of this NAS, sees **only the folders you pick** (a whole share or a folder inside it) and may **only read** or **read and write**. Websites keep their own SFTP ([Websites](hosting.md#dateizugriff-sftp)).

!!! warning "Default: off"
    Without `enabled = true` in the `[sftp]` table of `/etc/nasportal/config.toml` the tab only explains how to switch it on. The root helper reads nothing, installs nothing and refuses every plan, change, undo and check. The tab is for administrators only; tenant scopes (also a system administrator acting inside a tenant) get 403 on every `/api/sftp` route.

```toml
[sftp]
enabled = true
# port = 2023          # not 22 or 2022; also avoid the ports of other access paths
# passwords = false    # allow the Linux password of the account; default: SSH keys only
```

Restart `nasportal` and `nasportal-helper` after changing the file. The portal **never opens a port in the router or the firewall**. Making the NAS reachable from the internet is a decision of the main administrator.

## What is installed, and what is not touched

A **second SSH server** runs as the unit `ananas-sftp.service`, with its own port (2023), its own host key and its own configuration in `/etc/ananas-sftp/`. It can do nothing but `internal-sftp`, inside a chroot, for the accounts listed on the tab.

| File | Content |
|---|---|
| `/etc/ananas-sftp/sshd_config` | generated configuration of the second sshd |
| `/etc/ananas-sftp/keys/<account>` | the public keys of one account (root-owned; the user's `~/.ssh` is not used) |
| `/etc/ananas-sftp/ssh_host_ed25519_key(.pub)` | host key (created on the first change) |
| `/etc/systemd/system/ananas-sftp.service` | the unit, with the folders as `BindPaths=` and `BindReadOnlyPaths=` and the check `ExecStartPre=/usr/bin/nasportal sftp verify` |
| `/etc/ananas-sftp/mounts` | the list of mounts the check reads (`volume`, then `rw|ro account source target` per line) |
| `/srv/ananas-sftp/<account>/<folder>` | chroot and empty mount points (root:root, 0755) |
| `<helper state>/sftp/accounts.json`, `last.json` | the accounts and the state before the last change (for undo) |

**The administrator's sshd (port 22), `/etc/ssh`, and the rescue and disk-unlock access paths are never touched.** If the SFTP configuration breaks, only the SFTP service stops.

Why a second server and not a `Match` block in the existing one: a mistake in a drop-in of the administrator's sshd can lock the administration out, a second instance cannot.

## How a change works

1. **Edit** the account or press Start or Stop. Nothing happens yet.
2. **Check the change** shows the plan: steps, warnings and refusals. Nothing is changed.
3. **Apply** asks for a confirmation (the confirmation is the title of a fresh plan, so a stale request is refused). The change runs as a job and is written to the audit log (keys and passwords never are).
4. In the job the new configuration is written next to the old one and checked with `sshd -t -f`. Only when it is valid, key files, unit and accounts are replaced atomically and the service is reloaded or restarted. If anything fails afterwards, all files are put back.
5. **Undo last change** puts back the state before the last change (one level).

The service starts only when you press **Start**, and runs only while at least one account can log in. Saving an account never starts it. A restart ends open sessions; it happens when folders, modes or keys are withdrawn, not when only keys are added.

## Accounts

An account is an **existing user** of the NAS. Create the user on the Users page first (it does not need a Samba password or a shell). The account keeps all rights and ACLs of this user: SFTP shows what the user may do, nothing more.

| Rule | Value |
|---|---|
| Name | `^[a-z][a-z0-9_-]{1,30}$`, must exist as a Linux user with uid 1000 to 59999 |
| Not allowed | users in a group that gives power over the system: `sudo`, `administrators`, `wheel`, `root`; `docker`, `lxd`, `incus`, `incus-admin`, `libvirt`, `libvirt-admin`, `libvirt-qemu`, `kvm` (start containers or read guests); `shadow`, `adm`, `systemd-journal`, `disk`, `ssl-cert` (read what is private); `staff` (write programs); `nasportal` (the portal's own group); locked users cannot log in |
| Keys | `ssh-ed25519`, or `ssh-rsa` with at least 3072 bits; one line, no options in front (`command=`, `from=`, ...); at most 10; only the type and key are written, `restrict` is added in front |
| Password | only with `[sftp] passwords = true`; it is the Linux password of the user; not together with an expiry date; the portal never sees it |
| Last day (optional) | `expiry-time` in the key file: OpenSSH stops accepting the key after that day |
| Active | off keeps the account but removes its key file and its folders from the server |
| Folders | 1 to 20 per account |

### Folders

A folder is a share (or your own home folder) with an optional sub folder, a name the client sees ("shown as"; default: the last part of the path) and a mode: **read only** or **read and write**. Read only is a property of the mount, not only a setting of the server.

Refused (the plan says why): the whole volume, `_vm`, `_docker-data`, `_apps`, `docker`, `.ananas`, `lost+found` and any first-level folder starting with `_`, `.`, `@` or `#`; the `homes` folder of anybody but the account itself; shares without a fixed folder; anything outside `/volume1`; names with characters other than letters, digits and `. _ + -` (no spaces yet); a folder that, with all links resolved, leads outside its share.

**Checked again at every start:** systemd resolves the sources of `BindPaths=` when the unit starts, so a folder that was a plain folder when the grant was saved and later became a symbolic link would be mounted from the place the link leads to. The unit therefore starts with `ExecStartPre=/usr/bin/nasportal sftp verify /etc/ananas-sftp/mounts`: it applies the rules of the grant again (no link anywhere in the path, below `/volume1`, no system folder, no other account's home) and compares, inside the namespace of the unit, what is mounted at each target with the folder at the source (same device and inode). One deviation refuses the start with a line `ananas-sftp: refusing to start: <folder> ...` in the journal (`journalctl -u ananas-sftp`); sshd never runs. A source that does not exist is not an error (the unit skips it). Units written before this check have none; any change of an account rewrites the unit and the list. Check by hand: `sudo nasportal sftp verify`.

**Links:** a link inside an offered folder that points elsewhere does not reach the target: the folder is a bind mount in a chroot, so absolute targets do not exist there and `..` stops at the mount. New links cannot be created over SFTP (`-P symlink,hardlink@openssh.com`).

### File rights, Samba `force user`, and who owns new files

The session runs as the user of the account, with `umask 0007` (owner and group read and write, others nothing). Nothing in your shares is changed by this feature.

- Samba shares with **`force user`** (such as a Paperless share) write as another user. Over SFTP the account writes as itself, so new files belong to the account, and the account may have no rights on files of the force user. The plan warns (`force_user`). The safe way is a **group**: make the force user and the SFTP users members of one group, and give the folder that group (setgid and a default ACL). The portal does not change that for you.
- Samba's `read only`, `write list` and `valid users` do not apply to SFTP; the file rights and the read-only mount do. The plan still reads them: a share that lists the account under `invalid users`, or admits only other users by name (`valid users`), **blocks** the grant (SFTP would give access Samba refuses); a `valid users` list with groups only gives a warning (the primary group may match), as do `read list` (Samba would allow reading only), `veto files` that match the folder (SFTP shows the names) and `hosts allow` / `hosts deny` (SFTP does not follow them).
- The button **Check** shows what an account sees: the folders, the mode, and what the user's own file rights really allow in each (read and write, read only, none). Nothing is started.

## Status, sign-ins and reachability

The tab shows whether the service runs, the port, the connections now (`ss`), the fingerprint of the host key (a client shows it on the first connection) and the **last sign-ins** from the journal of `ananas-sftp.service` (time, account, address, accepted, failed, unknown user, not allowed; the last 100). The firewall guard reads the same unit: repeated failures can block the address ([Firewall](firewall-guard.md)). The service limits brute force itself with `MaxAuthTries 3`, `LoginGraceTime 20` and `MaxStartups 6:50:20`.

**Reachability from the internet** is read from the router (UPnP, read only; the same probe as for website SFTP) and shown as forwarded, not forwarded, forwarded to another device, or unknown. To make the service reachable you forward TCP 2023 yourself in the router; this page never does. Prefer keys only and give accounts a last day.

## FTP and FTPS

Not offered: FTP sends passwords and data in clear text. Devices that only speak FTP (old scanners, printers) should write through Samba (scan to folder) inside the LAN.

## Operations (helper) and routes

| Helper operation | Meaning |
|---|---|
| `sftp.status` | read: service, accounts, shares that can be offered, recent sign-ins |
| `sftp.plan` | read: dry run of any change |
| `sftp.test` | read: what an account sees |
| `sftp.log` | read: last 100 sign-ins |
| `sftp.apply` | job: start or stop the service (`service_on`, `service_off`) |
| `sftp.account_save`, `sftp.account_delete` | job: change an account |
| `sftp.revert` | job: undo the last change |

All changes are audited. The HTTP routes are in the [API reference](../reference/api.md).

## Checklist for the first run on the device

Run it with one test user and a test folder; keep a second terminal on the administrator's sshd open.

```
# 1. configuration and unit exist, administrator's sshd untouched
sudo sshd -t -f /etc/ananas-sftp/sshd_config && echo ok
systemd-analyze verify /etc/systemd/system/ananas-sftp.service
sudo systemctl status ananas-sftp.service ssh.service
ls -ld /srv/ananas-sftp /srv/ananas-sftp/*          # root root drwxr-xr-x
# 2. start from the tab (Start), then
sudo ss -ltnp | grep 2023                            # listens
sudo journalctl -u ananas-sftp.service -n 30
# 3. mounts live only in the namespace of the unit
pid=$(systemctl show -p MainPID --value ananas-sftp.service)
sudo nsenter -t "$pid" -m findmnt -R /srv/ananas-sftp
findmnt -R /srv/ananas-sftp                          # (empty on the host)
# 4. from another computer
sftp -P 2023 -i ~/.ssh/<key> <account>@<nas>         # sees only the folders; ls, get
sftp> put x.txt                                      # read only folder: "Read-only file system"
ssh -p 2023 <account>@<nas>                          # no shell: "This service allows sftp connections only"
sftp> ln -s /etc/passwd x                            # refused
# 5. links and escapes: inside an offered folder
ln -s ../../../etc /volume1/<share>/<folder>/out     # in sftp: cd out -> stays inside the chroot
# 6. server options
/usr/lib/openssh/sftp-server -Q requests | grep -i -e symlink -e hardlink
# 7. expiry and key removal (restart ends the session), failed logins in the sign-in list, guard ban
# 8. undo from the tab, then stop; the unit and /etc/ananas-sftp can stay or be removed by hand
```

Things to look at in particular: that `Type=notify` works (the unit becomes active; if it times out, change to `Type=simple`), that `systemctl restart` on an existing unit drops sessions, the `expiry-time` after the last day, a `force user` share, and that the port forward is seen by the exposure probe once you create it (and removed again afterwards).
