package store

import (
	"path/filepath"
	"testing"
)

// German series and event names are renamed once at Open; a series under both names is merged.
func TestMigrateNames(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t0 := int64(1_800_000_000)
	// write the old names directly (a current collector would not)
	for i := int64(0); i < 3; i++ {
		s.Add(Point{Series: "sys.mem_belegt", Unit: "B", T: t0 + i*60, Value: float64(10 + i)},
			Point{Series: "fs.root.frei", Unit: "B", T: t0 + i*60, Value: 5},
			Point{Series: "sicherung.nach-x.neu_b", Unit: "B", T: t0 + i*60, Value: 1},
			Point{Series: "sicherung.nach-x.dauer_s", Unit: "s", T: t0 + i*60, Value: 2})
	}
	// a series that exists under the new name as well (same time = ignored, other time = merged)
	s.Add(Point{Series: "backup.nach-x.new_b", Unit: "B", T: t0 + 600, Value: 9})
	s.Event(t0, "sicherung.lauf", []byte(`{"auftrag":"nach-x"}`), "k1")
	s.Event(t0, "update.paket", []byte(`{"paket":"x"}`), "k2")
	s.Event(t0, "update.app", []byte(`{}`), "k3")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	for round := 0; round < 2; round++ { // the second Open must change nothing
		s, err = Open(path)
		if err != nil {
			t.Fatal(err)
		}
		l, _ := s.SeriesList("")
		names := map[string]bool{}
		for _, x := range l {
			names[x.Name] = true
		}
		for _, want := range []string{"sys.mem_used", "fs.root.free", "backup.nach-x.new_b", "backup.nach-x.duration_s"} {
			if !names[want] {
				t.Errorf("round %d: %s missing in %v", round, want, names)
			}
		}
		for _, old := range []string{"sys.mem_belegt", "fs.root.frei", "sicherung.nach-x.neu_b", "sicherung.nach-x.dauer_s"} {
			if names[old] {
				t.Errorf("round %d: %s still there", round, old)
			}
		}
		_, m, err := s.Points([]string{"backup.nach-x.new_b"}, t0-100, t0+1000, 60)
		if err != nil || len(m["backup.nach-x.new_b"]) != 4 {
			t.Errorf("round %d: merged points %v %v", round, m, err)
		}
		es, _ := s.Events("backup.run", 0, 1<<40, 10)
		pk, _ := s.Events("update.package", 0, 1<<40, 10)
		old, _ := s.Events("sicherung.", 0, 1<<40, 10)
		up, _ := s.Events("update.", 0, 1<<40, 10)
		if len(es) != 1 || len(pk) != 1 || len(old) != 0 || len(up) != 2 {
			t.Errorf("round %d: events %d %d %d %d", round, len(es), len(pk), len(old), len(up))
		}
		s.Close()
	}
}

func TestCanonicalNames(t *testing.T) {
	for in, want := range map[string]string{
		"sys.mem_belegt": "sys.mem_used", "fs.volume1.belegt": "fs.volume1.used", "fs.root.frei": "fs.root.free",
		"sicherung.a.gesamt_b": "backup.a.total_b", "sicherung.a.hochgeladen_b": "backup.a.uploaded_b",
		"sys.cpu": "sys.cpu", "net.eth0.rx": "net.eth0.rx", "app.x.belegt": "app.x.belegt", "backup.a.new_b": "backup.a.new_b",
	} {
		if got := CanonicalSeries(in); got != want {
			t.Errorf("%s -> %s, want %s", in, got, want)
		}
	}
	if CanonicalKind("sicherung.lauf") != "backup.run" || CanonicalKind("update.paket") != "update.package" || CanonicalKind("update.app") != "update.app" {
		t.Error("kinds")
	}
}

func TestRetentionKeysFallback(t *testing.T) {
	s, _ := new(t)
	// an old database only has the German keys
	s.Remember("max_alter_tage", "90")
	s.Remember("max_groesse_bytes", "123456789")
	if d, b := s.Limits(); d != 90 || b != 123456789 {
		t.Fatalf("%d %d", d, b)
	}
	if err := s.SetLimits(30, 200<<20); err != nil {
		t.Fatal(err)
	}
	if d, b := s.Limits(); d != 30 || b != 200<<20 {
		t.Fatalf("%d %d", d, b)
	}
}
