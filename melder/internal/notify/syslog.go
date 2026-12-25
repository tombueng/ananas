package notify

import (
	"context"
	"fmt"
	"log/syslog"
	"strings"
	"sync"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
)

var facilities = map[string]syslog.Priority{
	"kern": syslog.LOG_KERN, "user": syslog.LOG_USER, "mail": syslog.LOG_MAIL, "daemon": syslog.LOG_DAEMON,
	"auth": syslog.LOG_AUTH, "syslog": syslog.LOG_SYSLOG, "lpr": syslog.LOG_LPR, "news": syslog.LOG_NEWS,
	"uucp": syslog.LOG_UUCP, "cron": syslog.LOG_CRON, "authpriv": syslog.LOG_AUTHPRIV, "ftp": syslog.LOG_FTP,
	"local0": syslog.LOG_LOCAL0, "local1": syslog.LOG_LOCAL1, "local2": syslog.LOG_LOCAL2, "local3": syslog.LOG_LOCAL3,
	"local4": syslog.LOG_LOCAL4, "local5": syslog.LOG_LOCAL5, "local6": syslog.LOG_LOCAL6, "local7": syslog.LOG_LOCAL7,
}

// logWriter is the part of *syslog.Writer used here (replaceable in tests).
type logWriter interface {
	Crit(string) error
	Warning(string) error
	Info(string) error
	Notice(string) error
	Close() error
}

// Syslog writes messages to the system log. With the local socket journald
// takes over the priority (journalctl -p crit).
type Syslog struct {
	Cfg config.Syslog
	// Dial opens the connection (default: log/syslog); tests replace it.
	Dial func(network, addr string, prio syslog.Priority, tag string) (logWriter, error)

	mu sync.Mutex
	w  logWriter
}

func (*Syslog) Name() string { return "syslog" }

func (s *Syslog) writer() (logWriter, error) {
	if s.w != nil {
		return s.w, nil
	}
	fac, ok := facilities[s.Cfg.Facility]
	if !ok {
		return nil, fmt.Errorf("unknown syslog facility %q", s.Cfg.Facility)
	}
	dial := s.Dial
	if dial == nil {
		dial = func(n, a string, p syslog.Priority, t string) (logWriter, error) { return syslog.Dial(n, a, p, t) }
	}
	w, err := dial(s.Cfg.Network, s.Cfg.Address, fac|syslog.LOG_INFO, s.Cfg.Tag)
	if err != nil {
		return nil, err
	}
	s.w = w
	return w, nil
}

// syslogMax keeps a line well below the 1024 byte limit of classic syslog over UDP.
const syslogMax = 900

func (s *Syslog) Send(_ context.Context, host string, m Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, err := s.writer()
	if err != nil {
		return err
	}
	line := m.Title
	if m.Check != "" {
		line = "[" + m.Check + "] " + line
	}
	if body := strings.Join(strings.Fields(m.Body), " "); body != "" {
		line += ": " + body
	}
	line = "severity=" + m.Level.String() + " " + truncate(line, syslogMax)
	switch m.Level {
	case model.Critical:
		err = w.Crit(line)
	case model.Warn:
		err = w.Warning(line)
	case model.Info:
		err = w.Info(line)
	default:
		err = w.Notice(line)
	}
	if err != nil { // drop the connection, reconnect next time
		_ = w.Close()
		s.w = nil
	}
	return err
}
