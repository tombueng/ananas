package mock

// File explorer in demo mode: every share of the mock smb.conf is a folder below
// <state_dir>/explorer-demo, filled once with sample files and served by the real
// internal/dateien code (without changing identity).

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"nasportal/internal/files"
	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/samba"
	"nasportal/internal/tenant"
)

var _ priv.FileBackend = (*Source)(nil)

var demoFiles sync.Map // *Source → *demoWurzel

type demoRoot struct {
	once sync.Once
	dir  string
	err  error
}

// SetzeDateienWurzel sets the folder of the demo files (tests).
func (s *Source) SetFilesRoot(dir string) {
	demoFiles.Store(s, &demoRoot{dir: dir})
}

func (s *Source) filesRoot() (string, error) {
	v, _ := demoFiles.LoadOrStore(s, &demoRoot{})
	d := v.(*demoRoot)
	d.once.Do(func() {
		if d.dir == "" {
			d.dir = filepath.Join(os.TempDir(), "nasportal-explorer-demo")
			if sd := s.cfg.Server.StateDir; sd != "" {
				if err := os.MkdirAll(sd, 0o700); err == nil {
					d.dir = filepath.Join(sd, "explorer-demo")
				}
			}
		}
		if abs, err := filepath.Abs(d.dir); err == nil {
			d.dir = abs
		}
		d.err = demoTree(d.dir)
	})
	return d.dir, d.err
}

// DateiOeffnen runs a file operation of the explorer in process.
func (s *Source) FileOpen(ctx context.Context, a files.Job) (*net.UnixConn, error) {
	if err := a.Check(); err != nil {
		return nil, err
	}
	act, _ := priv.ActorFrom(ctx)
	if act.User == "" {
		return nil, model.Errorf(model.KindDenied, "file operations need a logged-in user")
	}
	dir, err := s.filesRoot()
	if err != nil {
		return nil, model.Errorf(model.KindUnavailable, "demo files: %v", err)
	}
	all, handled, err := s.tenantDemoRoots(dir, act.User)
	if err != nil {
		return nil, err
	}
	if !handled {
		s.mu.Lock()
		cur := s.currentConf()
		s.mu.Unlock()
		conf, err := samba.Parse(cur, nil)
		if err != nil {
			return nil, model.Errorf(model.KindUnavailable, "Samba configuration: %v", err)
		}
		all = files.RootsOff(conf, files.Account{Name: act.User, Home: "/home/" + act.User})
		for n, info := range all {
			info.Path = filepath.Join(dir, n)
			if err := os.MkdirAll(info.Path, 0o755); err != nil {
				delete(all, n)
				continue
			}
			all[n] = info
		}
	}
	rq, err := priv.FileRequest(a, all)
	if err != nil {
		return nil, err
	}
	conn, done, err := files.InProcess(rq)
	if err != nil {
		return nil, err
	}
	go func() {
		err := <-done
		if a.Writing() {
			s.audit(ctx, "file."+a.Op, a.AuditParams(), err, "")
		}
	}()
	return conn, nil
}

// ---------------------------------------------------------------- sample tree

