#!/bin/sh
# Prints a Markdown report about the hardware of this machine for the AnaNAS "Hardware report" issue.
# Read-only. Works without root; some parts are richer with sudo. Contains no host name, addresses,
# MAC addresses, serial numbers or user names. Read it before you share it.
set -u
sec() { printf '\n## %s\n\n' "$1"; }
blk() { printf '```\n'; cat; printf '```\n'; }
have() { command -v "$1" >/dev/null 2>&1; }

echo "# Hardware report"
sec "System"
{ echo "arch: $(uname -m)"; echo "kernel: $(uname -r)"
  . /etc/os-release 2>/dev/null && echo "os: $PRETTY_NAME"
  for f in sys_vendor product_name product_version board_vendor board_name bios_version; do
    [ -r /sys/class/dmi/id/$f ] && echo "$f: $(cat /sys/class/dmi/id/$f)"
  done
  [ -r /proc/device-tree/model ] && echo "device-tree model: $(tr -d '\0' </proc/device-tree/model)"
  grep -m1 -E 'model name|Hardware|Model' /proc/cpuinfo
  echo "cores: $(grep -c '^processor' /proc/cpuinfo)"
  grep -m1 MemTotal /proc/meminfo; } | blk

sec "Disks (no serial numbers)"
if have lsblk; then lsblk -d -o NAME,MODEL,SIZE,TRAN,ROTA,TYPE 2>/dev/null | blk; fi
if have smartctl; then
  for d in /sys/block/sd* /sys/block/nvme*n1 /sys/block/mmcblk?; do
    [ -e "$d" ] || continue; n=/dev/$(basename "$d")
    echo "### $n"; smartctl -i "$n" 2>/dev/null | grep -Ev 'Serial|WWN|Unit ID|^$|smartctl [0-9]' | blk
  done
fi

sec "LEDs (/sys/class/leds)"
{ ls /sys/class/leds 2>/dev/null || echo "(none)"; } | blk

sec "Hardware monitoring (hwmon: name and sensors)"
{ for h in /sys/class/hwmon/hwmon*; do [ -e "$h" ] || continue
    echo "$(basename $h): $(cat $h/name 2>/dev/null)  [$(ls $h | grep -E '^(temp|fan|pwm|in|power)[0-9]+_(input|label)$|^pwm[0-9]+$' | tr '\n' ' ')]"
  done; } | blk
sec "Thermal zones and cooling devices"
{ for t in /sys/class/thermal/thermal_zone* /sys/class/thermal/cooling_device*; do [ -e "$t" ] || continue
    echo "$(basename $t): $(cat $t/type 2>/dev/null)"; done; } | blk

sec "GPIO, I2C, buses"
{ ls /sys/class/gpio 2>/dev/null | head -20; echo "--- i2c"; ls /sys/bus/i2c/devices 2>/dev/null
  echo "--- gpiochip"; ls /dev/gpiochip* 2>/dev/null; echo "--- hidraw/usb serial"; ls /dev/hidraw* /dev/ttyUSB* /dev/ttyACM* 2>/dev/null; } | blk
if have lsusb; then sec "USB devices"; lsusb 2>/dev/null | sed 's/Bus [0-9]* Device [0-9]*: //' | blk; fi
if have lspci; then sec "PCI devices"; lspci 2>/dev/null | blk; fi

sec "Network interfaces (names and speeds only)"
{ for n in /sys/class/net/*; do b=$(basename $n); [ "$b" = lo ] && continue
    echo "$b: driver=$(basename $(readlink $n/device/driver 2>/dev/null) 2>/dev/null) speed=$(cat $n/speed 2>/dev/null)"; done; } | blk

sec "Relevant kernel modules"
{ lsmod 2>/dev/null | awk '{print $1}' | grep -Ei 'led|gpio|i2c|hwmon|it87|nct|w83|coretemp|k10temp|ahci|pwm|fan|ledtrig|ds[0-9]|synology|qnap|asustor' | sort | tr '\n' ' '; echo; } | blk

sec "Kernel messages about fans, LEDs, sensors (first 40)"
{ dmesg 2>/dev/null | grep -Ei 'fan|led |leds|gpio|hwmon|thermal|sensor|buzzer|button' | head -40 \
    | sed -E 's/([0-9a-f]{2}:){5}[0-9a-f]{2}/xx:xx:xx:xx:xx:xx/g'; } | blk
echo
echo "_Which functions work, which do not, and what you changed:_"
