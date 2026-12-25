# Apps

![Apps](../bilder/en/dark/apps.webp)

All applications of the NAS as tiles with description and address. **Open** starts the app in a new tab, *n containers* leads to its containers. Get new apps with **Add app** from the [catalogue](katalog.md).

## Reachability

The portal checks every app once a minute:

- **reachable** (green light): the app answers. The response time is shown next to it.
- **not answering** (amber light): no answer. Hover the text to see why, e.g. *connection refused* (the app is not running) or *no route to host* (address unreachable).
- **not checked** (hollow light): no check address is configured for this app.

!!! note "teddycloud and other containers on a macvlan network"
    Containers with their own IP address in the home network (macvlan) cannot be reached from the NAS itself, although they work for every other device. The tile then shows *not answering*. The app is fine.

## Search and filter

The search field searches names and descriptions. The buttons above filter by area (System, Media, Files, Home).

## Changing tiles

Tiles are configured in `/etc/nasportal/config.toml`, section `[[apps]]`. The admin manual explains how.

## Apps in a window

On the [desktop](desktop.md), apps the admin has allowed for this open in a window instead of a new tab. The arrow button in the title bar also opens them in a tab when needed.

For this, the app must run under `https` on the same computer as the portal and allow embedding, and only for the portal of this computer. The admin sets this up in nginx and marks the tile with `embed = true`. The app's sign-in works in the window just as in a tab.

| In a window | In a new tab |
|---|---|
| Immich, Arcane, file manager, Cockpit | Paperless, Home Assistant, teddycloud, paperless-ai |

The apps on the right can only be reached over `http`, and an encrypted page such as the portal must not embed an unencrypted one. In the start menu you can still try any app with a right-click and *Open in a window*. A note at the top of the window then explains: if the app refuses to be embedded, the window stays empty, and you are better off opening it in a new tab.

## Cockpit without a second sign-in

Once this is set up, Cockpit no longer needs its own password:

- If you are signed in to the portal, Cockpit briefly shows an intermediate page and then signs you in under your user name.
- For this, the portal issues a key that is valid only for Cockpit and only for your account, and expires after five minutes. Cockpit checks it like a password.
- If you are not signed in, you go to the portal's sign-in page first and then back to Cockpit.
- If something goes wrong, Cockpit's usual sign-in appears. User name and password work there as usual.

Open Cockpit under the same name as the portal (for example both under `nas1`); the portal sign-in applies per host name. The admin can undo the setup at any time; Cockpit then uses its own sign-in again.

## Which app for what

| App | Purpose |
|---|---|
| OpenMediaVault | Set up shares, users, network, drives |
| Dockge | Create and edit container stacks |
| Cockpit | Console in the browser, virtual machines |
| Immich | Back up and view photos and videos from your phone |
| OpenCloud | Files in the browser and on all devices |
| Kopia | Backups, as client and server |
| Home Assistant | Home automation |
| Paperless | Scan and file documents |
| teddycloud | Toniebox server |

## Apps behind the gateway

Catalogue apps can be put behind the [gateway](gateway.md): you then reach them over `https://` with a certificate, and only the allowed networks get in. If an app is not reachable, the gateway shows its own error page with the state of the app.

## If something does not work

- **The tile says *does not respond*:** The reason is below it. Is the container running? See [Containers](container.md).
- **After turning on the gateway the `http://` address is dead:** Use `https://` with the same port.
- **An app is missing from the list:** It is not from the catalogue or not installed yet, see [Catalogue](katalog.md).