// demoBaum fills dir once (a marker file prevents a second run, so changes
// made in the demo stay).
func demoTree(dir string) error {
	marker := filepath.Join(dir, ".demo-angelegt")
	if _, err := os.Stat(marker); err == nil {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	now := time.Now()
	var failure []error
	file := func(rel string, data []byte, alter time.Duration) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			failure = append(failure, err)
			return
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			failure = append(failure, err)
			return
		}
		t := now.Add(-alter)
		os.Chtimes(p, t, t)
	}
	tag := 24 * time.Hour
	text := func(s string) []byte { return []byte(strings.TrimLeft(s, "\n")) }

	file("share/Willkommen.txt", text(`
Willkommen im Datei-Explorer von AnaNAS.

Das ist der Demo-Modus: Alle Dateien liegen in einem Ordner auf diesem
Rechner. Hochladen, Umbenennen, Verschieben und Löschen funktionieren
wirklich – nur eben hier und nicht auf einer NAS.

Welcome to the AnaNAS file explorer (demo mode).
`), 2*tag)
	file("share/Notizen.md", text(`
# Einkaufsliste

- Ananas
- Festplatte (4 TB)
- Netzwerkkabel Cat 6

## To do

1. Sicherung nach Remote prüfen
2. Fotos vom Urlaub sortieren
`), 5*time.Hour)
	file("share/Projekte/nasportal/README.md", text(`
# nasportal

Web portal for a Debian NAS.
`), 9*tag)
	file("share/Projekte/nasportal/main.go", text(`
package main

import "fmt"

func main() {
	fmt.Println("Hallo, NAS!")
}
`), 9*tag)
	file("share/Projekte/Plan.csv", text(`
Woche;Aufgabe;Status
48;Debian installieren;fertig
49;Freigaben einrichten;fertig
50;Datei-Explorer;läuft
`), 3*tag)
	for i := 1; i <= 64; i++ {
		file(fmt.Sprintf("share/Projekte/Protokolle/lauf-%03d.log", i),
			[]byte(fmt.Sprintf("Lauf %d\nok: %d Dateien geprüft\n", i, i*37)), time.Duration(65-i)*time.Hour)
	}
	file("share/Dokumente/Rechnung 2026-11.pdf", demoPDF("Rechnung / Invoice 2026-11"), 12*tag)
	file("share/Dokumente/Anleitung.pdf", demoPDF("AnaNAS Anleitung"), 40*tag)
	file("share/Dokumente/Brief.html", text(`
<!doctype html><title>Brief</title><script>alert("Dieses Skript darf nie laufen")</script><p>Hallo!</p>
`), 20*tag)
	file("share/Dokumente/Logo.svg", text(`
<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64"><script>alert(1)</script><circle cx="32" cy="32" r="28" fill="#e3b341"/></svg>
`), 20*tag)
	file("share/Dokumente/daten.json", text(`
{"name": "nas1", "modell": "DS218+", "ram_gb": 10, "shares": ["share", "photo", "music"]}
`), 6*tag)
	file("share/Dokumente/config.toml", text(`
[server]
https = ":5001"

[auth]
admin_groups = ["administrators"]
`), 30*tag)
	file("share/Bilder/Ananas.png", demoPNG(480, 320, 0), 4*tag)
	file("share/Bilder/Sonnenuntergang.png", demoPNG(640, 360, 1), 15*tag)
	file("share/Bilder/Wiese.png", demoPNG(400, 400, 2), 16*tag)
	file("share/Musik/Kammerton A.wav", demoWAV(440, 2), 50*tag)
	file("share/Nur lesen/Bitte nicht ändern.txt", text("Dieser Ordner ist schreibgeschützt.\nThis folder is read-only.\n"), 70*tag)
	file("share/#recycle/Projekte/Alter Entwurf.txt", text("Ein gelöschter Entwurf – im Papierkorb wiederzufinden.\n"), 1*tag)
	file("share/.versteckt", text("hidden file\n"), 3*tag)
	os.Symlink("Bilder", filepath.Join(dir, "share", "Verknüpfung zu Bilder"))
	os.Symlink("/etc", filepath.Join(dir, "share", "Ausbruch nach etc"))

	for i, n := range []string{"Strand", "Berge", "Hafen", "Altstadt", "Abendessen", "Rückfahrt"} {
		file(fmt.Sprintf("photo/2025/Urlaub/%02d %s.png", i+1, n), demoPNG(360+i*20, 240, i), time.Duration(200+i)*tag)
	}
	file("photo/2026/Garten.png", demoPNG(300, 300, 4), 60*tag)
	file("music/Testton 1 kHz.wav", demoWAV(1000, 1), 100*tag)
	file("video/LIESMICH.txt", text("Hier liegen sonst die Videos.\n"), 100*tag)
	file("docker/paperless/compose.yaml", text(`
services:
  paperless:
    image: ghcr.io/paperless-ngx/paperless-ngx:latest
    restart: unless-stopped
`), 25*tag)
	file("homeassistant-backup/backup-2026-11-29.tar", bytes.Repeat([]byte("HA"), 50000), 1*tag)
	file("home/Lebenslauf.txt", text("Persönlicher Ordner (Freigabe home).\n"), 80*tag)
	file("surveillance/LIESMICH.txt", text("Schreibgeschützte Freigabe.\n"), 90*tag)
	if len(failure) > 0 {
		return failure[0]
	}
	os.Chmod(filepath.Join(dir, "share", "Nur lesen"), 0o555)
	os.Chmod(filepath.Join(dir, "surveillance"), 0o555)
	return os.WriteFile(marker, []byte(now.Format(time.RFC3339)+"\n"), 0o644)
}

