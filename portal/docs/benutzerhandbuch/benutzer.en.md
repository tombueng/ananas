# Users

![Users](../bilder/en/dark/users.webp)

Manage the accounts of the NAS here: who may access shares, sign in via SSH or operate the portal. Every account is a Linux account with a Samba account for the shares; the portal keeps both passwords the same.

## Adding a user

**Add user** opens a form at the right edge:

| Field | Note |
|---|---|
| User name | lowercase letters, digits, `_` and `-`, starting with a letter. Reserved names (root, admin, nobody …) are blocked. |
| Full name | optional, no colon and no comma |
| Password | at least 10 characters; for shares and – with SSH – the console |
| Groups | e.g. *administrators* (may manage the portal), *docker*, *libvirt* or your own groups |
| SSH login allowed | only for accounts that need the console |

The portal assigns the next free UID from 1033, primary group *users*. It creates the home folder `/volume1/homes/<name>` (only the user and the group *administrators* have access) and links it to the share **home**: every user sees their own folder there.

The form shows mistakes right at the field. If a step fails on the NAS, the half-created account is removed again.

## Editing a user

**Edit** opens the settings of an account:

- **Set password** changes the Linux and the Samba password at once. A locked account stays locked.
- **Groups** replace the existing supplementary groups. System groups not offered here stay unchanged.
- **SSH login allowed** switches between `/bin/bash` and `/usr/sbin/nologin`.
- **Trusted devices** shows the browsers in which the account can sign in without a two-factor code, with browser, system, last use and address. **Remove** or **Remove all** withdraws the trust (recorded in the change log with your name). Setting a password, locking, deleting or removing the account from the admin groups ends the trust anyway.
- **Lock** prevents every sign-in – to shares and via SSH, even with an SSH key. Data is untouched. **Unlock** reverses it.
- **Delete user** removes the Linux and Samba account. The home folder is kept by default; only if you tick *Delete the home folder as well* is it deleted in the background. For safety you have to type the user name.

!!! warning "Safety rules"
    You cannot lock or delete your own account, nor remove your own administration rights. The last active administrator cannot be locked, deleted or demoted by anyone. Nobody can lock themselves out by accident.

## Sign in allowed from (home network, tunnel, internet)

For every account you set **where** it may sign in to the portal from. This also covers the apps that sign in through the portal (sign-in service, file manager, Cockpit): they ask the portal, so the same rule applies.

| Origin | Meaning |
|---|---|
| **Home network** | devices at home (Wi-Fi and cable on the router) and the apps on the NAS itself |
| **Tunnel** | the other NAS at the end of the backup tunnel and whatever it passes on. Works only if [Access from the tunnel network](assistenten.md#access-from-the-tunnel-network) lets the portal through |
| **Internet** | every other address |

Plus **fixed addresses** (one address or network per line, e.g. `203.0.113.0/24`): they may always sign in, whatever origin they belong to.

- The list shows the allowed origins per account (*everywhere* = no rule saved yet); the filter above the list shows, for example, all accounts that may come in from the internet. Above it you see where **you** are coming from (“You are in the home network right now”).
- **Accounts without a saved rule** may sign in from everywhere. A rule counts once you press **Save**.
- **New users** get the *default for new users* (below the list, home network only at first). Existing users keep their rule when you change the default.
- A **refused sign-in** looks like a wrong password – it does not reveal that the password was right. The [change log](protokolle.md) shows `herkunft.abgelehnt` with user, address and origin.
- A **running session** ends as soon as it is used from an origin that is not allowed (`herkunft.sitzung_beendet`), and after an origin was taken away.

!!! warning "Protection against locking yourself out"
    You cannot take away the origin you are using right now (the page warns, the server refuses). The home network stays allowed for at least one active administrator. If all else fails: on the NAS as root run `nasportal access-reset <user>` – the user may then sign in from everywhere again (logged in the change log). If the rules file is damaged the portal refuses every sign-in until this command has run.

## Groups

On the **Groups** tab you create your own groups (e.g. *family*) and delete them. Groups make it easy to open shares to several people at once. System and administration groups (*administrators*, *users*, *sudo*, *docker*, *libvirt* …) are protected.

## What the list shows

Each account is listed with its initial, name, role in plain words (*may manage everything* or *uses shares and apps*) and the sign-in methods (*Password*, *SSH*). A click on the row opens the drawer for editing. Your own two-factor sign-in is under [Sign-in and security](konto.md).


| Label | Meaning |
|---|---|
| Admin | member of *administrators* or *sudo*: may manage the portal |
| locked | cannot sign in anywhere |
| SSH | may sign in via SSH |
| no password | no password set (e.g. service accounts) |
| no Samba account / Samba off | no access to shares – setting the password again creates the Samba account |

All changes are listed in the [change log](protokolle.md).
