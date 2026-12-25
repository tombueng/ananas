package legacy

import (
	"encoding/json"
	"testing"
)

func TestNormalize(t *testing.T) {
	in := `{"auftrag":"x","ende":5,"quellen":[{"pfad":"/a","gelesen_b":1,"fertig":false}],"aktuell":{"nr":1}}`
	var m map[string]any
	if err := json.Unmarshal(Normalize([]byte(in)), &m); err != nil {
		t.Fatal(err)
	}
	if m["job"] != "x" || m["end"] != 5.0 || m["current"].(map[string]any)["no"] != 1.0 {
		t.Fatalf("%v", m)
	}
	src := m["sources"].([]any)[0].(map[string]any)
	if src["path"] != "/a" || src["read_b"] != 1.0 || src["done"] != false {
		t.Fatalf("%v", src)
	}
	// new keys stay, and win when both exist
	if got := string(Normalize([]byte(`{"job":"n","auftrag":"o"}`))); got != `{"job":"n"}` {
		t.Fatalf("%s", got)
	}
	// nothing to do: returned as it is (also invalid JSON)
	for _, s := range []string{`{"job":"n"}`, `not json`, ``} {
		if got := string(Normalize([]byte(s))); got != s {
			t.Errorf("%q -> %q", s, got)
		}
	}
}
