package updater

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"
)

func writeFile(path string, data []byte, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".neu-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(mode)
	}
	// keep the owner of the file that is replaced
	if st, serr := os.Stat(path); serr == nil && os.Geteuid() == 0 {
		chownLike(f, st)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func writeJSON(path string, v any, mode os.FileMode) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(path, append(b, '\n'), mode)
}

// EventData is "data" of the event update.app.
type EventData struct {
	Name      string `json:"name"`
	Service   string `json:"service"`
	Image     string `json:"image"`
	Old       string `json:"old"`
	New       string `json:"new"`
	Published int64  `json:"published,omitempty"` // build date of the new image
	Auto      bool   `json:"auto"`
	Result    string `json:"result"` // ok | rolled_back | notify_only | error
	Text      string `json:"text"`
}

// Event is what POST /v1/events expects.
type Event struct {
	Kind string    `json:"kind"`
	Time int64     `json:"t"`
	Data EventData `json:"data"`
}

// legacyChronik is set once ananas-chronik answered 404 for /v1/events (old API);
// events then go the old way.
var legacyChronik atomic.Bool

// postEvent sends one event to ananas-chronik over its Unix socket.
func postEvent(ctx context.Context, socket string, e Event) error {
	e.Data.Result = currentValue(e.Data.Result)
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	c := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		}}}
	send := func(path string, body []byte) (int, string, error) {
		req, err := http.NewRequestWithContext(ctx, "POST", "http://unix"+path, bytes.NewReader(body))
		if err != nil {
			return 0, "", err
		}
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
		if err != nil {
			return 0, "", err
		}
		defer res.Body.Close()
		io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
		return res.StatusCode, res.Status, nil
	}
	if !legacyChronik.Load() {
		code, status, err := send("/v1/events", b)
		if err != nil {
			return err
		}
		if code < 300 {
			return nil
		}
		if code != http.StatusNotFound {
			return fmt.Errorf("chronik: %s", status)
		}
		legacyChronik.Store(true) // old service: fall back to the old path and keys
	}
	var tree any
	if err := json.Unmarshal(b, &tree); err != nil {
		return err
	}
	ob, err := json.Marshal(renameKeys(tree, oldKeys()))
	if err != nil {
		return err
	}
	code, status, err := send("/v1/ereignisse", ob)
	if err != nil {
		return err
	}
	if code >= 300 {
		return fmt.Errorf("chronik: %s", status)
	}
	return nil
}
