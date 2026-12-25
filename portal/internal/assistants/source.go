package assistants

import (
	"context"

	"nasportal/internal/model"
)

// Source: what the assistant pages need. Live (internal/source)
// asks the root helper for this, demo mode (internal/mock) simulates it.
// The context carries the acting user (priv.WithActor).
type Source interface {
	Certificates(ctx context.Context) (Overview, error)
	// RenewCertificate starts `certbot renew` as a background job.
	CertificateRenew(ctx context.Context, name string, enforce bool) (model.JobRef, error)
	// InstallCertificate makes a checked certificate the portal certificate.
	CertificateInstall(ctx context.Context, cert, key string) (Installed, error)
	// WatchCertificates adds files to nasmelder [checks.certificates].
	CertificatesWatch(ctx context.Context, files []string) error
	DNSCheck(ctx context.Context, name, target string) DNSCheck

	PortForwards(ctx context.Context) PortForwards
	// PortForwardsManaged: the wanted forwards (configuration) against the
	// router, plus the DDNS check. Read only.
	PortForwardsManaged(ctx context.Context) ManagedOverview
	// PortForwardSwitch switches one configured forward on/off and/or sets its end date.
	PortForwardSwitch(ctx context.Context, req SwitchRequest) (ManagedOverview, error)
	// PortForwardRenew renews the lease of one wanted forward.
	PortForwardRenew(ctx context.Context, name string) (ManagedOverview, error)
	BackupPartner(ctx context.Context) (Partner, error)

	Settings(ctx context.Context) Settings
	Timezones(ctx context.Context) []string
	// SetUI changes [ui] title or [ui] language of the portal configuration.
	UISet(ctx context.Context, key, value string) (Changed, error)
	TimezoneSet(ctx context.Context, zone string) error
	RestartTimeSet(ctx context.Context, hhmm string) error
}

// Installed: result of InstallCertificate.
type Installed struct {
	File       string `json:"file"`
	Key        string `json:"key"`
	Backup     string `json:"backup,omitempty"` // directory of the old files
	Restart    bool   `json:"restart"`          // portal restarts within a few seconds
	LEDeployed bool   `json:"le_deployed"`      // Let's Encrypt overwrites it at the next renewal
}

// Changed: result of a configuration change.
type Changed struct {
	File    string `json:"file"`
	Backup  string `json:"backup,omitempty"`
	Restart bool   `json:"restart"`
}

// Settings: current values for the initial setup.
type Settings struct {
	Title    string  `json:"title"`
	Language string  `json:"language"`
	Hostname string  `json:"hostname"`
	Timezone string  `json:"timezone"`
	Restart  Restart `json:"restart"`
}
