package source

// Apps of the sign-in service (OpenID Connect clients): everything goes
// through the root helper, which reads and writes the configuration file.

import (
	"context"

	"nasportal/internal/model"
	"nasportal/internal/priv"
)

var _ priv.OIDCClientBackend = (*Live)(nil)

func (l *Live) oidcClients() (priv.OIDCClientBackend, error) {
	if b, ok := l.priv.(priv.OIDCClientBackend); ok {
		return b, nil
	}
	return nil, model.Errorf(model.KindUnavailable, "sign-in apps cannot be managed in this setup")
}

func (l *Live) OIDCClients(ctx context.Context) (priv.OIDCClientsState, error) {
	b, err := l.oidcClients()
	if err != nil {
		return priv.OIDCClientsState{}, err
	}
	return b.OIDCClients(ctx)
}

func (l *Live) OIDCClientCreate(ctx context.Context, spec priv.OIDCClientSpec) (priv.OIDCClientsState, error) {
	b, err := l.oidcClients()
	if err != nil {
		return priv.OIDCClientsState{}, err
	}
	return b.OIDCClientCreate(ctx, spec)
}

func (l *Live) OIDCClientUpdate(ctx context.Context, spec priv.OIDCClientSpec) (priv.OIDCClientsState, error) {
	b, err := l.oidcClients()
	if err != nil {
		return priv.OIDCClientsState{}, err
	}
	return b.OIDCClientUpdate(ctx, spec)
}

func (l *Live) OIDCClientDelete(ctx context.Context, id, confirm string) (priv.OIDCClientsState, error) {
	b, err := l.oidcClients()
	if err != nil {
		return priv.OIDCClientsState{}, err
	}
	return b.OIDCClientDelete(ctx, id, confirm)
}

func (l *Live) OIDCClientSecret(ctx context.Context, id string) (priv.OIDCClientsState, error) {
	b, err := l.oidcClients()
	if err != nil {
		return priv.OIDCClientsState{}, err
	}
	return b.OIDCClientSecret(ctx, id)
}
