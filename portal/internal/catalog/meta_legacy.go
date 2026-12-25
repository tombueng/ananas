package catalog

import (
	"bytes"
	"fmt"

	"github.com/BurntSushi/toml"
)

// decodeMeta reads a meta.toml. Templates written before the English
// renaming ([anpassung], kein_sso, lokal_aus, sso = ja|manuell|nein, lokal_aus = neu)
// are accepted as well (own catalogue folders on the devices).
func decodeMeta(b []byte) (Meta, error) {
	var tree map[string]any
	if _, err := toml.Decode(string(b), &tree); err != nil {
		return Meta{}, err
	}
	if old, ok := tree["anpassung"]; ok {
		delete(tree, "anpassung")
		if _, has := tree["customization"]; !has {
			tree["customization"] = old
		}
	}
	if c, ok := tree["customization"].(map[string]any); ok {
		for o, n := range map[string]string{"kein_sso": "no_sso", "kein_sso_en": "no_sso_en", "lokal_aus": "local_off"} {
			if v, ok := c[o]; ok {
				delete(c, o)
				if _, has := c[n]; !has {
					c[n] = v
				}
			}
		}
		if v, ok := c["sso"].(string); ok {
			c["sso"] = normSSOSetting(v)
		}
		if v, ok := c["local_off"].(string); ok && v == "neu" {
			c["local_off"] = "new"
		}
	}
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(tree); err != nil {
		return Meta{}, err
	}
	var m Meta
	md, err := toml.Decode(buf.String(), &m)
	if err != nil {
		return Meta{}, err
	}
	if u := md.Undecoded(); len(u) > 0 {
		return Meta{}, fmt.Errorf("unknown keys %v", u)
	}
	return m, nil
}

// normSSOSetting maps the old values of the template setting "sso".
func normSSOSetting(v string) string {
	switch v {
	case "ja":
		return "yes"
	case "nein":
		return "no"
	case "manuell":
		return "manual"
	}
	return v
}

// normSSOState maps the old values of the customization state (stored files).
func normSSOState(v string) string {
	switch v {
	case "aktiv":
		return "active"
	case "lokal":
		return "local"
	case "unvollstaendig":
		return "incomplete"
	case "keine":
		return "none"
	case "manuell":
		return "manual"
	}
	return v
}

// normStepStatus maps the old values of a customization step status.
func normStepStatus(v string) string {
	switch v {
	case "schon":
		return "already"
	case "uebersprungen":
		return "skipped"
	case "fehler":
		return "error"
	}
	return v
}
