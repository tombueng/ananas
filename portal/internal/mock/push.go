package mock

import (
	"context"

	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/webpush"
)

var _ priv.PushBackend = (*Source)(nil)

// PushInit: the demo creates no files (the server keeps an in-memory key in demo mode).
func (s *Source) PushInit(context.Context) (model.PushKeyInfo, error) {
	k, err := webpush.GenerateKey()
	if err != nil {
		return model.PushKeyInfo{}, err
	}
	return model.PushKeyInfo{PublicKey: webpush.PublicKey(k)}, nil
}
