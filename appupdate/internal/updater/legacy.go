package updater

import (
	"encoding/json"
)

// Old (German) JSON keys of the state files and the status file, and their current names.
// New files only contain the current names; old files are still read.
var legacyJSONKeys = map[string]string{
	"dienst": "service", "dienste": "services", "alt": "old", "neu": "new", "modus": "mode",
	"quelle": "source", "ergebnis": "result", "stand": "as_of", "laeuft": "running",
	"projekte": "projects", "gesperrt": "blocked", "gemeldet": "reported",
	"wiederherstellungspunkte": "recovery_points", "unversendet": "unsent",
	"veroeffentlicht": "published", "art": "kind", "daten": "data",
}

// Old values (results, sources, modes, journal phase) and their current names.
var legacyValues = map[string]string{
	"aktuell": ResultCurrent, "aktualisiert": ResultUpdated, "zurueckgerollt": ResultRolledBack,
	"nur_gemeldet": ResultReported, "fehler": ResultError, "aus": ResultOff, "ruht": ResultIdle,
	"melden": ModeReport, "katalog": SourceCatalog, "konfiguration": SourceConfig, "rueckfall": PhaseRollback,
}

// renameKeys returns v with every object key in m renamed (recursively). Keys that are not in m,
// including "project/service" keys of maps, stay.
func renameKeys(v any, m map[string]string) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			if n, ok := m[k]; ok {
				if _, dup := x[n]; !dup { // current name wins when both exist
					k = n
				}
			}
			out[k] = renameKeys(val, m)
		}
		return out
	case []any:
		for i := range x {
			x[i] = renameKeys(x[i], m)
		}
	}
	return v
}

// unmarshalLegacy decodes JSON that may carry old key names into v.
func unmarshalLegacy(b []byte, v any) error {
	var tree any
	if err := json.Unmarshal(b, &tree); err != nil {
		return err
	}
	nb, err := json.Marshal(renameKeys(tree, legacyJSONKeys))
	if err != nil {
		return err
	}
	return json.Unmarshal(nb, v)
}

// currentValue maps an old value to its current name (unknown values stay).
func currentValue(s string) string {
	if n, ok := legacyValues[s]; ok {
		return n
	}
	return s
}

// oldKeys is the reverse of legacyJSONKeys (for talking to an old ananas-chronik).
func oldKeys() map[string]string {
	m := make(map[string]string, len(legacyJSONKeys))
	for o, n := range legacyJSONKeys {
		m[n] = o
	}
	return m
}
