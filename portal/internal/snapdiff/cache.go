package snapdiff

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Cache keeps results on disk (snapshots are immutable, so never recomputed). Per pair:
// <from>__<to>.json (summary) and <from>__<to>.items.json (lists, written first so a
// summary always has its lists). Files are 0600 in a 0700 folder, replaced atomically.
type Cache struct{ Dir string }

func key(from, to string) string { return from + "__" + to }

func (c Cache) path(from, to string, items bool) string {
	n := key(from, to) + ".json"
	if items {
		n = key(from, to) + ".items.json"
	}
	return filepath.Join(c.Dir, n)
}

func (c Cache) write(p string, v any) error {
	if err := os.MkdirAll(c.Dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(c.Dir, ".tmp-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	bw := bufio.NewWriter(f)
	err = json.NewEncoder(bw).Encode(v)
	if err == nil {
		err = bw.Flush()
	}
	if err == nil {
		err = f.Chmod(0o600)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, p)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// Save stores a result.
func (c Cache) Save(r Result, now time.Time) error {
	r.Summary.Computed = now.Unix()
	if err := c.write(c.path(r.Summary.From, r.Summary.To, true), r.Stored); err != nil {
		return err
	}
	return c.write(c.path(r.Summary.From, r.Summary.To, false), r.Summary)
}

// ErrMissing: no (usable) result stored.
var ErrMissing = errors.New("no stored result")

func readJSON(p string, v any) error {
	f, err := os.Open(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ErrMissing
		}
		return err
	}
	defer f.Close()
	return json.NewDecoder(io.LimitReader(f, 64<<20)).Decode(v)
}

// LoadSummary reads the summary of a pair. A result of an older format counts as missing.
func (c Cache) LoadSummary(from, to string) (Summary, error) {
	var s Summary
	if err := readJSON(c.path(from, to, false), &s); err != nil {
		return s, err
	}
	if s.Version != Version || s.From != from || s.To != to {
		return Summary{}, ErrMissing
	}
	return s, nil
}

// LoadStored reads the lists of a pair.
func (c Cache) LoadStored(from, to string) (Stored, error) {
	var s Stored
	err := readJSON(c.path(from, to, true), &s)
	return s, err
}

// Prune deletes results of pairs that are not in valid (keys from Key) and
// leftovers of interrupted writes. It returns how many files it removed.
func (c Cache) Prune(valid map[string]bool, now time.Time) int {
	ents, err := os.ReadDir(c.Dir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range ents {
		name := e.Name()
		drop := false
		switch {
		case strings.HasPrefix(name, ".tmp-"):
			if fi, err := e.Info(); err == nil && now.Sub(fi.ModTime()) > time.Hour {
				drop = true
			}
		case strings.HasSuffix(name, ".items.json"):
			drop = !valid[strings.TrimSuffix(name, ".items.json")]
		case strings.HasSuffix(name, ".json"):
			drop = !valid[strings.TrimSuffix(name, ".json")]
		}
		if drop && os.Remove(filepath.Join(c.Dir, name)) == nil {
			n++
		}
	}
	return n
}

// Key is the cache key of a pair.
func Key(from, to string) string { return key(from, to) }
