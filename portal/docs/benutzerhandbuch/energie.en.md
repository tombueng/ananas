# Energy

![Energy](../bilder/en/dark/energy.webp)

The **Energy** page shows how much power your device draws, who uses it and what it costs. It also gives you levers to bring the consumption down. Whether you may change anything is decided by the administrator in the configuration; as long as it is off, the page only shows numbers.

!!! note "What “measured” means"
    The device has no power meter of its own. For every number the page says whether it is **measured** (reported by the processor), from a **model** (datasheet values) or **configured**. With a plug meter you can **calibrate** the total. Without calibration the total is an estimate, accurate to roughly ±20–30 %.

## Power and cost

- **Power now:** the total at the wall socket in watts, and how reliable it is (*calibrated*, *estimate*, *modelled only*). A line on the [overview](uebersicht.md) shows it, too.
- **Cost:** per day, month and year at the current power and the price you set, plus today's consumption so far and (if set) the CO2 emission.
- **Power over time:** 24 hours or 7 days, from the [history](verlauf.md). It fills in the first minutes.
- **What the total is made of:** processor, memory, board, each disk, fan, power-supply loss.

## Who uses how much

The list shows containers, virtual machines and services with their **estimated** share. The share follows CPU time; what the idle processor needs anyway is a line of its own. Disks and board are not split among services. It is a guide (“who uses the most”), not a measurement.

## Disks

For each disk it shows whether it spins, is in **standby**, or is awake (SSD). The state is read without waking the disk. A disk in standby saves about 4 watts but needs a few seconds to spin up.

## Energy profiles

A profile sets several things at once (processor speed, disk standby, power saving for USB, PCIe, SATA and network, LEDs). There are *Performance*, *Balanced* and *Saving*; the administrator can add more. The card lists what the profile would change **on this device** and what the device cannot do.

1. **Apply…** and confirm.
2. The profile runs **on trial** (default 5 minutes). Check that everything works as usual and choose **Keep it**. If you do nothing, the portal takes it back by itself. **Take it back** works at any time.
3. **Back to the original values** restores the state before the first profile.

If the page says “profile no longer holds”, another program changed a setting; apply the profile again.

## Sleep and wake

The device can sleep at night and wake at a set time. That saves the most, but has a price: **while it sleeps, files, apps, Home Assistant and backups are not reachable.** Therefore it is off by default and asks for an explicit confirmation when you create it.

- Under **If it were time to sleep now** you can always see what **would prevent** sleeping: a running backup or update, users logged in, open Samba connections, a running virtual machine, the UPS on battery, programs that want to stay awake.
- A **sleep schedule** has a sleep time (e.g. `Mon..Sun 23:30`), a wake time (e.g. `06:30`) and a mode: *Suspend* (fast, needs the clock's wake-up alarm) or *Power off* (saves more, needs the alarm or Wake-on-LAN).
- If something prevents sleeping, the schedule retries for a while (default 60 minutes) and then skips it. The last result is shown on the page, and the notification (Pulse) points it out.
- **Sleep now…** sends the device to sleep at once, with a wake time and a confirmation.

!!! warning "Before you switch sleeping on"
    Ask everybody who uses the device. The NAS runs Home Assistant, Paperless, Immich and the backup; the second NAS at the other site needs the first awake during its backup window. Put the sleep outside it.

## Wake-on-LAN

A **magic packet** switches on a device in the same network. Under **Other devices** you find the devices the administrator entered, with a light (reachable or not) and a **Wake** button. For this device the page shows whether it can do Wake-on-LAN itself and whether it is on. The packet does not pass the backup tunnel: the NAS at the other site can only be woken from there.

## Calibrate with a plug meter

Put a meter between socket and power supply, read the watts (best with a steady load) and enter them. The page then adds a fixed correction. **Remove calibration** deletes it.

## What this device can do

For every setting it shows whether the device can do it, the current value and, if not, the reason. “read” means: found, but writing has not been tried on your device yet; that is why profiles run on trial.

## If something does not work

- **“Measuring only, changes off”:** The administrator has not switched changes on (admin manual *Energy*).
- **No power right after the start:** The measurement needs two readings; after half a minute it is there.
- **The “who uses” list is empty:** same reason.
- **The profile is gone:** It was on trial and not confirmed, or the device was restarted.
- **Sleeping is always prevented:** The list names the reason. Typical: a running virtual machine or a logged-in session.
