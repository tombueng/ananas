package tenant

import (
	"sort"
	"strings"
	"time"

	"nasportal/internal/model"
)

// Activity is one line of the activity view of a tenant: what happened, who did it and
// when. It is derived from the audit log; the raw parameters never leave this package
// (secrets are already masked when the entry is written, and only names are copied here).
type Activity struct {
	Time   string `json:"time"`
	User   string `json:"user"`
	Kind   string `json:"kind"`   // see ActivityKinds
	Action string `json:"action"` // the operation, e.g. user.create, site.create, file.delete
	Target string `json:"target,omitempty"`
	Result string `json:"result"` // ok, error
	Error  string `json:"error,omitempty"`
	// Device: done by the administration of the device while it acted in the tenant (User is empty then
	// in the view of a tenant administrator).
	Device bool `json:"device,omitempty"`
}

// ActivityKinds are the values of the filter "kind".
var ActivityKinds = []string{"users", "sites", "files", "tenant", "access", "account", "other"}

// ActivityFilter selects entries.
type ActivityFilter struct {
	// Tenant: only entries of this tenant. AllTenants: entries of every tenant (never device-level ones).
	Tenant     string
	AllTenants bool
	User       string // the full account name, "" = all
	Kind       string // "" = all
	From, To   time.Time
	// Hide the name of a device administrator who acted in the tenant (the view of a tenant administrator).
	Hide bool
}

func innerMap(p map[string]any, key string) map[string]any {
	m, _ := p[key].(map[string]any)
	return m
}

func str(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

// ActivityOf classifies one audit entry. ok is false for entries that are no activity of a tenant.
func ActivityOf(e model.AuditEntry) (Activity, bool) {
	if e.Tenant == "" {
		return Activity{}, false
	}
	a := Activity{Time: e.Time, User: e.User, Action: e.Action, Result: e.Result, Error: e.Error, Device: e.ActingAs != ""}
	switch act := e.Action; {
	case act == "tenant.apply":
		in := innerMap(e.Params, "tenant")
		a.Action, a.Target = str(in, "action"), str(in, "name")
		a.Kind = "users"
		if strings.HasPrefix(a.Action, "tenant.") {
			a.Kind = "tenant"
		}
	case act == "tenant.enter" || act == "tenant.leave":
		a.Kind = "access"
	case strings.HasPrefix(act, "hosting."):
		a.Kind = "sites"
		in := innerMap(e.Params, "hosting")
		if v := str(in, "action"); v != "" {
			a.Action = v
		}
		a.Target = str(in, "id")
		if d := str(in, "domain"); d != "" {
			a.Target += " " + d
		}
	case strings.HasPrefix(act, "file."):
		a.Kind = "files"
		switch {
		case str(e.Params, "path") != "" && str(e.Params, "name") != "":
			a.Target = str(e.Params, "path") + "/" + str(e.Params, "name")
		case str(e.Params, "name") != "":
			a.Target = str(e.Params, "name")
		case str(e.Params, "paths") != "":
			a.Target = str(e.Params, "paths")
		default:
			a.Target = str(e.Params, "path")
		}
	case strings.HasPrefix(act, "totp") || strings.HasPrefix(act, "passkey") || strings.HasPrefix(act, "auth") || strings.HasPrefix(act, "login"):
		a.Kind = "account"
	default:
		a.Kind = "other"
	}
	return a, true
}

// Activities filters the audit entries (oldest first, as the log is) and returns the
// newest first, plus the distinct accounts that appear (for the filter).
func Activities(entries []model.AuditEntry, f ActivityFilter) (out []Activity, users []string) {
	out = []Activity{}
	seen := map[string]bool{}
	for _, e := range entries {
		a, ok := ActivityOf(e)
		if !ok {
			continue
		}
		if !f.AllTenants && e.Tenant != f.Tenant {
			continue
		}
		if f.Hide && a.Device {
			a.User = "" // decided before the filter: the name cannot be probed with it
		}
		if f.Kind != "" && a.Kind != f.Kind {
			continue
		}
		if f.User != "" && a.User != f.User {
			continue
		}
		if !f.From.IsZero() || !f.To.IsZero() {
			ts, err := time.Parse(time.RFC3339, a.Time)
			if err != nil || (!f.From.IsZero() && ts.Before(f.From)) || (!f.To.IsZero() && ts.After(f.To)) {
				continue
			}
		}
		if a.User != "" && !seen[a.User] {
			seen[a.User] = true
			users = append(users, a.User)
		}
		out = append(out, a)
	}
	sort.Strings(users)
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	if users == nil {
		users = []string{}
	}
	return out, users
}
