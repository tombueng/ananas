package model

// Anmelderegel says from where a user may sign in to the portal (and the apps).
// Erlaubt holds origin classes ("lan", "tunnel", "internet"); Ausnahmen are fixed
// addresses or CIDR networks accepted whatever their class. nil = from everywhere.
type LoginRule struct {
	Allowed    []string `json:"allowed"`
	Exceptions []string `json:"exceptions"`
}

// HerkunftEvent is an audit entry about the origin rule: a refused sign-in
// ("abgelehnt"), a session ended because the address changed ("sitzung_beendet").
type OriginEvent struct {
	Action string `json:"action"`
	User   string `json:"user,omitempty"`
	IP     string `json:"ip,omitempty"`
	Class  string `json:"class,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// NormLevel maps the legacy level names (nur_sicherung, portal_und_apps, alles)
// to the current ones; other values pass through.
func NormLevel(s string) string {
	switch s {
	case "nur_sicherung":
		return LevelOnlyBackup
	case "portal_und_apps":
		return LevelPortalAndApps
	case "alles":
		return LevelEverything
	}
	return s
}

// Tunnel exposure levels (package tunnelzugang).
const (
	LevelOnlyBackup    = "backup_only"
	LevelPortalAndApps = "portal_and_apps"
	LevelEverything    = "all"
)

// TunnelAusstehend is a change of the tunnel exposure waiting for confirmation.
type TunnelPending struct {
	ID       string `json:"id"`
	Fresh    string `json:"new"`
	Alt      string `json:"old"`
	From     string `json:"from"`
	Class    string `json:"class"` // class of the browser that applied it ("tunnel": confirm from the tunnel)
	Created  int64  `json:"created"`
	Deadline int64  `json:"deadline"`
}

// TunnelStand is the state of the tunnel exposure.
type TunnelStand struct {
	Available bool `json:"available"`
	// Zustand: "ok", "not_prepared" (the firewall lacks the chain; Vorbereitbar
	// says whether the portal can add it), "off" (not configured), "error".
	State      string `json:"state"`
	Preparable bool   `json:"preparable,omitempty"`
	// Technik is the raw message for the "technical details" fold-out.
	Technology string `json:"technology,omitempty"`
	Failure    string `json:"error,omitempty"`
	Level      string `json:"level"`
	File       string `json:"file"`
	Table      string `json:"table"`
	Chain      string `json:"chain"`
	Peer       string `json:"peer,omitempty"`
	// ports the levels open (portal and app ports from the configuration)
	PortalPorts  []int          `json:"portal_ports"`
	AppPorts     []int          `json:"app_ports"`
	BlockedPorts []int          `json:"blocked_ports"`
	Confirm      int            `json:"confirm_seconds"`
	Pending      *TunnelPending `json:"pending,omitempty"`
	// Regeln: the rules of each level as text (for the explanation and the preview)
	Rules map[string]string `json:"rules,omitempty"`
}

// TunnelAnwenden is the answer to applying a level.
type TunnelApply struct {
	Pending TunnelPending `json:"pending"`
	Token   string        `json:"token"`
	Rules   string        `json:"rules"`
}

// TunnelVorschau is the answer to a preview (nothing is changed).
type TunnelPreview struct {
	Level   string   `json:"level"`
	Rules   string   `json:"rules"`
	Warning []string `json:"warnings"`
	Seconds int      `json:"confirm_seconds"`
}

// TunnelVorbereitet is the answer to "Firewall vorbereiten".
type TunnelPrepared struct {
	Changed bool   `json:"changed"` // the firewall file was patched
	Loaded  bool   `json:"loaded"`  // the firewall was loaded
	Backup  string `json:"backup,omitempty"`
}
