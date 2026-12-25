package store

import (
	"database/sql"
	"fmt"
	"log"
	"strings"
)

// Old German series and event kind names are stored in the database, so Open
// renames them once (idempotent); the API's deprecated aliases map old clients.

var seriesSuffixes = map[string]string{
	"belegt": "used", "frei": "free", // fs.<name>.belegt|frei
}

var backupSeriesSuffixes = map[string]string{
	"neu_b": "new_b", "hochgeladen_b": "uploaded_b", "gesamt_b": "total_b", "dauer_s": "duration_s",
}

// CanonicalSeries returns the current name of a series (old names are mapped).
func CanonicalSeries(name string) string {
	switch {
	case name == "sys.mem_belegt":
		return "sys.mem_used"
	case strings.HasPrefix(name, "fs."):
		if i := strings.LastIndexByte(name, '.'); i > 2 {
			if n, ok := seriesSuffixes[name[i+1:]]; ok {
				return name[:i+1] + n
			}
		}
	case strings.HasPrefix(name, "sicherung."):
		rest := strings.TrimPrefix(name, "sicherung.")
		if i := strings.LastIndexByte(rest, '.'); i > 0 {
			if n, ok := backupSeriesSuffixes[rest[i+1:]]; ok {
				return "backup." + rest[:i+1] + n
			}
		}
	}
	return name
}

// CanonicalKind returns the current name of an event kind.
func CanonicalKind(kind string) string {
	switch kind {
	case "sicherung.lauf":
		return "backup.run"
	case "update.paket":
		return "update.package"
	}
	return kind
}

// migrateNames renames stored series and event kinds. When the new series
// exists already (a collector wrote it before the migration ran), the points
// of the old one are merged into it.
func migrateNames(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.Query("SELECT id,name FROM serien")
	if err != nil {
		return err
	}
	type pair struct {
		id       int64
		old, new string
	}
	var todo []pair
	for rows.Next() {
		var p pair
		if err := rows.Scan(&p.id, &p.old); err != nil {
			rows.Close()
			return err
		}
		if p.new = CanonicalSeries(p.old); p.new != p.old {
			todo = append(todo, p)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	merged := 0
	for _, p := range todo {
		var target int64
		err := tx.QueryRow("SELECT id FROM serien WHERE name=?", p.new).Scan(&target)
		if err == sql.ErrNoRows {
			if _, err := tx.Exec("UPDATE serien SET name=? WHERE id=?", p.new, p.id); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		for _, q := range []string{
			"INSERT OR IGNORE INTO roh(serie,t,wert) SELECT ?1,t,wert FROM roh WHERE serie=?2",
			`INSERT INTO dicht(serie,t,n,summe,max) SELECT ?1,t,n,summe,max FROM dicht WHERE serie=?2 AND true
				ON CONFLICT(serie,t) DO UPDATE SET n=n+excluded.n, summe=summe+excluded.summe, max=max(max,excluded.max)`,
			`UPDATE serien SET erste=min(erste,(SELECT erste FROM serien WHERE id=?2)),
				letzte=max(letzte,(SELECT letzte FROM serien WHERE id=?2)) WHERE id=?1`,
			"DELETE FROM roh WHERE serie=?2", "DELETE FROM dicht WHERE serie=?2", "DELETE FROM serien WHERE id=?2",
		} {
			if _, err := tx.Exec(q, target, p.id); err != nil {
				return fmt.Errorf("merge %s into %s: %w", p.old, p.new, err)
			}
		}
		merged++
	}
	events := 0
	for _, k := range [][2]string{{"sicherung.lauf", "backup.run"}, {"update.paket", "update.package"}} {
		r, err := tx.Exec("UPDATE ereignisse SET art=? WHERE art=?", k[1], k[0])
		if err != nil {
			return err
		}
		n, _ := r.RowsAffected()
		events += int(n)
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if len(todo) > 0 || events > 0 {
		log.Printf("migrated names: %d series renamed (%d merged), %d events", len(todo), merged, events)
	}
	return nil
}
