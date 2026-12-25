package server

import (
	"bytes"
	"context"
	"encoding/json"
	"sync"
	"time"

	"nasportal/internal/history"
	"nasportal/internal/model"
	"nasportal/internal/source"
)

// SampleInterval is the live update period (SSE and sparklines).
const SampleInterval = 2 * time.Second

// historyLen keeps 6 minutes of samples for the sparklines.
const historyLen = 180

// History is the compact series format sent to the browser.
type History struct {
	T   []int64   `json:"t"`
	CPU []float64 `json:"cpu"`
	Mem []uint64  `json:"mem"`
	RX  []float64 `json:"rx"`
	TX  []float64 `json:"tx"`
}

type event struct {
	name string
	data []byte
}

// hub samples the system and fans events out to SSE subscribers.
type hub struct {
	src  source.Source
	rec  *history.Recorder
	logf func(string, ...any)
	done chan struct{}
	fsAt time.Time

	mu      sync.Mutex
	ring    []model.Sample
	last    model.Sample
	lastHW  []byte
	subs    map[chan event]struct{}
	maxSubs int
}

func newHub(src source.Source, rec *history.Recorder, logf func(string, ...any)) *hub {
	return &hub{src: src, rec: rec, logf: logf, done: make(chan struct{}),
		subs: map[chan event]struct{}{}, maxSubs: 16}
}

func (h *hub) run(ctx context.Context) {
	defer close(h.done)
	t := time.NewTicker(SampleInterval)
	defer t.Stop()
	h.tick(ctx)
	for {
		select {
		case <-ctx.Done():
			if err := h.rec.Flush(time.Now()); err != nil {
				h.logf("history: %v", err)
			}
			return
		case <-t.C:
			h.tick(ctx)
		}
	}
}

// wait blocks until run has returned (and the history is written).
func (h *hub) wait(timeout time.Duration) {
	select {
	case <-h.done:
	case <-time.After(timeout):
	}
}

// record feeds one sample into the resource history.
func (h *hub) record(ctx context.Context, s model.Sample, hw model.Hardware) {
	now := time.Unix(s.T, 0)
	withFS := now.Sub(h.fsAt) >= time.Minute
	if withFS {
		h.fsAt = now
	}
	vals := h.src.HistoryExtra(ctx, withFS)
	vals["cpu"] = s.CPU
	vals["mem"] = float64(s.MemUsed)
	vals["load"] = s.Load[0]
	for name, r := range s.Net {
		vals["net."+name+".rx"] = r.RX
		vals["net."+name+".tx"] = r.TX
	}
	if st := hw.State; st != nil && !hw.Stale {
		if st.CPUTemp != nil {
			vals["temp.cpu"] = *st.CPUTemp
		}
		for port, t := range st.DiskTemps {
			name := port
			if d := st.Disks[port]; d != "" {
				name = d
			}
			vals["temp."+name] = t
		}
		if st.FanPercent != nil {
			vals["fan"] = float64(*st.FanPercent)
		}
	}
	h.rec.Add(now, vals)
	if h.rec.Due(now) {
		if err := h.rec.Flush(now); err != nil {
			h.logf("history: %v", err)
		}
	}
}

func (h *hub) tick(ctx context.Context) {
	s := h.src.Sample(ctx)
	hw := h.src.Hardware(ctx)
	h.record(ctx, s, hw)
	sb, _ := json.Marshal(s)
	var hwKey []byte
	if hw.State != nil {
		hwKey, _ = json.Marshal(struct {
			S     *model.HWState
			Stale bool
		}{hw.State, hw.Stale})
	} else {
		hwKey = []byte(hw.Error)
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	h.last = s
	h.ring = append(h.ring, s)
	if len(h.ring) > historyLen {
		h.ring = append(h.ring[:0:0], h.ring[len(h.ring)-historyLen:]...)
	}
	h.broadcastLocked(event{"sample", sb})
	if !bytes.Equal(hwKey, h.lastHW) {
		h.lastHW = hwKey
		hb, _ := json.Marshal(hw)
		h.broadcastLocked(event{"hardware", hb})
	}
}

func (h *hub) broadcastLocked(e event) {
	for ch := range h.subs {
		select {
		case ch <- e:
		default: // slow client: drop this event rather than block everyone
		}
	}
}

func (h *hub) subscribe() (chan event, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.subs) >= h.maxSubs {
		return nil, false
	}
	ch := make(chan event, 8)
	h.subs[ch] = struct{}{}
	return ch, true
}

func (h *hub) unsubscribe(ch chan event) {
	h.mu.Lock()
	delete(h.subs, ch)
	h.mu.Unlock()
}

func (h *hub) history() (History, model.Sample) {
	h.mu.Lock()
	defer h.mu.Unlock()
	hs := History{T: make([]int64, 0, len(h.ring)), CPU: make([]float64, 0, len(h.ring)),
		Mem: make([]uint64, 0, len(h.ring)), RX: make([]float64, 0, len(h.ring)), TX: make([]float64, 0, len(h.ring))}
	for _, s := range h.ring {
		var rx, tx float64
		for _, r := range s.Net {
			rx += r.RX
			tx += r.TX
		}
		hs.T = append(hs.T, s.T)
		hs.CPU = append(hs.CPU, s.CPU)
		hs.Mem = append(hs.Mem, s.MemUsed)
		hs.RX = append(hs.RX, rx)
		hs.TX = append(hs.TX, tx)
	}
	return hs, h.last
}
