package priv

// Protection overview (GET /api/protection): the root helper reads the state
// files the web process may not see reliably (configuration archive state and
// the restore test results of the Kopia jobs). Reading only; the helper runs
// nothing and writes nothing.
//
//	protection.files   no arguments, answer protection.Files

import (
	"context"

	"nasportal/internal/model"
	"nasportal/internal/protection"
)

// ProtectionBackend is implemented by the helper client, the root helper and the demo source.
type ProtectionBackend interface {
	ProtectionFiles(ctx context.Context) (protection.Files, error)
}

var (
	_ ProtectionBackend = (*Direct)(nil)
	_ ProtectionBackend = Client{}
)

// protectionPaths is where the files are read (tests replace it).
var protectionPaths = protection.DefaultPaths

func init() {
	adminOps["protection.files"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		pb, ok := b.(ProtectionBackend)
		if !ok {
			return nil, model.Errorf(model.KindUnavailable, "the helper cannot read the protection state")
		}
		return pb.ProtectionFiles(ctx)
	}}
}

func (c Client) ProtectionFiles(ctx context.Context) (protection.Files, error) {
	return callT[protection.Files](c, ctx, "protection.files", nil)
}

func (d *Direct) ProtectionFiles(context.Context) (protection.Files, error) {
	return protection.ReadFiles(protectionPaths()), nil
}
