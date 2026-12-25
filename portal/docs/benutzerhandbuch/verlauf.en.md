# Performance history

The performance history shows processor, memory, network, drives, temperatures, fill levels and the largest processes over time. So you see whether the NAS works at night, when it gets warm, what an app costs and how fast the storage fills up.

## Using it

- Choose the **period** at the top: 1 hour, 24 hours, 7 days, 30 days or 1 year.
- Move the mouse over a curve: a box shows time, average and peak at that point. With the Tab key every curve can be selected; the left and right arrow keys read the values, Home and End jump to the first and last.
- Each panel names the average at the top right and the peak below it.

## The panels

- **Processor** with load, **memory** with swap, **network** per interface (including the backup tunnel), **drive** per disk with reading and writing.
- **Temperatures** of the processor and the drives. A dashed amber line marks the processor's warning limit (75 °C).
- **Fill level** per file system: the system and the data volume. The one-year view shows how fast the space shrinks.
- **Fan** up to 30 days.
- **Largest processes:** services and containers, sorted by CPU or memory in the chosen period. Selecting a row shows its course below.

## Colours

Each quantity has its own colour, in the light and the dark appearance: **processor** blue, **memory** amber, **network** green, **drive and fill level** purple, **temperature** red-orange, **fan** teal. The second series of a panel (sent, written, swap) has a slightly different shade of the same hue and is also dashed. When a value is above 90 % of its limit (processor 90 %, memory and fill level 90 % of the whole, temperature 90 % of the warning limit) that part of the curve turns red; the box on hover then says "over 90 % of the limit".

## Memory of a VM

Every running VM has a panel **VM … memory**. **assigned** (dashed) is the memory the VM got from the host; **used by the guest** is what the VM really needs (`available - usable` from libvirt's balloon statistics). If the guest reports no statistics the panel says "guest usage not reported" and shows only the assigned memory and what is resident on the host. The statistics are switched on at the VM (`virsh dommemstat <vm> --period 30 --live`, permanently `<stats period='30'/>` on the `<memballoon>`); the portal does not change a VM for it. The memory of the VM process under *Largest processes* grows towards the assigned value because the guest uses free memory as cache; it is no measure of load.

## Reading it

- **Gaps** in a curve mean: the NAS was off or did not measure.
- Every point is an average. Below the page it says how much time one point covers: one minute for 1 and 24 hours, more for longer periods. Short peaks therefore look flatter over long periods; the box on hover also names the maximum.

## Where the data comes from

From the history service *ananas-chronik*, which measures every minute and keeps the values for up to a year. How long and how much, you set under [History retention](aufbewahrung.md). If the service is not running the page shows only the last 30 days from the portal itself, without fill levels and processes, and says so at the top.

## The history of a single app

On the card of a catalogue app, **Load** shows processor, memory, network and drive of that app. You choose the period; *now* gives the current value. Figures only exist once the history service has measured the app for a while.

## If something does not work

- **The panels are empty:** The history service *ananas-chronik* is not running or has just begun. The page says so.
- **An app shows no curve:** It is not running or is new. Wait a few minutes.
- **The curve ends earlier than expected:** The period is longer than the retention, see [History retention](aufbewahrung.md).
