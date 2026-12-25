# Notifications

![Notifications](../bilder/en/dark/notifications.webp)

Every five minutes the NAS checks whether something needs your attention: snapshots, drives, free space, services, containers, updates. What it finds appears at the bell at the top right and on this page. If you like, it sends you a message.

## What the NAS checks

Each check has a light: green fine, blue for your information, amber act soon, red act now. For problems it says what to do and since when it has been so.

*The notifier has not checked for a while* means the service `nasmelder` hangs or does not run.

## Setting up notifications

**ntfy** (push to your phone):

1. Install the ntfy app on your phone and subscribe to a topic only you know.
2. Here choose *On*, enter the server (for example `https://ntfy.sh`) and the same **Topic**.
3. **Save**, then **Send test**. The message must arrive on the phone.

**E-mail:** enter mail server, port, encryption, user name, password, sender and recipients, **Save** and **Send test**.

The portal never shows stored tokens and passwords again. An empty field keeps the stored value.

The level from which messages are sent and the quiet hours are shown above the channels.

## More channels

Besides ntfy and email, the NAS can send messages as JSON to an address (webhook, for example for Home Assistant) and into the system log (syslog). The administrator sets these two up; see [Notification channels](pulse-kanaele.md). On the phone the [phone app](pwa.md) shows you the state at a glance.

## If something does not work

- **The test does not arrive:** Check server and topic (ntfy) or mail server and port and send the test again. The portal never shows saved passwords; an empty field keeps the old value.
- **Too many or too few messages arrive:** Minimum level and quiet hours are above the channels.
- **"The notifier has not checked for a while":** The service `nasmelder` is not running. The administrator restarts it.
