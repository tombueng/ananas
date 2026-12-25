// Package logs is the log centre (docs/admin/logs.md): one query over the system journal,
// Docker containers, the nginx logs and cron runs of hosted sites, sign-in events and the
// portal's change log, plus the health of the logs (journal size, big files, logrotate,
// Docker log driver) and the few settings that may be changed (journald limits, vacuum).
//
// Everything here is read-only except Manager (manage.go), which the root helper runs
// only while [logs] manage = true. Reading never takes a path or unit from the caller
// that is not on an allow-list (units from the configuration, containers from the
// Docker list, site log files from the hosting store, opened without following
// symlinks). Credentials in log lines are masked before they leave this package.
package logs

import (
	"fmt"
	"strconv"
	"strings"
)

const (
	// DefaultLimit and MaxLimit bound the entries of one answer.
	DefaultLimit = 500
	MaxLimit     = 5000
	// FileTailBytes is how much of the end of a log file is read.
	FileTailBytes = 4 << 20
	// MaxExportBytes bounds one export.
	MaxExportBytes = 20 << 20
	// scanCap bounds the lines read from one journald source per query.
	scanCap = 20000
	// maxSources bounds the sources of one query.
	maxSources = 40
	maxText    = 200
	maxMsg     = 4000
)

// Source identifiers (the part before the first ":" names the kind).
const (
	KindUnit      = "unit"      // unit:<name>        a systemd unit from the allow-list
	KindKernel    = "kernel"    // kernel             journalctl -k
	KindContainer = "container" // container:<name>   docker logs
	KindSite      = "site"      // site:<id>:access|error|cron
	KindAuth      = "auth"      // auth               sign-ins (ssh, portal, samba)
	KindAudit     = "audit"     // audit              the portal's change log
)

// Entry is one log line.
type Entry struct {
	T     int64     `json:"t"`   // unix milliseconds
	Src   string    `json:"src"` // source identifier
	P     int       `json:"p"`   // syslog priority 0 (emerg) .. 7 (debug)
	Ident string    `json:"ident,omitempty"`
	PID   string    `json:"pid,omitempty"`
	Msg   string    `json:"msg"`
	Auth  *AuthInfo `json:"auth,omitempty"`
}

// AuthInfo is the structured part of a sign-in entry.
type AuthInfo struct {
	Via    string `json:"via"` // ssh, portal, samba
	Method string `json:"method,omitempty"`
	OK     bool   `json:"ok"`
	User   string `json:"user,omitempty"`
	IP     string `json:"ip,omitempty"`
}

// Query selects entries. Zero values mean "no restriction".
type Query struct {
	Sources []string `json:"sources"`
	Since   int64    `json:"since,omitempty"` // unix ms, inclusive
	Until   int64    `json:"until,omitempty"` // unix ms, inclusive
	// Level is error (priority <= 3), warning (<= 4), info (<= 6) or debug / "" (all).
	Level string `json:"level,omitempty"`
	// Text is a case-insensitive substring of the (masked) message and the identifier.
	Text  string `json:"text,omitempty"`
	Limit int    `json:"limit,omitempty"`
	// Before: the page of older entries than this cursor. After: entries newer than this cursor
	// (the first Limit of them; "live follow"). Both come from an earlier answer.
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
	// Boot restricts journal sources to one boot: "" all, "0" the current one, "-1" the previous.
	Boot string `json:"boot,omitempty"`
}

// Warn is a problem with one source; the others are still answered.
type Warn struct {
	Src  string `json:"src"`
	Code string `json:"code"` // unavailable, scan_limit, tail_only, denied
	Msg  string `json:"msg,omitempty"`
}

// Result is the answer to a Query: entries oldest first.
type Result struct {
	Entries []Entry `json:"entries"`
	// Older is the cursor of the next older page ("" = nothing older matched).
	Older string `json:"older,omitempty"`
	// Last is the cursor of the newest entry returned (the After of the next poll).
	Last     string `json:"last,omitempty"`
	Warnings []Warn `json:"warnings"`
}

// Limits of the filter values.
var levelMax = map[string]int{"error": 3, "warning": 4, "info": 6, "debug": 7, "": 7}

// MaxPriority returns the highest syslog priority number a level lets through.
func MaxPriority(level string) (int, bool) {
	p, ok := levelMax[level]
	return p, ok
}

var bootValues = map[string]bool{"": true, "0": true, "-1": true, "-2": true}

// cursor is a position in the sorted stream: the time and the index among the matching
// entries of the same millisecond.
type cursor struct {
	t int64
	k int
}

func (c cursor) String() string { return fmt.Sprintf("%d:%d", c.t, c.k) }

func parseCursor(s string) (cursor, bool, error) {
	if s == "" {
		return cursor{}, false, nil
	}
	a, b, ok := strings.Cut(s, ":")
	if !ok {
		return cursor{}, false, fmt.Errorf("bad cursor")
	}
	t, err1 := strconv.ParseInt(a, 10, 64)
	k, err2 := strconv.Atoi(b)
	if err1 != nil || err2 != nil || t < 0 || k < 0 {
		return cursor{}, false, fmt.Errorf("bad cursor")
	}
	return cursor{t, k}, true, nil
}

func (c cursor) less(o cursor) bool { return c.t < o.t || (c.t == o.t && c.k < o.k) }
