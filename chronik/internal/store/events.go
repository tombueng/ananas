package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

// MaxEventsBytes bounds the event data one Events call returns (the newest are kept).
const MaxEventsBytes = 2 << 20

// Event is something that happened at a point in time.
type Event struct {
	ID   int64           `json:"id"`
	T    int64           `json:"t"`
	Kind string          `json:"kind"`
	Data json.RawMessage `json:"data"`
}

// Event stores an event. With a non-empty key the same
// event is stored only once (new = false the second time).
func (s *Store) Event(t int64, kind string, data json.RawMessage, key string) (id int64, new bool, err error) {
	s.write.Lock()
	defer s.write.Unlock()
	var k any
	if key != "" {
		k = key
	}
	if len(data) == 0 {
		data = json.RawMessage("{}")
	}
	r, err := s.db.Exec("INSERT OR IGNORE INTO ereignisse(t,art,daten,schluessel) VALUES(?,?,?,?)", t, kind, string(data), k)
	if err != nil {
		return 0, false, err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return 0, false, nil
	}
	id, err = r.LastInsertId()
	return id, true, err
}

// Events returns the newest first. prefix filters the beginning of kind.
func (s *Store) Events(prefix string, from, to int64, limit int) ([]Event, error) {
	q := "SELECT id,t,art,daten FROM ereignisse WHERE t>=? AND t<=?"
	args := []any{from, to}
	if prefix != "" {
		// a range search uses the index (names are ASCII)
		q += " AND art>=? AND art<?"
		args = append(args, prefix, prefix+"\x7f")
	}
	q += " ORDER BY t DESC, id DESC LIMIT ?"
	args = append(args, limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Event{}
	size := 0
	for rows.Next() {
		var e Event
		var d string
		if err := rows.Scan(&e.ID, &e.T, &e.Kind, &d); err != nil {
			return nil, err
		}
		// 1000 events of 16 KiB would not fit into the memory budget of the service
		if size += len(d); size > MaxEventsBytes && len(out) > 0 {
			break
		}
		e.Data = json.RawMessage(d)
		out = append(out, e)
	}
	return out, rows.Err()
}

// EventsSince counts the events with this prefix from t on.
func (s *Store) EventsSince(prefix string, t int64) (n int, err error) {
	err = s.db.QueryRow("SELECT count(*) FROM ereignisse WHERE art>=? AND art<? AND t>=?",
		prefix, prefix+"\x7f", t).Scan(&n)
	return
}

// Remember stores a small value (settings, read positions).
func (s *Store) Remember(k, v string) error {
	s.write.Lock()
	defer s.write.Unlock()
	_, err := s.db.Exec("INSERT INTO werte(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v", k, v)
	return err
}

// Remembered reads a value stored with Remember ("" = none).
func (s *Store) Remembered(k string) string {
	var v string
	_ = s.db.QueryRow("SELECT v FROM werte WHERE k=?", k).Scan(&v)
	return v
}

// Token describes the access of a foreign app.
type Token struct {
	Name     string `json:"name"`
	Created  int64  `json:"created"`
	LastSeen int64  `json:"last_seen"`
}

// ErrPresent: the name exists already.
var ErrPresent = errors.New("token exists already")

// TokenNew stores the hash of a new token.
func (s *Store) TokenNew(name, hash string) error {
	s.write.Lock()
	defer s.write.Unlock()
	_, err := s.db.Exec("INSERT INTO tokens(name,hash,erstellt) VALUES(?,?,?)", name, hash, s.Now().Unix())
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		return ErrPresent
	}
	return err
}

// Tokens lists the accesses (without hashes).
func (s *Store) Tokens() ([]Token, error) {
	rows, err := s.db.Query("SELECT name,erstellt,zuletzt FROM tokens ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Token{}
	for rows.Next() {
		var t Token
		if err := rows.Scan(&t.Name, &t.Created, &t.LastSeen); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// TokenDelete removes an access; ok = false when it did not exist.
func (s *Store) TokenDelete(name string) (bool, error) {
	s.write.Lock()
	defer s.write.Unlock()
	r, err := s.db.Exec("DELETE FROM tokens WHERE name=?", name)
	if err != nil {
		return false, err
	}
	n, _ := r.RowsAffected()
	return n > 0, nil
}

// TokenName finds the app of a hash and notes the use (at most
// hourly, to avoid writing all the time).
func (s *Store) TokenName(hash string) (string, error) {
	var name string
	var lastSeen int64
	err := s.db.QueryRow("SELECT name,zuletzt FROM tokens WHERE hash=?", hash).Scan(&name, &lastSeen)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if now := s.Now().Unix(); now-lastSeen >= 3600 {
		s.write.Lock()
		_, _ = s.db.Exec("UPDATE tokens SET zuletzt=? WHERE name=?", now, name)
		s.write.Unlock()
	}
	return name, nil
}
