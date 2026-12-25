package power

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"nasportal/internal/config"
	"nasportal/internal/sysexec"
)

// Knob IDs (stable names in the API and the audit log).
const (
	KnobGovernor = "cpu.governor"
	KnobEPP      = "cpu.epp"
	KnobMaxFreq  = "cpu.max_freq"
	KnobNoTurbo  = "cpu.no_turbo"
	KnobStandby  = "disk.standby"
	KnobSataLPM  = "sata.lpm"
	KnobUSB      = "usb.autosuspend"
	KnobPCI      = "pci.runtime_pm"
	KnobEEE      = "net.eee"
	KnobWOL      = "net.wol"
	KnobFan      = "fan"
	KnobLEDs     = "leds"
)

// KnobOrder is the order in which settings are listed and applied.
var KnobOrder = []string{KnobGovernor, KnobEPP, KnobMaxFreq, KnobNoTurbo, KnobStandby, KnobSataLPM, KnobUSB, KnobPCI, KnobEEE, KnobWOL, KnobFan, KnobLEDs}

// Change is one setting that is to be written (or was).
type Change struct {
	Knob   string `json:"knob"`
	Target string `json:"target,omitempty"`
	Old    string `json:"old"`
	New    string `json:"new"`
}

// Knobs reads and writes the settings of one device. Root is "/" (a test
// directory in tests); Run starts programs; Fan connects the fan service.
type Knobs struct {
	Root  string
	Run   sysexec.Cmd
	Iface string // configured port, "" = detect

	// Fan: the fan through the hardware service. nil = not available.
	FanState func() (percent int, manual bool, ok bool)
	FanSet   func(line string) error
	// FanDir is the folder of the fan service (/run/ds218plus). Without it the
	// device has no such fan control at all, which is not "service down".
	FanDir string
}

func (k *Knobs) path(rel string) string { return filepath.Join(k.Root, rel) }

func (k *Knobs) read(rel string) (string, bool) {
	b, err := os.ReadFile(k.path(rel))
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(b)), true
}

func (k *Knobs) glob(pattern string) []string {
	m, _ := filepath.Glob(k.path(pattern))
	sort.Strings(m)
	return m
}

