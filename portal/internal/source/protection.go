package source

import (
	"context"

	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/protection"
)

var _ priv.ProtectionBackend = (*Live)(nil)

// ProtectionFiles reads the state files of the configuration archive and the
// restore tests through the root helper.
func (l *Live) ProtectionFiles(ctx context.Context) (protection.Files, error) {
	if b, ok := l.priv.(priv.ProtectionBackend); ok {
		return b.ProtectionFiles(ctx)
	}
	return protection.Files{}, model.Errorf(model.KindUnavailable, "the protection state cannot be read in this setup")
}
