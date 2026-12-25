package mock

import (
	"context"
	"time"

	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/protection"
)

var _ priv.ProtectionBackend = (*Source)(nil)

// ProtectionFiles invents the state of the configuration archive and the
// restore tests: the archive is a few hours old, the restore tests ran last
// Wednesday.
func (s *Source) ProtectionFiles(context.Context) (protection.Files, error) {
	now := time.Now()
	last := now.Add(-7 * time.Hour).Unix()
	test := now.Add(-5 * 24 * time.Hour).Unix()
	return protection.Files{
		Config: &protection.ConfigState{Installed: true, End: last, LastOK: last, OK: true, SizeB: 3_412_880,
			Encrypted: true, Kept: 8, Keep: 8},
		RestoreTests: []protection.RestoreResult{
			{Job: "nach-remote", Time: test, Result: "ok", Restored: 3},
			{Job: "ha-nach-remote", Time: test, Result: "ok", Restored: 3},
		},
	}, nil
}

// mockDump gives installed apps with a database dump a plausible last dump:
// most are fresh, one is old and one failed, so that the overview shows
// every state.
func mockDump(id string, now time.Time) *model.CatalogDumpState {
	switch id {
	case "immich":
		return &model.CatalogDumpState{Time: now.Add(-3 * 24 * time.Hour).Unix(), OK: true, Size: 412 << 20}
	case "nextcloud":
		return &model.CatalogDumpState{Time: now.Add(-6 * time.Hour).Unix(), OK: false, Error: "pg_dump: connection to server failed"}
	case "paperless":
		return &model.CatalogDumpState{Time: now.Add(-6 * time.Hour).Unix(), OK: true, Size: 38 << 20}
	}
	return &model.CatalogDumpState{Time: now.Add(-9 * time.Hour).Unix(), OK: true, Size: 12 << 20}
}
