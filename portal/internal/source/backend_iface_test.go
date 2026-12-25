package source

import (
	"context"

	"nasportal/internal/hosting"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

// The server asserts on these optional backends at run time; if the live
// source does not implement one, the routes silently answer 503.
var (
	_ priv.AccessBackend               = (*Live)(nil)
	_ priv.AppProgressBackend          = (*Live)(nil)
	_ priv.AutoUpdateBackend           = (*Live)(nil)
	_ priv.BackupBackend               = (*Live)(nil)
	_ priv.CloudBackupBackend          = (*Live)(nil)
	_ priv.CatalogCustomizationBackend = (*Live)(nil)
	_ priv.CloudSyncBackend            = (*Live)(nil)
	_ priv.FileBackend                 = (*Live)(nil)
	_ priv.GatewayBackend              = (*Live)(nil)
	_ priv.GuardBackend                = (*Live)(nil)
	_ priv.HostingBackend              = (*Live)(nil)
	_ priv.LogsBackend                 = (*Live)(nil)
	_ priv.MailBackend                 = (*Live)(nil)
	_ priv.MemoryBackend               = (*Live)(nil)
	_ priv.OIDCClientBackend           = (*Live)(nil)
	_ priv.PowerBackend                = (*Live)(nil)
	_ priv.ProcessBackend              = (*Live)(nil)
	_ priv.ProtectionBackend           = (*Live)(nil)
	_ priv.QuotaBackend                = (*Live)(nil)
	_ priv.SFTPBackend                 = (*Live)(nil)
	_ priv.SnapdiffBackend             = (*Live)(nil)
	_ priv.StorageAssistBackend        = (*Live)(nil)
	_ priv.StorageManagerBackend       = (*Live)(nil)
	_ priv.TenantBackend               = (*Live)(nil)
	_ priv.TunnelBackend               = (*Live)(nil)
	_ priv.VMSnapBackend               = (*Live)(nil)
)

// The live source must implement the domain assistant and cron history
// backends (priv.HostingBackend); a missing method would turn into a 503.
var _ interface {
	HostingDomainCheck(ctx context.Context, id, domain string) (hosting.DomainReport, error)
	HostingDomainCertificate(ctx context.Context, r hosting.Request) (model.JobRef, error)
	HostingCronRuns(ctx context.Context, id string) ([]hosting.CronRun, error)
} = (*Live)(nil)

// Databases and SFTP: a missing priv.HostingBackend method on the live source
// would turn into a 503 for every websites route.
var _ interface {
	HostingDBStatus(ctx context.Context, id string) (hosting.DBStatus, error)
	HostingDBReveal(ctx context.Context, id, db string) (hosting.DBCredentials, error)
	HostingSFTPStatus(ctx context.Context, id string) (hosting.SFTPStatus, error)
	HostingSFTPLog(ctx context.Context, id string) ([]hosting.SFTPLogEntry, error)
} = (*Live)(nil)
