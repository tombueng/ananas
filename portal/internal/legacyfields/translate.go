package legacyfields

import "encoding/json"

// Translate renames old keys in a decoded JSON tree. The children of objects
// found under one of the keys in skip are maps with names of users, series
// and the like as keys: their keys stay as they are (their values are still
// translated). It reports whether anything changed.
func Translate(v any, skip ...string) (any, bool) {
	skipSet := map[string]bool{}
	for _, s := range skip {
		skipSet[s] = true
	}
	return translate(v, skipSet, false)
}

func translate(v any, skip map[string]bool, keepKeys bool) (any, bool) {
	changed := false
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			nk := k
			if !keepKeys {
				if nw, ok := Fields[k]; ok {
					if _, clash := x[nw]; !clash {
						nk = nw
						changed = true
					}
				}
			}
			nv, c := translate(val, skip, skip[k] || skip[nk])
			if c {
				changed = true
			}
			out[nk] = nv
		}
		return out, changed
	case []any:
		for i, e := range x {
			nv, c := translate(e, skip, false)
			if c {
				changed = true
				x[i] = nv
			}
		}
		return x, changed
	}
	return v, false
}

// TranslateJSON returns b with old keys replaced (see Translate); b itself
// if it is not valid JSON or has nothing to replace.
func TranslateJSON(b []byte, skip ...string) []byte {
	var tree any
	if json.Unmarshal(b, &tree) != nil {
		return b
	}
	nt, changed := Translate(tree, skip...)
	if !changed {
		return b
	}
	out, err := json.Marshal(nt)
	if err != nil {
		return b
	}
	return out
}
