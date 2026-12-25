package model

// ProgressCounter is one number of an app with an optional share of another.
type ProgressCounter struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	LabelEN string `json:"label_en,omitempty"`
	// Known is false when the query failed (the value is then meaningless).
	Known bool  `json:"known"`
	Value int64 `json:"value"`
	// Of is the counter this one is a part of; Total its value, Percent 0..100.
	Of      string  `json:"of,omitempty"`
	Total   int64   `json:"total,omitempty"`
	Percent float64 `json:"percent,omitempty"`
}

// AppProgress is the progress of one running app (GET /api/app-progress).
type AppProgress struct {
	App      string            `json:"app"`
	Name     string            `json:"name"`
	Time     int64             `json:"time"`
	Error    string            `json:"error,omitempty"`
	Counters []ProgressCounter `json:"counters"`
}

// AppProgressList: only apps that are installed and whose container runs.
type AppProgressList struct {
	Apps  []AppProgress `json:"apps"`
	Error string        `json:"error,omitempty"`
}

// PushKeyInfo is the answer of the helper operation push.init.
type PushKeyInfo struct {
	PublicKey string `json:"public_key"`
	// Created is true when this call made the key or the hook token.
	Created bool `json:"created"`
}
