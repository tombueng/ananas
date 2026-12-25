package config

import (
	"bytes"
	"fmt"
	"os"
	"sort"

	"github.com/BurntSushi/toml"
)

// Configuration files with German section and key names are still accepted: the file is
// decoded generically, old names are replaced by the new ones, one warning
// per renamed name is collected, and the result is decoded strictly into
// Config. If old and new name are both present the new one wins.

// legacySections maps old section names to new ones.
var legacySections = map[string]string{
	"netze":        "networks",
	"tunnelzugang": "tunnel_access",
	"katalog":      "catalog",
	"sicherung":    "backup",
	"netzwerk":     "network_settings",
	"energie":      "power_schedules",
	"einrichtung":  "getting_started",
}

// legacyKeys maps "new section" -> old key -> new key.
var legacyKeys = map[string]map[string]string{
	"networks": {"anmelde_datei": "login_origin_file"},
	"tunnel_access": {"datei": "file", "tabelle": "table", "kette": "chain", "gesperrte_ports": "blocked_ports",
		"vorbereitung_datei": "prepare_file", "vorbereitung_kette": "prepare_chain"},
	"backup":           {"schluessel_dir": "key_dir", "empfang": "incoming"},
	"network_settings": {"hinweise": "notes"},
	"getting_started": {"zertifikat": "certificate", "zertifikat_tage": "certificate_days",
		"ha_backup_tage": "ha_backup_days", "aus": "hidden"},
}

// legacyIncomingKeys renames the keys of [[backup.incoming]] entries.
var legacyIncomingKeys = map[string]string{"pfad": "path", "konto": "account", "freigabe": "share"}

// migrateLegacy renames old names in a generic TOML tree and returns one
// warning per renamed name (each name once, however often it occurs).
func migrateLegacy(tree map[string]any) []string {
	var warns []string
	seen := map[string]bool{}
	warn := func(old, new string) {
		if !seen[old] {
			seen[old] = true
			warns = append(warns, fmt.Sprintf("%s is deprecated, use %s", old, new))
		}
	}
	// sections (sorted for stable messages)
	var olds []string
	for o := range legacySections {
		olds = append(olds, o)
	}
	sort.Strings(olds)
	for _, o := range olds {
		n := legacySections[o]
		v, ok := tree[o]
		if !ok {
			continue
		}
		warn("["+o+"]", "["+n+"]")
		delete(tree, o)
		if cur, ok := tree[n]; ok {
			// both present: merge, new keys win
			if cm, ok := cur.(map[string]any); ok {
				if om, ok := v.(map[string]any); ok {
					for k, x := range om {
						if _, exists := cm[k]; !exists {
							cm[k] = x
						}
					}
				}
			}
			continue
		}
		tree[n] = v
	}
	// keys inside the sections
	for sec, keys := range legacyKeys {
		m, ok := tree[sec].(map[string]any)
		if !ok {
			continue
		}
		var oks []string
		for o := range keys {
			oks = append(oks, o)
		}
		sort.Strings(oks)
		for _, o := range oks {
			n := keys[o]
			v, ok := m[o]
			if !ok {
				continue
			}
			warn("["+sec+"] "+o, "["+sec+"] "+n)
			delete(m, o)
			if _, exists := m[n]; !exists {
				m[n] = v
			}
		}
	}
	// entries of [[backup.incoming]]
	if b, ok := tree["backup"].(map[string]any); ok {
		if list, ok := b["incoming"].([]map[string]any); ok {
			for _, e := range list {
				for o, n := range legacyIncomingKeys {
					if v, ok := e[o]; ok {
						warn("[[backup.incoming]] "+o, "[[backup.incoming]] "+n)
						delete(e, o)
						if _, exists := e[n]; !exists {
							e[n] = v
						}
					}
				}
			}
		}
	}
	return warns
}

// decodeConfig decodes TOML text into c, accepting legacy names.
func decodeConfig(text string, c *Config) (warnings []string, err error) {
	var tree map[string]any
	if _, err := toml.Decode(text, &tree); err != nil {
		return nil, err
	}
	warnings = migrateLegacy(tree)
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(tree); err != nil {
		return nil, err
	}
	md, err := toml.Decode(buf.String(), c)
	if err != nil {
		return nil, err
	}
	if err := checkUndecoded(md); err != nil {
		return nil, err
	}
	return warnings, nil
}

// pathFallbacks keeps using an existing file or folder of the old (German)
// name when the configuration still has the new default and only the old
// one exists on disk. Used by Load only (it looks at the file system).
func (c *Config) pathFallbacks() {
	pick := func(cur *string, newDefault, old string) {
		if *cur != newDefault {
			return
		}
		if _, err := os.Stat(newDefault); err == nil {
			return
		}
		if _, err := os.Stat(old); err == nil {
			*cur = old
			c.Warnings = append(c.Warnings, fmt.Sprintf("using %s (old name); new default is %s", old, newDefault))
		}
	}
	pick(&c.Networks.LoginOriginFile, DefaultLoginOriginFile, "/etc/nasportal/anmeldeherkunft.json")
	pick(&c.History.Dir, DefaultHistoryDir, "/var/lib/nasportal/verlauf")
	pick(&c.Melder.Status, DefaultMelderStatus, "/run/nasmelder/zustand.json")
}
