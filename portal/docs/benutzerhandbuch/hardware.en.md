# Hardware

![Hardware](../bilder/en/dark/hardware.webp)

This page shows temperatures, fan and lights of the DS218+ and lets you set the fan. Values come from the **ds218plus-hw** service, which talks to the device's microcontroller and LED chip. It refreshes every 10 seconds.

## Temperatures

| Part | Normal | Warning |
|---|---|---|
| Processor | up to 70 °C | yellow from 75 °C, red from 85 °C |
| Drive | up to 45 °C | yellow from 50 °C, red from 55 °C |

If values stay high, check that the vents are clear and the fan turns.

## Fan

- **Automatic** (recommended): speed follows processor and drive temperature.
- **Fixed:** the fan runs at the chosen speed (15 to 99 %). Pick the speed with the slider and click **Apply speed**. Arrow keys move the slider in 1 % steps.

A fixed speed lasts until the service restarts (e.g. after rebooting the NAS). Then it is automatic again.

!!! warning "Not below 15 %"
    Below 15 % the microcontroller reports a fan failure and beeps. That is why the portal does not allow lower values.

## Signals

- **LED test:** every light switches on briefly, one after another, so you can check each LED.
- **Beep:** the device beeps once. Handy to find it on the shelf.

## When no values arrive

*The hardware service sends no data* means ds218plus-hw is not running or does not write its status file. Without it nobody controls the fan. Check on the console:

```
systemctl status ds218plus-hw
journalctl -u ds218plus-hw -n 50
```

*Values are older than 35 seconds* means the service runs but hangs. Restart it with `systemctl restart ds218plus-hw`.

## UPS

If a UPS (a battery against power cuts) is set up, the page shows a field with state, charge, runtime left, load and input voltage. Details are under [UPS](usv.md).
