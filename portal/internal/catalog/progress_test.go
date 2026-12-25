package catalog

import (
	"strings"
	"testing"
	"testing/fstest"
)

const progressOK = archGood + `[progress]
kind = "psql"
container = "x_db"
user = "postgres"
database = "x"

[[progress.counter]]
id = "all"
label = "Alle"
label_en = "All"
query = 'SELECT count(*) FROM item'

[[progress.counter]]
id = "done"
label = "Fertig"
of = "all"
query = 'SELECT count(*) FROM item WHERE done'
`

func TestProgressTable(t *testing.T) {
	ts, errs := loadOne(progressOK)
	if len(ts) != 1 {
		t.Fatalf("rejected: %v", errs)
	}
	m := &Manager{Templates: fstest.MapFS{"x/meta.toml": {Data: []byte(progressOK)}, "x/compose.yaml": {Data: []byte(archCompose)}}}
	es := m.ProgressEntries()
	if len(es) != 1 || es[0].App != "x" || es[0].Project != "x" || es[0].Spec.Container != "x_db" || len(es[0].Spec.Counters) != 2 || es[0].Spec.Counters[1].Of != "all" {
		t.Fatalf("%+v", es)
	}
	for name, meta := range map[string]string{
		"insert":  replaceOnce(progressOK, "SELECT count(*) FROM item'\n\n[[", "INSERT INTO item VALUES (1)'\n\n[["),
		"kind":    replaceOnce(progressOK, `kind = "psql"`, `kind = "sh"`),
		"unknown": progressOK + "extra = 1\n",
		"of":      replaceOnce(progressOK, `of = "all"`, `of = "nope"`),
	} {
		if ts, errs := loadOne(meta); len(ts) != 0 || len(errs) == 0 {
			t.Errorf("%s: accepted", name)
		}
	}
}

func replaceOnce(s, old, new string) string {
	if !strings.Contains(s, old) {
		panic("test setup: " + old)
	}
	return strings.Replace(s, old, new, 1)
}
