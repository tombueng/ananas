// Package legacy translates the German JSON keys of older data (stored event
// data, kopia-lauf files of older nasmelder packages, events posted by older
// ananas-appupdate) to the current English keys, so that one decoder is enough.
package legacy

import "encoding/json"

// Keys maps old object keys to the current ones (portal/run/englisch/felder.tsv).
var Keys = map[string]string{
	// backup runs
	"auftrag": "job", "ende": "end", "ordner": "folders", "quellen": "sources", "pfad": "path",
	"gelesen_b": "read_b", "unveraendert_b": "unchanged_b", "hochgeladen_b": "uploaded_b",
	"dateien": "files", "dateien_unveraendert": "files_unchanged", "sekunden": "seconds", "fertig": "done",
	"quellen_gesamt": "sources_total", "aktuell": "current", "nr": "no",
	// update events
	"paket": "package", "alt": "old", "neu": "new", "aktion": "action", "veroeffentlicht": "published",
	"dienst": "service", "ergebnis": "result", "quelle": "source",
}

// Normalize renames the object keys (at any depth) that have an old name; data
// without old keys is returned as it is. Invalid JSON is returned unchanged.
func Normalize(b []byte) []byte {
	var v any
	if json.Unmarshal(b, &v) != nil {
		return b
	}
	if !rename(v) {
		return b
	}
	out, err := json.Marshal(v)
	if err != nil {
		return b
	}
	return out
}

func rename(v any) (changed bool) {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			if rename(e) {
				changed = true
			}
			if n, ok := Keys[k]; ok {
				if _, exists := x[n]; !exists {
					x[n] = e
				}
				delete(x, k)
				changed = true
			}
		}
	case []any:
		for _, e := range x {
			if rename(e) {
				changed = true
			}
		}
	}
	return
}
