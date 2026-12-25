// Package apps turns the configured tiles into API objects and checks
// their health in the background.
package apps

import (
	"context"
	"crypto/tls"
	"io"
	"net/http"
	"sync"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/model"
)

// Interval between two health rounds.
const Interval = 60 * time.Second

// FromConfig converts configured apps (health state "unknown").
func FromConfig(list []config.App) []model.App {
	out := make([]model.App, 0, len(list))
	for _, a := range list {
		icon := a.Icon
		if icon == "" {
			icon = "app"
		}
		out = append(out, model.App{ID: a.ID(), Name: a.Name, Description: a.Description,
			DescriptionEN: a.DescriptionEN, Icon: icon, Category: a.Category, URL: a.URL, Embed: a.Embed,
			Health: model.AppHealth{State: "unknown"}})
	}
	return out
}

// Checker polls health URLs. Only started in live mode.
type Checker struct {
	apps   []config.App
	mu     sync.RWMutex
	health map[string]model.AppHealth
	client *http.Client
	insec  *http.Client
}

func NewChecker(list []config.App) *Checker {
	mk := func(insecure bool) *http.Client {
		return &http.Client{
			Timeout: 4 * time.Second,
			Transport: &http.Transport{
				TLSClientConfig:   &tls.Config{InsecureSkipVerify: insecure}, //nolint:gosec // opt-in per app for self-signed local services
				DisableKeepAlives: true,
			},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	return &Checker{apps: list, health: map[string]model.AppHealth{}, client: mk(false), insec: mk(true)}
}

// Run checks all apps every Interval until ctx ends.
func (c *Checker) Run(ctx context.Context) {
	t := time.NewTicker(Interval)
	defer t.Stop()
	for {
		c.round(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (c *Checker) round(ctx context.Context) {
	var wg sync.WaitGroup
	sem := make(chan struct{}, 3) // be gentle on two cores
	for _, a := range c.apps {
		if a.HealthURL == "" {
			continue
		}
		wg.Add(1)
		go func(a config.App) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			h := c.check(ctx, a)
			c.mu.Lock()
			c.health[a.ID()] = h
			c.mu.Unlock()
		}(a)
	}
	wg.Wait()
}

func (c *Checker) check(ctx context.Context, a config.App) model.AppHealth {
	h := model.AppHealth{State: "down", Checked: time.Now().Unix()}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, config.ExpandHost(a.HealthURL, "127.0.0.1"), nil)
	if err != nil {
		h.Error = err.Error()
		return h
	}
	req.Header.Set("User-Agent", "nasportal-healthcheck")
	cl := c.client
	if a.HealthInsecure {
		cl = c.insec
	}
	start := time.Now()
	resp, err := cl.Do(req)
	h.LatencyMS = time.Since(start).Milliseconds()
	if err != nil {
		h.Error = err.Error()
		return h
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	h.Code = resp.StatusCode
	// Any answer below 500 means the service is there (login pages answer 401/302).
	if resp.StatusCode < 500 {
		h.State = "up"
	}
	return h
}

// Apply fills in the latest health results.
func (c *Checker) Apply(list []model.App) []model.App {
	c.mu.RLock()
	defer c.mu.RUnlock()
	for i := range list {
		if h, ok := c.health[list[i].ID]; ok {
			list[i].Health = h
		}
	}
	return list
}
