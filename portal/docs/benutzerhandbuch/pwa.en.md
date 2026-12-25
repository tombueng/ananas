# Phone app and quick status

You can put the portal on your home screen like an app. There is also a slim status page for the phone at `/quick` that shows the state of the NAS at a glance.

## Installing the portal as an app

This only works over **HTTPS with a valid certificate** (see [certificates](assistenten.md#certificates)). With a self-signed certificate the phone shows the page but offers no installation.

- **Android (Chrome):** Open the portal, sign in, menu ⋮, *Install app*.
- **iPhone and iPad (Safari):** Share icon, *Add to Home Screen*. It must be Safari.
- **Computer (Chrome, Edge):** Install icon in the address bar.

The app opens the portal without a browser bar. Signing in works as in the browser. The app picks up a new version at its next start. To remove it, delete it like any other app.

## Quick status

Open `https://<NAS>:5001/quick` (bookmark it) or long-press the app icon and choose *Quick status*. The page shows in one column:

1. the **overall light** with the most urgent notices,
2. the **backup** per target: running with an estimated time left, otherwise last success and next run,
3. the **storage space**,
4. the **warnings of the last 24 hours**,
5. the **UPS**, if set up.

**Refresh** reloads everything.

## If something does not work

- **The phone offers no installation:** The certificate is self-signed or valid for another name. Open the portal under the name in the certificate.
- **Only "Offline" appears without a connection:** This is on purpose. The app stores no NAS readings. Press **Try again** when the network is back.
- **No notifications arrive on the phone:** The app has no push messages. Set up ntfy ([Notifications](meldungen.md)).
- **The app still shows the old version:** Close all windows of the app and start it again.
