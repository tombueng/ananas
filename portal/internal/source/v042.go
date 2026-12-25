package source

import (
	"context"
	"path/filepath"
	"time"

	"nasportal/internal/imageupdate"
	"nasportal/internal/model"
)

// V042 groups further Source methods (energy and network come
// through priv.AdminBackend).
type V042 interface {
	// ImageUpdates returns the cached results of the image update check.
	ImageUpdates(ctx context.Context) model.ImageUpdates
	// ImageUpdatesCheck starts a check of all images now (in the background).
	ImageUpdatesCheck(ctx context.Context) model.ImageUpdates
}

func (l *Live) imageChecker() *imageupdate.Checker {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.images == nil {
		state := ""
		if l.cfg.Server.StateDir != "" {
			state = filepath.Join(l.cfg.Server.StateDir, "image-updates.json")
		}
		l.images = &imageupdate.Checker{Images: l.priv.DockerImages, StateFile: state,
			TTL:    time.Duration(l.cfg.Updates.ImageHours) * time.Hour,
			Client: &imageupdate.Client{LocalHosts: l.cfg.Updates.ImageLocalRegistries}} // guarded against SSRF
	}
	return l.images
}

func (l *Live) ImageUpdates(ctx context.Context) model.ImageUpdates {
	if !l.cfg.Updates.Images {
		return model.ImageUpdates{Error: "disabled ([updates] images = false)", Counts: map[string]int{},
			Containers: []model.ImageUpdate{}, Stacks: []model.ImageStack{}}
	}
	return l.imageChecker().Status(ctx)
}

func (l *Live) ImageUpdatesCheck(ctx context.Context) model.ImageUpdates {
	if l.cfg.Updates.Images {
		c := l.imageChecker()
		c.Start()
		time.Sleep(50 * time.Millisecond) // let the flag "checking" show up in the answer
	}
	return l.ImageUpdates(ctx)
}

func (l *Live) imageDetections() []model.ImageDetection {
	if !l.cfg.Updates.Images {
		return nil
	}
	return l.imageChecker().Detections()
}
