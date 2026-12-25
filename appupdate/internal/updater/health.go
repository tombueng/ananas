package updater

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

// webAnswers: any answer below 500 counts (login pages answer 200, 302 or 401).
func webAnswers(ctx context.Context, url string) error {
	c := &http.Client{
		Timeout:       10 * time.Second,
		Transport:     &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	res, err := c.Do(req)
	if err != nil {
		return fmt.Errorf("%s antwortet nicht", url)
	}
	res.Body.Close()
	if res.StatusCode >= 500 {
		return fmt.Errorf("%s antwortet mit %d", url, res.StatusCode)
	}
	return nil
}

// state checks the wanted services once. wait says why the project is not
// good yet; hard is a failure that will not heal by waiting.
func state(cs []Container, wanted []string) (wait string, hard bool) {
	for _, s := range wanted {
		n := 0
		for _, c := range cs {
			if c.Service() != s {
				continue
			}
			n++
			name := strings.TrimPrefix(c.Name, "/")
			switch {
			case c.health() == "unhealthy":
				// may recover (slow start, migration): wait until the time limit
				wait = name + " ist unhealthy"
			case c.RestartCount >= 3:
				return fmt.Sprintf("%s startet immer wieder neu (%d-mal)", name, c.RestartCount), true
			case c.State.Status == "exited" && c.State.ExitCode == 0 && (c.HostConfig.RestartPolicy.Name == "" || c.HostConfig.RestartPolicy.Name == "no"):
				// a finished one-shot job (init, migration)
			case c.State.Status != "running" || c.State.Restarting:
				wait = name + " läuft nicht (" + c.State.Status + ")"
			case c.health() == "starting":
				wait = name + " ist noch nicht gesund"
			}
		}
		if n == 0 {
			wait = "Dienst " + s + " hat keinen Container"
		}
	}
	return wait, false
}

func restarts(cs []Container) (n int) {
	for _, c := range cs {
		n += c.RestartCount
	}
	return n
}

// watch waits until the services run stably (and the web address answers).
func (d *Updater) watch(ctx context.Context, spec ComposeSpec, wanted []string, web string, limit time.Duration) error {
	stable := time.Duration(d.Config.Stable)
	deadline := time.Now().Add(limit)
	var since time.Time
	last, lastRestarts := "", 0
	for {
		cs, err := d.containers(ctx, spec.Name)
		wait, hard := "", false
		if err != nil {
			wait = err.Error()
		} else {
			wait, hard = state(cs, wanted)
		}
		if hard {
			return fmt.Errorf("%s", wait)
		}
		if n := restarts(cs); n > lastRestarts {
			lastRestarts, since = n, time.Time{} // not stable: count again
		}
		if wait == "" && web != "" {
			if err := webAnswers(ctx, web); err != nil {
				wait = err.Error()
			}
		}
		now := time.Now()
		if wait == "" {
			if since.IsZero() {
				since = now
			}
			if now.Sub(since) >= stable {
				return nil
			}
		} else {
			since, last = time.Time{}, wait
		}
		if now.After(deadline) {
			if wait == "" {
				wait = "nicht lange genug stabil (" + last + ")"
			}
			return fmt.Errorf("nach %s: %s", limit, wait)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(d.Config.Interval)):
		}
	}
}

// up starts the services. Compose gives up as soon as a dependency counts as unhealthy, although a
// slow starter (migration, first start after an update) often recovers a little later and the
// dependent containers then stay "created" for good. So wait for it and start again.
func (d *Updater) up(ctx context.Context, spec ComposeSpec, services []string, force bool, limit time.Duration) error {
	args := []string{"up", "-d", "--no-build", "--pull", "never"}
	first := args
	if force {
		first = append(append([]string{}, args...), "--force-recreate")
	}
	_, err := d.compose(ctx, spec, append(append([]string{}, first...), services...)...)
	deadline := time.Now().Add(limit)
	for err != nil && dependencyUnhealthy(err) && time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return err
		case <-time.After(time.Duration(d.Config.Interval)):
		}
		cs, cerr := d.containers(ctx, spec.Name)
		if cerr != nil || slices.ContainsFunc(cs, func(c Container) bool { h := c.health(); return h == "starting" || h == "unhealthy" }) {
			continue
		}
		d.log("%s: dependency is healthy now, starting again", spec.Name)
		_, err = d.compose(ctx, spec, append(append([]string{}, args...), services...)...)
	}
	return err
}

func dependencyUnhealthy(err error) bool {
	return strings.Contains(err.Error(), "dependency failed to start") || strings.Contains(err.Error(), "is unhealthy")
}