// demoPNG draws a soft gradient with a sun (variant v changes the colours).
func demoPNG(w, h, v int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	colors := [][2]color.RGBA{
		{{250, 214, 90, 255}, {64, 150, 90, 255}},
		{{240, 120, 70, 255}, {60, 40, 110, 255}},
		{{150, 210, 250, 255}, {80, 160, 70, 255}},
		{{120, 180, 230, 255}, {30, 70, 120, 255}},
		{{230, 230, 210, 255}, {170, 120, 80, 255}},
		{{200, 160, 230, 255}, {60, 60, 80, 255}},
	}
	a, b := colors[v%len(colors)][0], colors[v%len(colors)][1]
	mix := func(x, y uint8, t float64) uint8 { return uint8(float64(x)*(1-t) + float64(y)*t) }
	cx, cy, r := float64(w)*0.7, float64(h)*0.35, float64(min(w, h))*0.16
	for y := 0; y < h; y++ {
		t := float64(y) / float64(h)
		for x := 0; x < w; x++ {
			c := color.RGBA{mix(a.R, b.R, t), mix(a.G, b.G, t), mix(a.B, b.B, t), 255}
			if d := math.Hypot(float64(x)-cx, float64(y)-cy); d < r {
				c = color.RGBA{255, 244, 200, 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	return buf.Bytes()
}

// demoWAV: a sine tone, 8 kHz mono 16 bit.
func demoWAV(freq float64, sec int) []byte {
	const rate = 8000
	n := rate * sec
	var buf bytes.Buffer
	le := binary.LittleEndian
	buf.WriteString("RIFF")
	binary.Write(&buf, le, uint32(36+n*2))
	buf.WriteString("WAVEfmt ")
	for _, v := range []any{uint32(16), uint16(1), uint16(1), uint32(rate), uint32(rate * 2), uint16(2), uint16(16)} {
		binary.Write(&buf, le, v)
	}
	buf.WriteString("data")
	binary.Write(&buf, le, uint32(n*2))
	for i := 0; i < n; i++ {
		v := math.Sin(2*math.Pi*freq*float64(i)/rate) * 8000
		binary.Write(&buf, le, int16(v))
	}
	return buf.Bytes()
}

// demoPDF: one page with a line of text (offsets of the xref computed).
func demoPDF(title string) []byte {
	title = strings.NewReplacer("(", "", ")", "", "\\", "").Replace(title)
	content := fmt.Sprintf("BT /F1 24 Tf 72 720 Td (%s) Tj ET\nBT /F1 12 Tf 72 690 Td (AnaNAS demo document) Tj ET", pdfText(title))
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offs := make([]int, len(objects))
	for i, o := range objects {
		offs[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, x)
	return b.Bytes()
}

// pdfText maps the few non-ASCII letters to WinAnsi octal escapes.
func pdfText(s string) string {
	r := strings.NewReplacer("ä", `\344`, "ö", `\366`, "ü", `\374`, "Ä", `\304`, "Ö", `\326`, "Ü", `\334`, "ß", `\337`)
	return r.Replace(s)
}

// tenantDemoRoots: a tenant account sees only its own demo folder (the same rule as the helper,
// tenant.FileRoot), below <demo>/tenants/<id>, with a few sample files.
func (s *Source) tenantDemoRoots(dir, user string) (map[string]files.RootInfo, bool, error) {
	if !s.cfg.Tenants.Enabled {
		return nil, false, nil
	}
	svc, err := s.tenantService()
	if err != nil {
		return nil, false, err
	}
	st, err := svc.State()
	if err != nil {
		return nil, false, err
	}
	id, p, isTenant, err := tenant.FileRoot(st, filepath.Join(dir, "tenants"), user)
	if !isTenant {
		return nil, false, nil
	}
	if err != nil {
		return nil, true, err
	}
	if _, serr := os.Stat(p); serr != nil {
		_ = os.MkdirAll(filepath.Join(p, "Dokumente"), 0o755)
		_ = os.WriteFile(filepath.Join(p, "Willkommen.txt"), []byte("Dies ist der Bereich von "+id+".\n"), 0o644)
		_ = os.WriteFile(filepath.Join(p, "Dokumente", "Notizen.md"), []byte("# Notizen\n\nNur Mitglieder von "+id+" sehen diesen Ordner.\n"), 0o644)
	}
	return map[string]files.RootInfo{tenant.FileShare: {Path: p, Comment: id}}, true, nil
}
