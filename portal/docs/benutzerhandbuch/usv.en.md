# UPS

A UPS is a battery that keeps the NAS running during a power cut. The portal shows its state. It does not switch anything: the orderly shutdown is done by a separate service (`upsmon`) that the administrator sets up. Without a UPS set up, none of this appears.

## Reading the state

- The [overview](uebersicht.md) has a line for the UPS.
- The [hardware](hardware.md) page has its own field with **state**, **charge**, **runtime left**, **load** and **input voltage**.

| State | Meaning |
|---|---|
| Mains (OL) | Power is present, the battery is charging. |
| On battery (OB) | Power is out, the NAS runs on the battery. |
| Battery low (LB) | Only a short time is left. The NAS shuts down soon. |

The portal asks the UPS every 10 seconds. Missing values were not reported by the UPS.

## What happens in a power cut

As soon as the battery is nearly empty, the NAS shuts down in a fixed order: first the VMs (for example Home Assistant), then the containers, then the system. When power returns, the NAS starts again by itself depending on the BIOS setting *After power loss*.

!!! warning "Do not try it out"
    A real test (`upsmon -c fsd`) really shuts the NAS down. Only the administrator does that, after warning everyone.

## If something does not work

- **The UPS line is missing:** The display is not turned on. Ask the administrator (*UPS (NUT)* in the admin manual).
- **"not reachable" or old values:** The UPS service (NUT) is not running, or the portal is not. The administrator checks `upsc ups@localhost`.
- **Values are missing:** Some UPS models do not report voltage or load. Missing values are not shown.
