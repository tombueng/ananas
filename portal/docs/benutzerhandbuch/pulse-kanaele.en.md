# Notification channels

The NAS reports problems through four channels. All of them get the same messages and follow the same rules (minimum level, quiet hours, delay). Whether and where it reports is set under [Notifications](meldungen.md).

| Channel | Used for |
|---|---|
| **ntfy** | push to the phone |
| **Email** | message and daily report |
| **Webhook** | a JSON message to an address, for example to Home Assistant, n8n or a Matrix or Telegram adapter |
| **Syslog** | into the system log of the NAS or to a syslog server |

You set up ntfy and email on the *Notifications* page. **Webhook and syslog** are set by the administrator in the configuration file (admin manual, *Pulse channels*); the *Notifications* page shows which channels are on.

## Testing a channel

The administrator tests a channel with `sudo nasmelder test-channel webhook` (or `ntfy`, `mail`, `syslog`). The test also runs for a channel that is still off and names the cause on failure.

## What the webhook sends

A message contains the level (`ok`, `info`, `warn`, `critical`), a title, the text, the name of the NAS, the time and the name of the check (for example `backup`, `restore_test`, `smart`). `ok` means all clear: the problem has resolved itself.

## What syslog writes

The lines carry the level and the title, such as `severity=critical [smart] CRITICAL: …`. Locally you find them with `journalctl -t nasmelder -p warning`.

## If something does not work

- **The webhook does not arrive:** Test the channel. An address with `http://` is only allowed in the home network. The NAS does not follow a redirect (3xx); enter the final address.
- **The file with the access token is refused:** Its permissions must be 600 at most.
- **Nothing arrives although the channel is on:** The message is below the minimum level or in quiet hours. Check the rules on the *Notifications* page.
- **One channel fails:** The others are still served. Errors are in the log `journalctl -u nasmelder`.