func (k *Knobs) write(abs, val string) error {
	f, err := os.OpenFile(abs, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return err
	}
	_, err = f.WriteString(val + "\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// have: is the program installed (only the fixed system directories)?
func (k *Knobs) have(name string) bool {
	for _, d := range []string{"usr/sbin", "usr/bin", "sbin", "bin"} {
		if st, err := os.Stat(k.path(filepath.Join(d, name))); err == nil && !st.IsDir() {
			return true
		}
	}
	return false
}

// Port returns the network port used for EEE and Wake-on-LAN.
func (k *Knobs) Port() string {
	if k.Iface != "" {
		return k.Iface
	}
	ports := PhysicalPorts(k.Root)
	for _, p := range ports {
		if v, ok := k.read("sys/class/net/" + p + "/carrier"); ok && v == "1" {
			return p
		}
	}
	if len(ports) > 0 {
		return ports[0]
	}
	return ""
}

func cpuDirs(k *Knobs) []string { return k.glob("sys/devices/system/cpu/cpu[0-9]*/cpufreq") }

func words(s string) []string { return strings.Fields(s) }

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- detection

// Detect reports for every knob whether this device supports it. It only reads.
func (k *Knobs) Detect(ctx context.Context) []Capability {
	var out []Capability
	cap := func(id string, ok bool, reason, cur string, opts []string) {
		out = append(out, Capability{Knob: id, Supported: ok, Reason: reason, Current: cur, Options: opts, Verified: "read"})
	}
	// CPU
	dirs := cpuDirs(k)
	if len(dirs) == 0 {
		for _, id := range []string{KnobGovernor, KnobEPP, KnobMaxFreq} {
			cap(id, false, "no_cpufreq", "", nil)
		}
	} else {
		d := dirs[0]
		cur, _ := k.read(rel(k, d, "scaling_governor"))
		av, _ := k.read(rel(k, d, "scaling_available_governors"))
		cap(KnobGovernor, cur != "", ifEmpty(cur != "", "no_governor"), cur, words(av))
		if epp, ok := k.read(rel(k, d, "energy_performance_preference")); ok {
			av, _ := k.read(rel(k, d, "energy_performance_available_preferences"))
			cap(KnobEPP, true, "", epp, words(av))
		} else {
			cap(KnobEPP, false, "no_epp", "", nil)
		}
		mx, ok1 := k.read(rel(k, d, "scaling_max_freq"))
		hi, ok2 := k.read(rel(k, d, "cpuinfo_max_freq"))
		lo, _ := k.read(rel(k, d, "cpuinfo_min_freq"))
		if ok1 && ok2 {
			cap(KnobMaxFreq, true, "", mx+" kHz ("+lo+"–"+hi+")", nil)
		} else {
			cap(KnobMaxFreq, false, "no_max_freq", "", nil)
		}
	}
	if v, ok := k.read("sys/devices/system/cpu/intel_pstate/no_turbo"); ok {
		cap(KnobNoTurbo, true, "", v, []string{"0", "1"})
	} else {
		cap(KnobNoTurbo, false, "no_turbo_switch", "", nil)
	}
	// disks: spinning ATA disks only, and a tool that can set the timer
	rot := 0
	for _, d := range ListDisks(k.Root) {
		if d.Rotational && d.Transport == "ata" {
			rot++
		}
	}
	switch {
	case rot == 0:
		cap(KnobStandby, false, "no_spinning_disk", "", nil)
	case !k.have("smartctl") && !k.have("hdparm"):
		cap(KnobStandby, false, "no_tool", "", nil)
	default:
		cap(KnobStandby, true, "", fmt.Sprintf("%d", rot), nil)
	}
	// SATA link power
	if hs := k.glob("sys/class/scsi_host/host*/link_power_management_policy"); len(hs) > 0 {
		v, _ := os.ReadFile(hs[0])
		cap(KnobSataLPM, true, "", strings.TrimSpace(string(v)), []string{"max_performance", "medium_power", "med_power_with_dipm", "min_power"})
	} else {
		cap(KnobSataLPM, false, "no_lpm", "", nil)
	}
	if n := len(k.usbTargets()); n > 0 {
		cap(KnobUSB, true, "", fmt.Sprintf("%d", n), nil)
	} else {
		cap(KnobUSB, false, "no_usb_targets", "", nil)
	}
	if n := len(k.pciTargets()); n > 0 {
		cap(KnobPCI, true, "", fmt.Sprintf("%d", n), nil)
	} else {
		cap(KnobPCI, false, "no_pci_targets", "", nil)
	}
	// network
	port := k.Port()
	switch {
	case port == "":
		cap(KnobEEE, false, "no_port", "", nil)
		cap(KnobWOL, false, "no_port", "", nil)
	case !k.have("ethtool"):
		cap(KnobEEE, false, "no_ethtool", "", nil)
		cap(KnobWOL, false, "no_ethtool", "", nil)
	default:
		if eee, ok := k.eeeState(ctx, port); ok {
			cap(KnobEEE, true, "", eee, []string{"on", "off"})
		} else {
			cap(KnobEEE, false, "no_eee", "", nil)
		}
		if sup, cur, ok := k.wolState(ctx, port); ok && sup != "" {
			cap(KnobWOL, strings.Contains(sup, "g"), ifEmpty(strings.Contains(sup, "g"), "no_magic_packet"), cur, []string{"g", "d"})
		} else {
			cap(KnobWOL, false, "no_wol", "", nil)
		}
	}
	// fan
	fanState, fanSet := k.FanState, k.FanSet
	if k.FanDir != "" {
		if _, err := os.Stat(k.FanDir); err != nil {
			fanState, fanSet = nil, nil
		}
	}
	if fanState != nil && fanSet != nil {
		if pct, manual, ok := fanState(); ok {
			cur := "auto"
			if manual {
				cur = strconv.Itoa(pct)
			}
			cap(KnobFan, true, "", cur, nil)
		} else {
			cap(KnobFan, false, "fan_service_down", "", nil)
		}
	} else {
		cap(KnobFan, false, "fan_device_controlled", "", nil)
	}
	if n := len(k.ledTargets()); n > 0 {
		cap(KnobLEDs, true, "", fmt.Sprintf("%d", n), nil)
	} else {
		cap(KnobLEDs, false, "no_switchable_leds", "", nil)
	}
	return out
}

func ifEmpty(ok bool, reason string) string {
	if ok {
		return ""
	}
	return reason
}

// rel makes a path below Root out of an absolute dir (as globbed) and a file.
func rel(k *Knobs, dir, file string) string {
	r, err := filepath.Rel(k.Root, dir)
	if err != nil {
		return filepath.Join(dir, file)
	}
	return filepath.Join(r, file)
}

var (
	eeeRe  = regexp.MustCompile(`(?i)EEE status:\s*(\w+)`)
	wolSup = regexp.MustCompile(`Supports Wake-on:\s*(\w+)`)
	wolCur = regexp.MustCompile(`(?m)^\s*Wake-on:\s*(\w+)`)
	ifRe   = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,15}$`)
)

func (k *Knobs) eeeState(ctx context.Context, port string) (string, bool) {
	if !ifRe.MatchString(port) {
		return "", false
	}
	out, err := k.Run(ctx, "", "ethtool", "--show-eee", port)
	if err != nil {
		return "", false
	}
	m := eeeRe.FindStringSubmatch(out)
	if m == nil {
		return "", false
	}
	if strings.EqualFold(m[1], "enabled") {
		return "on", true
	}
	return "off", true
}

func (k *Knobs) wolState(ctx context.Context, port string) (sup, cur string, ok bool) {
	if !ifRe.MatchString(port) {
		return "", "", false
	}
	out, err := k.Run(ctx, "", "ethtool", port)
	if err != nil {
		return "", "", false
	}
	if m := wolSup.FindStringSubmatch(out); m != nil {
		sup = m[1]
	}
	if m := wolCur.FindStringSubmatch(out); m != nil {
		cur = m[1]
	}
	return sup, cur, sup != "" || cur != ""
}

// WOL returns the Wake-on-LAN state of the port and its MAC address.
func (k *Knobs) WOL(ctx context.Context) WOLStatus {
	w := WOLStatus{Interface: k.Port()}
	if w.Interface == "" {
		w.Note = "no_port"
		return w
	}
	if mac, ok := k.read("sys/class/net/" + w.Interface + "/address"); ok {
		w.MAC = mac
	}
	if !k.have("ethtool") {
		w.Note = "no_ethtool"
		return w
	}
	sup, cur, ok := k.wolState(ctx, w.Interface)
	if !ok {
		w.Note = "no_wol"
		return w
	}
	w.Supported, w.Current = sup, cur
	w.Magic = strings.Contains(cur, "g")
	if !strings.Contains(sup, "g") {
		w.Note = "no_magic_packet"
	}
	return w
}

// ---------------------------------------------------------------- targets

// usbTargets: USB devices whose runtime suspend may be switched. Mass storage
// (the boot flash!) and root hubs are left alone.
func (k *Knobs) usbTargets() []string {
	var out []string
	for _, c := range k.glob("sys/bus/usb/devices/*/power/control") {
		dev := filepath.Dir(filepath.Dir(c))
		if strings.HasPrefix(filepath.Base(dev), "usb") {
			continue
		}
		skip := false
		for _, ic := range k.globAbs(filepath.Join(dev, "*/bInterfaceClass")) {
			if b, err := os.ReadFile(ic); err == nil {
				switch strings.TrimSpace(string(b)) {
				case "08", "03": // mass storage, HID (keyboards must not sleep)
					skip = true
				}
			}
		}
		if !skip {
			out = append(out, c)
		}
	}
	return out
}

func (k *Knobs) globAbs(pattern string) []string {
	m, _ := filepath.Glob(pattern)
	return m
}

// pciTargets: PCI devices for runtime power management, without storage and
// network controllers (their wake-up and link behaviour is not touched).
func (k *Knobs) pciTargets() []string {
	var out []string
	for _, c := range k.glob("sys/bus/pci/devices/*/power/control") {
		dev := filepath.Dir(filepath.Dir(c))
		if b, err := os.ReadFile(filepath.Join(dev, "class")); err == nil {
			cl := strings.TrimPrefix(strings.TrimSpace(string(b)), "0x")
			if strings.HasPrefix(cl, "01") || strings.HasPrefix(cl, "02") {
				continue
			}
		}
		out = append(out, c)
	}
	return out
}

var ledSkipRe = regexp.MustCompile(`(?i)(amber|red|fault|fail|alarm|warn|error|status)`)

// ledTargets: LEDs that may be switched off. Warning and status LEDs stay on,
// otherwise a failed disk would go unnoticed.
func (k *Knobs) ledTargets() []string {
	var out []string
	for _, d := range k.glob("sys/class/leds/*") {
		name := filepath.Base(d)
		if ledSkipRe.MatchString(name) {
			continue
		}
		if _, err := os.Stat(filepath.Join(d, "brightness")); err != nil {
			continue
		}
		out = append(out, d)
	}
	return out
}

// ---------------------------------------------------------------- planning

// Plan lists what applying p would change on this device (only differences),
// and the settings it cannot do here with the reason.
func (k *Knobs) Plan(ctx context.Context, p config.PowerProfile) (changes []Change, items []ProfileItem) {
	caps := map[string]Capability{}
	for _, c := range k.Detect(ctx) {
		caps[c.Knob] = c
	}
	item := func(knob, value string) *ProfileItem {
		c := caps[knob]
		items = append(items, ProfileItem{Knob: knob, Value: value, Supported: c.Supported, Reason: c.Reason})
		if !c.Supported {
			return nil
		}
		return &items[len(items)-1]
	}
	skip := func(it *ProfileItem, reason string) {
		it.Supported, it.Reason = false, reason
	}
	dirs := cpuDirs(k)
	if p.Governor != "" {
		if it := item(KnobGovernor, p.Governor); it != nil {
			av, _ := k.read(rel(k, dirs[0], "scaling_available_governors"))
			if !contains(words(av), p.Governor) {
				skip(it, "not_offered")
			} else {
				for _, d := range dirs {
					if cur, _ := k.read(rel(k, d, "scaling_governor")); cur != p.Governor {
						changes = append(changes, Change{KnobGovernor, d, cur, p.Governor})
					}
				}
			}
		}
	}
	if p.EPP != "" {
		if it := item(KnobEPP, p.EPP); it != nil {
			av, _ := k.read(rel(k, dirs[0], "energy_performance_available_preferences"))
			if av != "" && !contains(words(av), p.EPP) {
				skip(it, "not_offered")
			} else {
				for _, d := range dirs {
					if cur, _ := k.read(rel(k, d, "energy_performance_preference")); cur != p.EPP {
						changes = append(changes, Change{KnobEPP, d, cur, p.EPP})
					}
				}
			}
		}
	}
	if p.MaxFreqPercent > 0 {
		if it := item(KnobMaxFreq, strconv.Itoa(p.MaxFreqPercent)+" %"); it != nil {
			for _, d := range dirs {
				hi, _ := k.readInt(rel(k, d, "cpuinfo_max_freq"))
				lo, _ := k.readInt(rel(k, d, "cpuinfo_min_freq"))
				cur, _ := k.read(rel(k, d, "scaling_max_freq"))
				want := MaxFreqFor(hi, lo, p.MaxFreqPercent)
				if hi > 0 && strconv.Itoa(want) != cur {
					changes = append(changes, Change{KnobMaxFreq, d, cur, strconv.Itoa(want)})
				}
			}
		}
	}
	if p.NoTurbo != nil {
		want := "0"
		if *p.NoTurbo {
			want = "1"
		}
		if it := item(KnobNoTurbo, want); it != nil {
			path := k.path("sys/devices/system/cpu/intel_pstate/no_turbo")
			if cur, _ := k.read("sys/devices/system/cpu/intel_pstate/no_turbo"); cur != want {
				changes = append(changes, Change{KnobNoTurbo, path, cur, want})
			}
		}
	}
	if p.StandbyMinutes != nil {
		code := StandbyCode(*p.StandbyMinutes)
		val := "off"
		if code > 0 {
			val = fmt.Sprintf("%d min (code %d)", *p.StandbyMinutes, code)
		}
		if it := item(KnobStandby, val); it != nil {
			for _, d := range ListDisks(k.Root) {
				if d.Rotational && d.Transport == "ata" {
					// the timer cannot be read back from the disk: Old is "unknown" (revert = off)
					changes = append(changes, Change{KnobStandby, d.Name, "unknown", strconv.Itoa(code)})
				}
			}
		}
	}
	if p.SataLPM != "" {
		if it := item(KnobSataLPM, p.SataLPM); it != nil {
			for _, h := range k.glob("sys/class/scsi_host/host*/link_power_management_policy") {
				cur, _ := k.read(rel(k, filepath.Dir(h), "link_power_management_policy"))
				if cur != p.SataLPM {
					changes = append(changes, Change{KnobSataLPM, h, cur, p.SataLPM})
				}
			}
		}
	}
	runtimePM := func(knob string, want *bool, targets []string) {
		if want == nil {
			return
		}
		w := "on"
		if *want {
			w = "auto"
		}
		if it := item(knob, w); it != nil {
			for _, c := range targets {
				if cur, _ := os.ReadFile(c); strings.TrimSpace(string(cur)) != w {
					changes = append(changes, Change{knob, c, strings.TrimSpace(string(cur)), w})
				}
			}
		}
	}
	runtimePM(KnobUSB, p.USBAutosuspend, k.usbTargets())
	runtimePM(KnobPCI, p.PCIRuntimePM, k.pciTargets())
	if port := k.Port(); p.EEE != nil {
		w := "off"
		if *p.EEE {
			w = "on"
		}
		if it := item(KnobEEE, w); it != nil {
			if cur, _ := k.eeeState(ctx, port); cur != w {
				changes = append(changes, Change{KnobEEE, port, cur, w})
			}
		}
	}
	if p.WOL != "" {
		if it := item(KnobWOL, p.WOL); it != nil {
			_, cur, _ := k.wolState(ctx, k.Port())
			if cur != p.WOL {
				changes = append(changes, Change{KnobWOL, k.Port(), cur, p.WOL})
			}
		}
	}
	if p.Fan != nil {
		w := "auto"
		if *p.Fan > 0 {
			w = strconv.Itoa(*p.Fan)
		}
		if it := item(KnobFan, w); it != nil {
			cur := "auto"
			if pct, manual, ok := k.FanState(); ok && manual {
				cur = strconv.Itoa(pct)
			}
			if cur != w {
				changes = append(changes, Change{KnobFan, "", cur, w})
			}
		}
	}
	if p.LEDsOff != nil {
		w := "off"
		if !*p.LEDsOff {
			w = "on"
		}
		if it := item(KnobLEDs, w); it != nil && *p.LEDsOff {
			for _, d := range k.ledTargets() {
				if cur, _ := k.read(rel(k, d, "brightness")); cur != "0" {
					changes = append(changes, Change{KnobLEDs, d, cur, "0"})
				}
			}
		}
	}
	sort.SliceStable(changes, func(i, j int) bool { return knobIndex(changes[i].Knob) < knobIndex(changes[j].Knob) })
	sort.SliceStable(items, func(i, j int) bool { return knobIndex(items[i].Knob) < knobIndex(items[j].Knob) })
	return changes, items
}

func knobIndex(id string) int {
	for i, k := range KnobOrder {
		if k == id {
			return i
		}
	}
	return len(KnobOrder)
}

func (k *Knobs) readInt(rel string) (int, bool) {
	v, ok := k.read(rel)
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(v)
	return n, err == nil
}

// MaxFreqFor returns the frequency limit in kHz for a percentage of the
// highest frequency, rounded to 100 MHz steps and never below the lowest.
func MaxFreqFor(hi, lo, pct int) int {
	if hi <= 0 {
		return 0
	}
	if pct >= 100 {
		return hi
	}
	f := hi * pct / 100
	f = (f + 50_000) / 100_000 * 100_000
	if f < lo {
		f = lo
	}
	if f > hi {
		f = hi
	}
	return f
}

// ---------------------------------------------------------------- writing

// Write performs one change. The path or device in Change.Target must be one
// this package produced; everything is checked against the live directories
// again, so a crafted change cannot write elsewhere.
func (k *Knobs) Write(ctx context.Context, c Change) error {
	switch c.Knob {
	case KnobGovernor, KnobEPP, KnobMaxFreq, KnobSataLPM, KnobNoTurbo, KnobUSB, KnobPCI:
		file := map[string]string{KnobGovernor: "scaling_governor", KnobEPP: "energy_performance_preference", KnobMaxFreq: "scaling_max_freq"}[c.Knob]
		target := c.Target
		if file != "" {
			target = filepath.Join(c.Target, file)
		}
		if !k.allowedFile(c.Knob, target) {
			return fmt.Errorf("%s: refusing to write %s", c.Knob, c.Target)
		}
		if c.New == "" || strings.ContainsAny(c.New, "\n\r\x00 ") {
			return fmt.Errorf("%s: invalid value", c.Knob)
		}
		return k.write(target, c.New)
	case KnobStandby:
		ok := false
		for _, d := range ListDisks(k.Root) {
			if d.Name == c.Target && d.Rotational && d.Transport == "ata" {
				ok = true
			}
		}
		code, err := strconv.Atoi(c.New)
		if !ok || err != nil || code < 0 || code > 251 {
			return fmt.Errorf("disk.standby: refusing %q %q", c.Target, c.New)
		}
		if k.have("smartctl") {
			if out, err := k.Run(ctx, "", "smartctl", "-s", "standby,"+standbyArg(code), "/dev/"+c.Target); err == nil {
				return nil
			} else if !k.have("hdparm") {
				return fmt.Errorf("smartctl: %s", out)
			}
		}
		if k.have("hdparm") {
			if out, err := k.Run(ctx, "", "hdparm", "-S", strconv.Itoa(code), "/dev/"+c.Target); err != nil {
				return fmt.Errorf("hdparm: %s", out)
			}
			return nil
		}
		return fmt.Errorf("neither smartctl nor hdparm is installed")
	case KnobEEE:
		if c.Target != k.Port() || (c.New != "on" && c.New != "off") {
			return fmt.Errorf("net.eee: refusing %q %q", c.Target, c.New)
		}
		if out, err := k.Run(ctx, "", "ethtool", "--set-eee", c.Target, "eee", c.New); err != nil {
			return fmt.Errorf("ethtool: %s", out)
		}
		return nil
	case KnobWOL:
		if c.Target != k.Port() || (c.New != "g" && c.New != "d") {
			return fmt.Errorf("net.wol: refusing %q %q", c.Target, c.New)
		}
		if out, err := k.Run(ctx, "", "ethtool", "-s", c.Target, "wol", c.New); err != nil {
			return fmt.Errorf("ethtool: %s", out)
		}
		return nil
	case KnobFan:
		if k.FanSet == nil {
			return fmt.Errorf("fan: not available")
		}
		if c.New == "auto" {
			return k.FanSet("auto")
		}
		n, err := strconv.Atoi(c.New)
		if err != nil || n < 25 || n > 99 {
			return fmt.Errorf("fan: %q is not auto or 25-99", c.New)
		}
		return k.FanSet("fan " + c.New)
	case KnobLEDs:
		if !contains(k.ledTargets(), c.Target) {
			return fmt.Errorf("leds: refusing %q", c.Target)
		}
		if _, err := strconv.Atoi(c.New); err != nil {
			return fmt.Errorf("leds: invalid brightness")
		}
		return k.write(filepath.Join(c.Target, "brightness"), c.New)
	}
	return fmt.Errorf("unknown setting %q", c.Knob)
}

// standbyArg: smartctl wants the same number as hdparm; "0" or "off" switch it off.
func standbyArg(code int) string {
	if code == 0 {
		return "off"
	}
	return strconv.Itoa(code)
}

// allowedFile checks that target is one of the files the knob may write.
func (k *Knobs) allowedFile(knob, target string) bool {
	var allowed []string
	switch knob {
	case KnobGovernor:
		allowed = k.glob("sys/devices/system/cpu/cpu[0-9]*/cpufreq/scaling_governor")
	case KnobEPP:
		allowed = k.glob("sys/devices/system/cpu/cpu[0-9]*/cpufreq/energy_performance_preference")
	case KnobMaxFreq:
		allowed = k.glob("sys/devices/system/cpu/cpu[0-9]*/cpufreq/scaling_max_freq")
	case KnobSataLPM:
		allowed = k.glob("sys/class/scsi_host/host*/link_power_management_policy")
	case KnobNoTurbo:
		allowed = []string{k.path("sys/devices/system/cpu/intel_pstate/no_turbo")}
	case KnobUSB:
		allowed = k.usbTargets()
	case KnobPCI:
		allowed = k.pciTargets()
	}
	return contains(allowed, target)
}
