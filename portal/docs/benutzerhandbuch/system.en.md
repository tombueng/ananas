# Updates and restart

![Updates and restart](../bilder/en/dark/system.webp)

## Updates

The top shows which packages can be updated, security updates among them, and when the list was last checked. **Check now** refreshes the package lists (at most once a minute).

**Update now** installs all updates immediately (`apt-get update` and `apt-get dist-upgrade`). The output appears live in a window; you can close it, the update keeps running. Changed configuration files are kept.

If the portal itself is updated, it restarts and the page reconnects. The update keeps running in its own systemd unit; its complete log is in `/var/log/nasportal/jobs/`.

Without a click, *unattended-upgrades* installs updates automatically every night. What was installed when is shown in the [Update history](update-verlauf.md).

## Automatic restart

Some updates (e.g. a new kernel) need a restart. The NAS then restarts automatically at the set time. Change the time here; the portal backs up `/etc/apt/apt.conf.d/52ds218plus-unattended` first and checks the change with `apt-config`.

## Schedules for restart and shutdown

Here you set the NAS to restart or shut down at fixed times. The next planned action is also shown at the bottom of the rail.

To add a schedule:

1. Press **Add schedule**.
2. Choose *Restart* or *Shut down*.
3. Under **When** tap a template (*Sundays 04:30*, *Daily 03:00*, *Weekdays 23:00*, *First of month 05:00*) or write it yourself, for example `Sun 04:30` or `Mon..Fri 23:00`. The next three times appear right below.
4. Give it a **Name** and press **Add schedule**.

**Delete** removes a schedule. Switching on at a set time is not possible here; a NAS that was shut down only comes back with the button on the device.

## Restart and switch off

- **Restart** restarts the NAS. Shares, apps and VMs are unreachable for a few minutes.
- **Shut down** switches the NAS off; it stays off until someone presses the power button.

Before either, the portal lists the virtual machines and containers that are running. VMs are shut down cleanly, containers stopped; both start again automatically after the restart.
