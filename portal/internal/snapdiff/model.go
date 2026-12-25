package snapdiff

// Kinds of an item. "meta" items (only time stamps, permissions, owners or
// attributes changed) are listed separately and never counted as changes.
const (
	KindCreated  = "created"
	KindModified = "modified"
	KindDeleted  = "deleted"
	KindRenamed  = "renamed"
	KindMeta     = "meta"
)

// Plausibility flags. The user interface translates the codes.
const (
	FlagMassDelete = "mass_delete" // >= 10 % of the files, >= 500 files or >= 10 GiB deleted
	FlagMassChange = "mass_change" // >= 1000 files and >= 20 % changed in content (typical for ransomware)
	FlagBigGrowth  = "big_growth"  // >= 20 GiB new
	FlagManyRename = "many_renames_same_ext"
	FlagNothing    = "nothing" // no real change, only time stamps or permissions
	FlagPartial    = "partial" // the analysis was cut off (too many operations); numbers are lower bounds
)

// Thresholds of the flags (documented in docs/admin/snapshots.md).
const (
	MassDeleteFiles   = 500
	MassDeletePercent = 10
	MassDeleteBytes   = 10 << 30
	MassChangeFiles   = 1000
	MassChangePercent = 20
	BigGrowthBytes    = 20 << 30
	RenameFiles       = 20
	RenamePercent     = 80
)

// Counts of one snapshot pair. Renamed also counts moved folders (one rename per folder);
// MetadataOnly counts entries whose content stayed the same.
type Counts struct {
	Created      int `json:"created"`
	Modified     int `json:"modified"`
	Deleted      int `json:"deleted"`
	Renamed      int `json:"renamed"`
	MetadataOnly int `json:"metadata_only"`
	DirsCreated  int `json:"dirs_created,omitempty"`
	DirsDeleted  int `json:"dirs_deleted,omitempty"`
}

// Bytes: Added is new data (new files plus growth), Removed is deleted data
// (deleted files plus shrinkage), Delta = Added - Removed.
type Bytes struct {
	Added   int64 `json:"added"`
	Removed int64 `json:"removed"`
	Delta   int64 `json:"delta"`
}

// TopDir is a folder with many changes.
type TopDir struct {
	Dir      string `json:"dir"`
	Created  int    `json:"created"`
	Modified int    `json:"modified"`
	Deleted  int    `json:"deleted"`
	Renamed  int    `json:"renamed"`
	Bytes    int64  `json:"bytes"` // data that came or went (absolute)
}

// Side is one state of an entry.
type Side struct {
	Size  int64 `json:"size"`
	MTime int64 `json:"mtime"`
}

// Item is one changed entry. Path is relative to the share root.
type Item struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
	Type string `json:"type"`           // file, dir, link, other
	From string `json:"from,omitempty"` // earlier path of a moved entry
	// Before is the state in the older snapshot (nil for new entries), After
	// the state in the newer one (nil for deleted entries).
	Before *Side `json:"before,omitempty"`
	After  *Side `json:"after,omitempty"`
	// Files and Bytes sum up a folder that was created, deleted or moved
	// (Files counts the files inside; Bytes is their size).
	Files int   `json:"files,omitempty"`
	Bytes int64 `json:"bytes,omitempty"`
	// Inexact: the numbers of a folder are a lower bound (walk limit reached).
	Inexact bool `json:"inexact,omitempty"`
	// BadName: the file name is not valid UTF-8 or was cut; it cannot be
	// restored from the list.
	BadName bool `json:"bad_name,omitempty"`
	// Note explains why a content change was ignored ("same_size_time").
	Note string `json:"note,omitempty"`
}

// Summary is the result for one pair without the item lists.
type Summary struct {
	Version  int      `json:"version"`
	From     string   `json:"from"`
	To       string   `json:"to"`
	FromTime int64    `json:"from_time,omitempty"`
	ToTime   int64    `json:"to_time,omitempty"`
	Computed int64    `json:"computed"` // unix time of the calculation
	Counts   Counts   `json:"counts"`
	Bytes    Bytes    `json:"bytes"`
	Top      []TopDir `json:"top"`
	Flags    []string `json:"flags"`
	// Partial: the stream had more operations than the limit; the numbers are lower bounds.
	Partial bool `json:"partial,omitempty"`
	// SizesPartial: not every size could be read (limit for stat calls); byte numbers are lower bounds.
	SizesPartial bool `json:"sizes_partial,omitempty"`
	// Truncated: how many items did not fit into the stored list.
	Truncated int `json:"truncated"`
	// MetaTruncated likewise for the list of ignored entries.
	MetaTruncated int `json:"meta_truncated,omitempty"`
}

// Stored is the list file of a pair.
type Stored struct {
	Items []Item `json:"items"`
	Meta  []Item `json:"meta"`
}

// Version of the stored format. Bump when the analysis changes, so old results are recomputed.
const Version = 1

// Limits of one analysis.
type Limits struct {
	MaxOps    int // operations read from the stream
	MaxPaths  int // paths remembered
	MaxStat   int // lstat calls and walked entries for sizes
	MaxItems  int // stored items
	MaxMeta   int // stored ignored entries
	WalkLimit int // entries counted when sizing a folder or counting the files of a snapshot
}

// DefaultLimits are the values of the helper.
func DefaultLimits() Limits {
	return Limits{MaxOps: 3_000_000, MaxPaths: 300_000, MaxStat: 300_000, MaxItems: 2000, MaxMeta: 500, WalkLimit: 200_000}
}

// Maximum length of a path in a reply.
const MaxPath = 1024

// PairStatus is one position of the timeline of a group.
type PairStatus struct {
	From  string `json:"from"`
	To    string `json:"to"`
	State string `json:"state"` // ready, pending, running, failed, oldest
	Error string `json:"error,omitempty"`
	// Summary is set when State is ready.
	Summary *Summary `json:"summary,omitempty"`
}

// GroupReport is the answer for one share: progress and the summaries.
type GroupReport struct {
	Group    string       `json:"group"`
	Total    int          `json:"total"`    // pairs (snapshots - 1)
	Computed int          `json:"computed"` // pairs with a result
	Failed   int          `json:"failed"`
	Running  bool         `json:"running"`
	Pairs    []PairStatus `json:"pairs"` // newest first
}

// Report is the answer of snapdiff.summary and snapdiff.compute.
type Report struct {
	Groups []GroupReport `json:"groups"`
}

// Query selects a page of items of one pair.
type Query struct {
	To     string `json:"to"`
	From   string `json:"from,omitempty"`   // default: the previous snapshot
	Kind   string `json:"kind,omitempty"`   // created|modified|deleted|renamed|meta, "" = all but meta
	Dir    string `json:"dir,omitempty"`    // path prefix
	Search string `json:"search,omitempty"` // case-insensitive part of the path
	Offset int    `json:"offset,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

// Page is the answer of snapdiff.detail.
type Page struct {
	Summary Summary `json:"summary"`
	Total   int     `json:"total"` // items that match the filter
	Offset  int     `json:"offset"`
	Items   []Item  `json:"items"`
}
