package check

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"strings"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
)

// Smart checks every drive with `smartctl -j -a -n standby`.
type Smart struct{ Cfg config.Smart }

func (*Smart) Name() string { return "smart" }

var diskRe = regexp.MustCompile(`^(sd[a-z]+|nvme[0-9]+n[0-9]+)$`)

// Drives lists whole disks from /sys/block (sd* and nvme*n*, no partitions,
// no loop/zram/dm devices).
func Drives(env *Env) ([]string, error) {
	entries, err := env.Sys.ReadDir("/sys/block")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if diskRe.MatchString(e.Name()) {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

func (c *Smart) Run(ctx context.Context, env *Env) []model.Result {
	devs := c.Cfg.Devices
	auto := len(devs) == 0
	var results []model.Result
	if auto {
		var err error
		devs, err = Drives(env)
		if err != nil {
			return append(keepAll("smart", "smart."), problem("smart", "smart", model.Warn, "SMART: Laufwerke nicht lesbar",
				fmt.Sprintf("Die Liste der Laufwerke (/sys/block) war nicht lesbar: %v.", err),
				"Verschleiß und Fehler der Laufwerke werden nicht überwacht.", actionManual))
		}
	} else {
		// Explicitly configured drives must exist.
		var present []string
		for _, d := range devs {
			if _, err := env.Sys.Stat("/sys/block/" + d); errors.Is(err, fs.ErrNotExist) {
				results = append(results, problem("smart", "smart."+d, model.Critical, "Laufwerk "+d+" fehlt",
					fmt.Sprintf("Das Laufwerk %s ist zur Überwachung eingetragen, wird aber nicht erkannt: Es ist ausgefallen, wurde entfernt oder hat einen anderen Namen bekommen.", d),
					"Die Daten auf diesem Laufwerk sind nicht erreichbar; Freigaben und Dienste, die darauf liegen, fallen aus.",
					"In der Weboberfläche unter Speicher nachsehen, welche Laufwerke erkannt werden; Laufwerk und Schacht prüfen. Wurde es absichtlich entfernt, es in /etc/nasmelder/config.toml unter [checks.smart] devices austragen."))
				continue
			}
			present = append(present, d)
		}
		devs = present
	}
	for _, d := range devs {
		if contains(c.Cfg.Exclude, d) {
			continue
		}
		if ctx.Err() != nil {
			break
		}
		out, err := env.Sys.Run(ctx, "smartctl", "-j", "-a", "-n", "standby", "/dev/"+d)
		if err != nil {
			results = append(results, toolError("smart", "smart."+d, "SMART "+d, err, "smartmontools"))
			continue
		}
		// USB devices behind a bridge smartctl does not know (e.g. a boot
		// flash) have no SMART data: skip them silently unless
		// they were configured explicitly.
		if auto && out.ExitCode&3 != 0 {
			if msg, ok := UnknownUSBBridge(out.Stdout); ok {
				env.Debugf("SMART: /dev/%s übersprungen (%s)", d, msg)
				continue
			}
		}
		results = append(results, c.Evaluate(d, out.Stdout, out.ExitCode))
	}
	if len(results) == 0 {
		results = append(results, okResult("smart", "smart", "Keine Laufwerke gefunden",
			"In /sys/block wurde kein Laufwerk (sd*, nvme*) gefunden."))
	}
	return results
}

// UnknownUSBBridge reports whether smartctl refused a device because of an
// unknown USB bridge ("Unknown USB bridge [0xf400:0xf400 (0x100)]") and
// returns the message.
func UnknownUSBBridge(raw []byte) (string, bool) {
	var d SmartData
	if json.Unmarshal(raw, &d) != nil {
		return "", false
	}
	for _, m := range d.Smartctl.Messages {
		if strings.Contains(m.String, "Unknown USB bridge") {
			return m.String, true
		}
	}
	return "", false
}

// SmartData is the part of smartctl's JSON output nasmelder evaluates.
type SmartData struct {
	Smartctl struct {
		ExitStatus int `json:"exit_status"`
		Messages   []struct {
			String   string `json:"string"`
			Severity string `json:"severity"`
		} `json:"messages"`
	} `json:"smartctl"`
	Device struct {
		Protocol string `json:"protocol"`
	} `json:"device"`
	ModelName    string `json:"model_name"`
	SerialNumber string `json:"serial_number"`
	RotationRate *int   `json:"rotation_rate"`
	SmartStatus  *struct {
		Passed bool `json:"passed"`
	} `json:"smart_status"`
	Temperature *struct {
		Current *float64 `json:"current"`
	} `json:"temperature"`
	PowerOnTime struct {
		Hours int64 `json:"hours"`
	} `json:"power_on_time"`
	ATAAttributes struct {
		Table []SmartAttr `json:"table"`
	} `json:"ata_smart_attributes"`
	ATAStatistics *struct {
		Pages []struct {
			Number int `json:"number"`
			Table  []struct {
				Name  string `json:"name"`
				Value int64  `json:"value"`
				Flags struct {
					Valid bool `json:"valid"`
				} `json:"flags"`
			} `json:"table"`
		} `json:"pages"`
	} `json:"ata_device_statistics"`
	NVMeHealth *struct {
		CriticalWarning int   `json:"critical_warning"`
		AvailableSpare  int   `json:"available_spare"`
		SpareThreshold  int   `json:"available_spare_threshold"`
		PercentageUsed  int   `json:"percentage_used"`
		MediaErrors     int64 `json:"media_errors"`
	} `json:"nvme_smart_health_information_log"`
}

// SmartAttr is one ATA SMART attribute.
type SmartAttr struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`
	Value      int    `json:"value"`
	Thresh     int    `json:"thresh"`
	WhenFailed string `json:"when_failed"`
	Raw        struct {
		Value int64 `json:"value"`
	} `json:"raw"`
}

func (d *SmartData) attr(id int) (SmartAttr, bool) {
	for _, a := range d.ATAAttributes.Table {
		if a.ID == id {
			return a, true
		}
	}
	return SmartAttr{}, false
}

func (d *SmartData) raw(id int) (int64, bool) {
	a, ok := d.attr(id)
	return a.Raw.Value, ok
}

// IsSSD: NVMe or rotation rate 0.
func (d *SmartData) IsSSD() bool {
	return d.Device.Protocol == "NVMe" || (d.RotationRate != nil && *d.RotationRate == 0)
}

// Wear returns the used endurance in percent (-1 if unknown): NVMe
// percentage_used, ATA device statistics "Percentage Used Endurance
// Indicator", or 100 − normalized value of a vendor wear attribute
// (Samsung Wear_Leveling_Count, Intel Media_Wearout_Indicator, …).
func (d *SmartData) Wear() float64 {
	if d.NVMeHealth != nil {
		return float64(d.NVMeHealth.PercentageUsed)
	}
	if d.ATAStatistics != nil {
		for _, p := range d.ATAStatistics.Pages {
			for _, e := range p.Table {
				if e.Flags.Valid && strings.Contains(e.Name, "Percentage Used Endurance") {
					return float64(e.Value)
				}
			}
		}
	}
	if !d.IsSSD() {
		return -1
	}
	for _, name := range []string{"Wear_Leveling_Count", "Media_Wearout_Indicator", "SSD_Life_Left",
		"Percent_Lifetime_Remain", "Remaining_Lifetime_Perc"} {
		for _, a := range d.ATAAttributes.Table {
			if a.Name == name && a.Value > 0 && a.Value <= 100 {
				return float64(100 - a.Value)
			}
		}
	}
	return -1
}

// standby reports whether smartctl skipped a sleeping drive (-n standby).
func (d *SmartData) standby() bool {
	for _, m := range d.Smartctl.Messages {
		s := strings.ToUpper(m.String)
		if strings.Contains(s, "STANDBY") || strings.Contains(s, "SLEEP") {
			return true
		}
	}
	return false
}

// Evaluate turns smartctl JSON output into a result.
func (c *Smart) Evaluate(dev string, raw []byte, exit int) model.Result {
	key := "smart." + dev
	var d SmartData
	if err := json.Unmarshal(raw, &d); err != nil {
		return problem("smart", key, model.Warn, "SMART "+dev+": keine Daten",
			fmt.Sprintf("smartctl lieferte keine lesbaren Daten für /dev/%s (Exit-Code %d, %v).", dev, exit, err),
			"Verschleiß und Fehler dieses Laufwerks werden nicht überwacht.",
			"Auf der NAS „sudo smartctl -a /dev/"+dev+"“ ausführen und die Meldung ansehen.")
	}
	if d.Smartctl.ExitStatus != 0 {
		exit = d.Smartctl.ExitStatus
	}
	if exit&2 != 0 && d.standby() {
		r := okResult("smart", key, "Laufwerk "+dev+" schläft", "Das Laufwerk ist im Ruhezustand und wurde nicht geweckt; es gelten die letzten Werte.")
		r.Keep = true
		return r
	}
	kind := "Festplatte "
	if d.IsSSD() {
		kind = "SSD "
	}
	prefix := kind + dev + ": "
	if exit != 0 && d.SmartStatus == nil && len(d.ATAAttributes.Table) == 0 && d.NVMeHealth == nil {
		msg := "keine Angabe"
		if len(d.Smartctl.Messages) > 0 {
			msg = d.Smartctl.Messages[0].String
		}
		return info("smart", key, "Laufwerk "+dev+": SMART nicht lesbar",
			fmt.Sprintf("smartctl kann /dev/%s nicht abfragen (%s). Bei USB-Sticks und manchen USB-Gehäusen ist das normal; "+
				"bei einem internen Laufwerk Kabel und Schacht prüfen. Mit einem Eintrag in [checks.smart] exclude verschwindet der Hinweis.", dev, msg))
	}

	ident := strings.TrimSpace(d.ModelName)
	if d.SerialNumber != "" {
		ident += " (" + d.SerialNumber + ")"
	}
	var facts []string
	if d.Temperature != nil && d.Temperature.Current != nil {
		facts = append(facts, dec(*d.Temperature.Current, 0)+" °C")
	}
	wear := d.Wear()
	if wear >= 0 {
		facts = append(facts, "Abnutzung "+dec(wear, 0)+" %")
	}
	if d.PowerOnTime.Hours > 0 {
		facts = append(facts, num(d.PowerOnTime.Hours)+" Betriebsstunden")
	}
	intro := ident
	if len(facts) > 0 {
		intro += ", " + strings.Join(facts, ", ")
	}
	intro += "."

	replace := "Prüfen, ob die Sicherung aktuell ist, und das Laufwerk bald ersetzen."
	failing := "Das Laufwerk kann jederzeit ausfallen; was dann nicht gesichert ist, ist weg."
	now := "Heute prüfen, ob die Sicherung aktuell ist, und das Laufwerk ersetzen."
	var fs []finding
	// Findings about a wearing or failing drive share one explanation (group
	// "disk"); they are added most serious first.
	add := func(l model.Level, short, text, impact, action string) {
		g := "disk"
		if strings.HasSuffix(short, "°C") {
			g = "temp"
		}
		fs = append(fs, finding{level: l, short: short, text: text, impact: impact, action: action, group: g})
	}

	if (d.SmartStatus != nil && !d.SmartStatus.Passed) || exit&8 != 0 {
		add(model.Critical, "SMART meldet Ausfall",
			"Die Selbstdiagnose des Laufwerks meldet „FAILED“.", failing, now)
	}
	for _, a := range d.ATAAttributes.Table {
		if a.WhenFailed == "now" {
			add(model.Critical, a.Name+" unter Grenzwert",
				fmt.Sprintf("Das SMART-Attribut %s (%d) liegt mit %d unter dem Grenzwert %d, ab dem der Hersteller das Laufwerk als defekt ansieht.", a.Name, a.ID, a.Value, a.Thresh),
				failing, now)
		}
	}
	if d.NVMeHealth != nil {
		h := d.NVMeHealth
		if h.CriticalWarning != 0 {
			add(model.Critical, "NVMe-Warnung", fmt.Sprintf("Das Laufwerk meldet selbst eine kritische Warnung (Bits 0x%02x).", h.CriticalWarning), failing, now)
		}
		if h.SpareThreshold > 0 && h.AvailableSpare < h.SpareThreshold {
			add(model.Critical, "Reserve aufgebraucht", fmt.Sprintf("Die Ersatzblöcke sind auf %d %% gefallen (Grenze %d %%).", h.AvailableSpare, h.SpareThreshold),
				"Ohne Ersatzblöcke kann die SSD verschlissene Zellen nicht mehr ausgleichen; Schreibfehler und Datenverlust folgen.", replace)
		}
	}

	// Error counters.
	counter := func(n int64, warn, crit int64, short, text, impact, action string) {
		if l := thresholds(n, warn, crit); l > model.OK {
			add(l, fmt.Sprintf("%s %s", num(n), short), fmt.Sprintf(text, num(n)), impact, action)
		}
	}
	if n, ok := d.raw(197); ok {
		counter(n, c.Cfg.PendingWarn, c.Cfg.PendingCrit, plural(n, "schwebender Sektor", "schwebende Sektoren"),
			"%s Sektoren sind nicht lesbar und warten darauf, ersetzt zu werden (Current_Pending_Sector).",
			"Was in diesen Sektoren stand, kann verloren sein; oft folgen weitere Ausfälle.",
			"Prüfen, ob die Sicherung aktuell ist, und einen Scrub starten, der zeigt, ob Dateien betroffen sind. Verschwindet der Wert nicht, das Laufwerk tauschen.")
	}
	unc := int64(-1)
	for _, id := range []int{198, 187} { // Offline_Uncorrectable, Reported_Uncorrect (Samsung)
		if n, ok := d.raw(id); ok && n > unc {
			unc = n
		}
	}
	if d.NVMeHealth != nil && d.NVMeHealth.MediaErrors > unc {
		unc = d.NVMeHealth.MediaErrors
	}
	if unc > 0 {
		counter(unc, c.Cfg.UncorrectableWarn, c.Cfg.UncorrectableCrit, "unkorrigierbare Fehler",
			"Das Laufwerk meldet %s Lesefehler, die es nicht selbst korrigieren konnte.",
			"Daten an diesen Stellen sind verloren; meist kündigt das einen Ausfall an.", replace)
	}

	if n, ok := d.raw(5); ok {
		counter(n, c.Cfg.ReallocatedWarn, c.Cfg.ReallocatedCrit, plural(n, "ersetzter Sektor", "ersetzte Sektoren"),
			"%s Sektoren waren nicht mehr lesbar und wurden durch Reserve ersetzt (Reallocated_Sector_Ct).",
			"Einzelne ersetzte Sektoren sind noch kein Ausfall. Steigt die Zahl, verschleißt das Laufwerk und fällt bald aus.",
			"Prüfen, ob die Sicherung aktuell ist, und den Wert in den nächsten Wochen in der Weboberfläche unter Speicher beobachten. Steigt er weiter, das Laufwerk tauschen.")
	}
	if wear >= 0 {
		if l := thresholds(wear, c.Cfg.WearWarn, c.Cfg.WearCrit); l > model.OK {
			impact := "Noch arbeitet sie normal, aber gegen Ende der zugesagten Schreibmenge werden Ausfälle wahrscheinlicher."
			if l == model.Critical {
				impact = "Die zugesagte Schreibmenge ist erreicht oder fast erreicht; ab jetzt kann die SSD jederzeit ausfallen."
			}
			add(l, "Abnutzung "+dec(wear, 0)+" %",
				fmt.Sprintf("Die SSD hat %s %% der vom Hersteller zugesagten Schreibmenge erreicht.", dec(wear, 0)),
				impact, "Ersatz-SSD beschaffen und den Tausch planen; bis dahin auf eine aktuelle Sicherung achten.")
		}
	}
	if d.Temperature != nil && d.Temperature.Current != nil {
		t := *d.Temperature.Current
		if l := thresholds(t, c.Cfg.TempWarn, c.Cfg.TempCrit); l > model.OK {
			add(l, dec(t, 0)+" °C",
				fmt.Sprintf("Das Laufwerk ist %s °C warm (Warnung ab %s °C, kritisch ab %s °C).", dec(t, 0), dec(c.Cfg.TempWarn, 0), dec(c.Cfg.TempCrit, 0)),
				"Dauerhafte Hitze verkürzt die Lebensdauer; wird es zu heiß, drosselt oder stoppt das Laufwerk.",
				"In der Weboberfläche unter Hardware nachsehen, ob der Lüfter läuft; Gerät entstauben und rundherum Luft lassen.")
		}
	}
	if exit&128 != 0 {
		add(model.Warn, "Selbsttest fehlgeschlagen", "Der letzte Selbsttest des Laufwerks ist mit einem Fehler abgebrochen.",
			"Das Laufwerk hat Probleme beim Lesen; ein Ausfall kann folgen.",
			"Prüfen, ob die Sicherung aktuell ist. Das Protokoll zeigt „sudo smartctl -l selftest /dev/"+dev+"“.")
	}
	if exit&64 != 0 && len(fs) == 0 {
		add(model.Info, "Einträge im Fehlerprotokoll",
			"Das Fehlerprotokoll des Laufwerks enthält Einträge. Meist sind sie alt oder harmlos; solange die übrigen Werte in Ordnung sind, ist nichts zu tun.", "", "")
	}
	return merge("smart", key, prefix, intro, fs)
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
