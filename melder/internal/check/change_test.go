package check

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
)

func TestChange(t *testing.T) {
	c := &Backup{Cfg: config.Backup{Enabled: true, Paths: []config.BackupPath{
		{Name: "X", Path: "/var/lib/kopia/nach-x.ok", MaxAge: config.Duration(30 * time.Hour), Level: model.Warn, Unit: "kopia-nach-x.service"},
	}}}
	f := fake(t)
	now := f.Time
	line := func(days int, source, added, cached string, n int) string {
		return fmt.Sprintf("%d\t/s/%s\t * 0 hashing, %d hashed (%s), 10 cached (%s), uploaded 1 B, estimating...\n",
			now.Add(-time.Duration(days)*24*time.Hour-time.Hour).Unix(), source, n, added, cached)
	}
	var h strings.Builder
	for d := 10; d >= 1; d-- {
		h.WriteString(line(d, "homes", "2 GB", "100 GB", 40))
		h.WriteString(line(d, "photo", "0 B", "50 GB", 0))
	}
	f.Mtimes["/var/lib/kopia/nach-x.ok"] = now
	check := func(today string) model.Result {
		f.Texts["/var/lib/kopia/nach-x.verlauf"] = h.String() + today
		rs := run(t, c, envOf(f))
		return rs["backup.veraenderung.X"]
	}
	if r := check(line(0, "homes", "3 GB", "100 GB", 50)); r.Level != model.OK {
		t.Errorf("normal: %+v", r)
	}
	// 40 GB changed instead of about 2: alarm
	r := check(line(0, "homes", "40 GB", "62 GB", 9000))
	if r.Level != model.Critical || !strings.Contains(r.Title, "ungewöhnlich viele Änderungen (40,0 GB)") || !strings.Contains(r.Text, "homes 40,0 GB in 9000 Dateien") {
		t.Errorf("much new: %+v", r)
	}
	// 45 GB gone from photo
	r = check(line(0, "photo", "0 B", "5 GB", 0))
	if r.Level != model.Critical || !strings.Contains(r.Title, "verschwunden (45,0 GB)") || !strings.Contains(r.Text, "photo 45,0 GB") {
		t.Errorf("verschwunden: %+v", r)
	}
	// big change below three times the usual amount: no alarm
	if r := check(line(0, "homes", "5,5 GB", "100 GB", 1)); r.Level != model.OK {
		t.Errorf("unter Faktor: %+v", r)
	}
	// running job counts as well
	f.Texts["/run/kopia/kopia-nach-x.fortschritt"] = " | 1 hashing, 700 hashed (30 GB), 5 cached (1 GB), uploaded 29 GB, estimating..."
	f.Mtimes["/run/kopia/kopia-nach-x.fortschritt"] = now
	f.Texts["/run/kopia/kopia-nach-x.quelle"] = "1\t2\t/s/share\n"
	r = check("")
	if r.Level != model.Critical || !strings.Contains(r.Text, "share 30,0 GB") {
		t.Errorf("laufend: %+v", r)
	}
	delete(f.Mtimes, "/run/kopia/kopia-nach-x.fortschritt")
	delete(f.Texts, "/run/kopia/kopia-nach-x.fortschritt")
	// too little history: only info
	f.Texts["/var/lib/kopia/nach-x.verlauf"] = line(1, "homes", "1 GB", "1 GB", 1) + line(0, "homes", "90 GB", "1 GB", 1)
	if r := run(t, c, envOf(f))["backup.veraenderung.X"]; r.Level != model.Info || !strings.Contains(r.Title, "wird noch gelernt") {
		t.Errorf("lernt: %+v", r)
	}
	// no history at all: nothing
	delete(f.Texts, "/var/lib/kopia/nach-x.verlauf")
	if _, ok := run(t, c, envOf(f))["backup.veraenderung.X"]; ok {
		t.Error("no message without history")
	}
}
