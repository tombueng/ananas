package updater

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeMarker(t *testing.T, folder, name, body string) {
	t.Helper()
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestMarkerNewAndOldName(t *testing.T) {
	apps := t.TempDir()
	writeMarker(t, filepath.Join(apps, "newapp"), markerFile, `{"id":"newapp","image":"a:1"}`)
	writeMarker(t, filepath.Join(apps, "oldapp"), markerFileLegacy, `{"id":"oldapp","image":"b:1"}`)
	writeMarker(t, filepath.Join(apps, "both"), markerFile, `{"id":"both","image":"c:1"}`)
	writeMarker(t, filepath.Join(apps, "both"), markerFileLegacy, `{"id":"both","image":"c:1"}`)
	writeMarker(t, filepath.Join(apps, "gone"), markerFile, `{"id":"gone","removed":true}`)
	got := strings.Join(catalogApps(apps), ",")
	if got != "both,newapp,oldapp" {
		t.Errorf("catalogApps = %q", got)
	}
	// the new image goes into every marker that exists, so portal and tool stay in step
	setMarkerImage(filepath.Join(apps, "both"), "c:2")
	for _, n := range []string{markerFile, markerFileLegacy} {
		b, _ := os.ReadFile(filepath.Join(apps, "both", n))
		if !strings.Contains(string(b), `"c:2"`) {
			t.Errorf("%s not updated: %s", n, b)
		}
	}
	setMarkerImage(filepath.Join(apps, "oldapp"), "b:2")
	if _, err := os.Stat(filepath.Join(apps, "oldapp", markerFile)); err == nil {
		t.Error("a new marker must not be created by the tool")
	}
}

func TestStateAndJournalOldFileNames(t *testing.T) {
	e := setup(t)
	os.MkdirAll(filepath.Dir(e.u.path(stateFileLegacy)), 0o700)
	os.WriteFile(e.u.path(stateFileLegacy), []byte(`{"gesperrt":{"x/y":"t"}}`), 0o600)
	unlock, err := e.u.lock()
	if err != nil {
		t.Fatal(err)
	}
	if e.u.persist.Blocked["x/y"] != "t" {
		t.Errorf("old state file not read: %+v", e.u.persist)
	}
	unlock()
	e.u.save() // writes the new name
	if _, err := os.Stat(e.u.path(stateFile)); err != nil {
		t.Error(err)
	}
	// an old journal counts as an interrupted update
	os.WriteFile(e.u.path(journalFileLegacy), []byte(`{"phase":"rueckfall"}`), 0o600)
	if _, err := e.u.journalStat(); err != nil {
		t.Error("old journal name not seen")
	}
	e.u.clearJournal()
	if _, err := e.u.journalStat(); err == nil {
		t.Error("journal not cleared")
	}
}

func TestPostEventFallsBackToOldChronik(t *testing.T) {
	legacyChronik.Store(false)
	defer legacyChronik.Store(false)
	sock := filepath.Join(t.TempDir(), "api.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	var oldBody map[string]any
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.URL.Path == "/v1/events" {
			http.Error(w, `{"fehler":"unbekannter Aufruf"}`, 404)
			return
		}
		json.NewDecoder(r.Body).Decode(&oldBody)
		w.Write([]byte(`{"ok":true}`))
	})}
	go srv.Serve(l)
	defer srv.Close()
	ev := Event{Kind: "update.app", Time: 5, Data: EventData{Name: "a", Service: "web", Old: "1", New: "2", Result: "nur_gemeldet", Published: 9}}
	for i := 0; i < 2; i++ {
		if err := postEvent(context.Background(), sock, ev); err != nil {
			t.Fatal(err)
		}
	}
	// the first call tried the new path, later calls go straight to the old one
	if strings.Join(paths, " ") != "/v1/events /v1/ereignisse /v1/ereignisse" {
		t.Errorf("paths: %v", paths)
	}
	d, _ := oldBody["daten"].(map[string]any)
	if oldBody["art"] != "update.app" || d["dienst"] != "web" || d["alt"] != "1" || d["neu"] != "2" || d["ergebnis"] != ResultReported || d["veroeffentlicht"] == nil {
		t.Errorf("old body: %v", oldBody)
	}
}

func TestPostEventNewChronik(t *testing.T) {
	legacyChronik.Store(false)
	sock := filepath.Join(t.TempDir(), "api.sock")
	l, _ := net.Listen("unix", sock)
	var body map[string]any
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/events" {
			http.Error(w, "no", 404)
			return
		}
		json.NewDecoder(r.Body).Decode(&body)
	})}
	go srv.Serve(l)
	defer srv.Close()
	if err := postEvent(context.Background(), sock, Event{Kind: "update.app", Data: EventData{Service: "web", Result: ResultError}}); err != nil {
		t.Fatal(err)
	}
	d, _ := body["data"].(map[string]any)
	if body["kind"] != "update.app" || d["service"] != "web" || d["result"] != "error" {
		t.Errorf("body: %v", body)
	}
}
