# Signing in

Sign in with your normal NAS account, the same name and password you use for the network shares.

## Who may sign in

Only accounts in the group **administrators** or **sudo** may use the portal. For every other account the portal simply says *User name or password is wrong*, even if the password is right. That way the sign-in page reveals to nobody which accounts exist and which password is right. Add an account to the group on the console with `sudo adduser <name> administrators`.

## Signing in to other apps

If the admin has set up single sign-on, Immich, Arcane or Paperless show a button like *Sign in with the portal*. It leads to this sign-in page; after the password (and the two-factor code, if any) you are taken back to the app automatically. If you are already signed in to the portal, you notice nothing – the app opens right away. The sign-in applies to the address the portal is opened under; under another name (e.g. the IP instead of `nas1`) you sign in once more. If an app turns you away ("access denied"), your account lacks the group the admin chose for that app.

## If signing in fails

| Message | Meaning and fix |
|---|---|
| User name or password is wrong | Check upper/lower case. The portal warns when Caps Lock is on. If the password is certainly right, the account probably lacks the group *administrators* (`sudo adduser <name> administrators`). |
| Too many attempts at the same time | The portal checks at most two sign-ins at the same time. It waits briefly and tries once more by itself; if that fails too, sign in again after a few seconds. |
| Too many failed attempts | After 5 failures, sign-in from this device is blocked for 10 minutes. Wait. |
| The server does not answer | The service is not running. On the console: `systemctl status nasportal` |

## Security

- The connection is encrypted (HTTPS). On the first visit the browser warns because the NAS uses a self-signed certificate. Compare the fingerprint with the one in the system log (`journalctl -u nasportal`) and accept the exception once.
- After 60 minutes without interaction the portal signs you out. An open overview alone does not keep the session alive.
- **Sign out** at the top right ends the session immediately.
- If something important changes on the account, the session ends by itself, within 30 seconds at the latest: when the account is locked or deleted, leaves the group *administrators* or its password changes. The portal then calmly switches to the sign-in page and says why.
- Under [Sign-in and security](konto.en.md) you sign out all other browsers at once.
