package hosting

import (
	"context"
	"sort"

	"nasportal/internal/model"
)

// LogSite is what the log centre needs of a site: where its log files are and which
// containers belong to it. The rights check is the one of every other read (accessOf).
type LogSite struct {
	ID         string
	Name       string
	Dir        string   // site folder (www, data, logs)
	Containers []string // containers of the active slot
}

// LogSites lists the sites the actor may see: all for a device administrator outside of a
// tenant, the tenant's own sites otherwise.
func (s *Service) LogSites(_ context.Context, actor model.Actor) ([]LogSite, error) {
	a, err := s.accessOf(actor)
	if err != nil {
		return nil, err
	}
	st, err := s.Store.Load()
	if err != nil {
		return nil, err
	}
	out := []LogSite{}
	for _, x := range st.Sites {
		if !a.can(x) {
			continue
		}
		l := LogSite{ID: x.ID, Name: x.Name, Dir: s.siteDir(x), Containers: []string{}}
		if x.Slot != "" {
			l.Containers = containerNames(x, x.Slot)
		}
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}
