package mock

// Demo of the progress counters: Immich with a library that is still being
// indexed (the numbers move a little with the clock, nothing is queried).

import (
	"context"
	"time"

	"nasportal/internal/model"
	"nasportal/internal/priv"
)

var _ priv.AppProgressBackend = (*Source)(nil)

func (s *Source) AppProgress(context.Context) (model.AppProgressList, error) {
	total := int64(48210)
	step := time.Now().Unix() / 30 % 200
	meta, faces, clip := total-int64(120)+step/2, int64(31400)+step*3, int64(22950)+step*4
	pc := func(id, de, en string, v int64) model.ProgressCounter {
		c := model.ProgressCounter{ID: id, Label: de, LabelEN: en, Known: true, Value: v, Of: "assets", Total: total}
		c.Percent = float64(int(float64(v)/float64(total)*1000+0.5)) / 10
		return c
	}
	return model.AppProgressList{Apps: []model.AppProgress{{App: "immich", Name: "Immich", Time: time.Now().Unix(),
		Counters: []model.ProgressCounter{
			{ID: "assets", Label: "Medien gesamt", LabelEN: "Media total", Known: true, Value: total},
			pc("metadata", "Metadaten gelesen", "Metadata read", meta),
			pc("faces", "Gesichter erkannt", "Faces detected", faces),
			pc("clip", "Smart-Suche (CLIP)", "Smart search (CLIP)", clip),
		}}}}, nil
}
