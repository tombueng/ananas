package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/priv"
	"nasportal/internal/source"
	"nasportal/internal/timeline"
)

// runSelftest queries every live data source once, without the web server and without a login,
// and prints the result as JSON. Meant for checking a fresh installation on the real hardware:
//
//	sudo nasportal selftest [--config FILE]
//
// It uses the root helper socket like the web service does (or direct access when run as root
// without a helper), so it exercises exactly the code paths behind the web interface.
func runSelftest(args []string) int {
	path := config.DefaultPath
	if len(args) > 1 && args[0] == "--config" {
		path = args[1]
	}
	cfg, err := config.Load(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "configuration:", err)
		return 2
	}
	var backend priv.Backend
	if cfg.Helper.Socket != "" {
		if _, err := os.Stat(cfg.Helper.Socket); err == nil {
			backend = priv.Client{Socket: cfg.Helper.Socket}
		}
	}
	if backend == nil {
		backend = priv.NewDirect(cfg)
	}
	src := source.NewLive(cfg, backend)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	src.Start(ctx)

	out := map[string]any{}
	failure := 0
	step := func(name string, f func() (any, error)) {
		t := time.Now()
		v, err := f()
		entry := map[string]any{"ms": time.Since(t).Milliseconds()}
		if err != nil {
			entry["error"] = err.Error()
			failure++
		} else {
			entry["data"] = v
		}
		out[name] = entry
	}
	src.Sample(ctx) // first sample primes the CPU/network deltas
	time.Sleep(2 * time.Second)
	step("sample", func() (any, error) { return src.Sample(ctx), nil })
	step("info", func() (any, error) { return src.Info(ctx), nil })
	step("hardware", func() (any, error) { return src.Hardware(ctx), nil })
	step("storage", func() (any, error) { return src.Storage(ctx), nil })
	step("services", func() (any, error) { return src.Services(ctx) })
	step("containers", func() (any, error) { return src.Containers(ctx), nil })
	step("vms", func() (any, error) { return src.VMs(ctx), nil })
	step("updates", func() (any, error) { return src.Updates(ctx, false), nil })
	step("shares", func() (any, error) { return src.Shares(ctx), nil })
	step("snapshots", func() (any, error) { return src.Snapshots(ctx), nil })
	step("network", func() (any, error) { return src.Network(ctx), nil })
	if units := src.LogUnits(); len(units) > 0 {
		step("logs", func() (any, error) { return src.Logs(ctx, units[0], 5) })
	}
	step("system_info", func() (any, error) { return src.SystemDetails(ctx, version), nil })
	step("history_extra", func() (any, error) { return src.HistoryExtra(ctx, true), nil })
	step("events", func() (any, error) {
		in := src.EventInput(ctx, time.Now().Add(-7*24*time.Hour))
		tl := timeline.Build(in)
		if len(tl) > 20 {
			tl = tl[:20]
		}
		return map[string]any{"events": tl, "errors": in.Errors}, nil
	})
	step("meldungen", func() (any, error) { return src.Melder(ctx), nil })
	step("meldungen_einstellungen", func() (any, error) { return src.MelderSettings(ctx) })
	step("katalog", func() (any, error) { return src.CatalogState(ctx) })
	step("sicherung", func() (any, error) { return src.Backup(ctx) })
	// the image step shows cached results, it does not ask registries
	step("images", func() (any, error) { return src.ImageUpdates(ctx), nil })
	step("energie", func() (any, error) { return src.EnergyList(ctx) })
	step("netzwerk", func() (any, error) { return src.NetStatus(ctx) })
	step("einrichtung", func() (any, error) { return src.SetupChecks(ctx) })
	time.Sleep(5 * time.Second) // let the app checker run once
	step("apps", func() (any, error) { return src.Apps(ctx), nil })

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.Encode(out)
	if failure > 0 {
		fmt.Fprintf(os.Stderr, "selftest: %d Fehler\n", failure)
		return 1
	}
	return 0
}
