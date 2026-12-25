# Initial setup

The initial setup goes through the most important settings of a new NAS one after another. On the desktop it opens by itself after signing in until it is finished or put off for later. Otherwise you find it under [Assistants](assistenten.md) or through search.

## How it works

The steps and their state are on the left, the current step on the right. Clicking a step on the left jumps straight to it.

- **Save and continue** applies the setting and marks the step as *done*.
- **Skip** leaves everything as it is and marks the step as *skipped*.
- **Back** goes back one step without changing anything.
- **Continue later** closes the initial setup for now. The progress is kept; it no longer opens by itself, and you continue it under *Assistants* with **Continue**.
- **Start over** marks all steps as open again. Settings you have already made stay as they are.

The progress belongs to the device, not to an account: what one administrator has done shows as done for everyone.

## The steps

| Step | What you set |
|---|---|
| Language | Deutsch or English for the portal in this browser. With *Also use as default for the sign-in page and new browsers* it applies there as well. Every user can switch the language later in the account menu. |
| Device name | The name shown in the portal, in the browser tab and in messages from Pulse, for example *nas2*, up to 40 characters. The network name (hostname) is shown below and does not change. |
| Time zone | Times in logs, schedules and messages follow it. |
| Mail | The mail server (SMTP) Pulse uses to tell you when something needs attention: drive, backup, certificate, updates. Enter server, port, encryption, user name, password, sender and recipients; **Send test mail** checks the settings. Push messages via ntfy are set up under [Notifications](meldungen.md). Without Pulse there is nothing to set here. |
| Maintenance window | The time at which the NAS restarts when an automatically installed update needs it (only then). Critical security updates may restart at another time after a warning. Below is the previous time and which file it comes from. |
| Certificate | Shows the portal's certificate with issuer and expiry. **Open certificate assistant** leads to [Certificates](assistenten.md#certificates); **Keep as it is** ticks off the step. |
| Backup partner | Shows how many tunnels and backup jobs there are. **Open backup partner** leads to [Backup partner](assistenten.md#backup-partner); **Keep as it is** ticks off the step. |
| Summary | All steps with their value and state. Clicking a step opens it again. **Finish setup** completes the initial setup. |

!!! note "Portal restart"
    Device name and default language are stored in the portal's configuration. After saving, the portal restarts; the page reloads by itself after a few seconds. The configuration file is backed up first.

Every setting can be repeated later: under *Assistants* with **Review again**, or on the page where it normally lives (for example [Updates and restart](system.md) for the maintenance window).
