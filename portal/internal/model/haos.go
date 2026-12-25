package model

// HAOSInfo describes whether and how a Home Assistant OS virtual machine can be created.
type HAOSInfo struct {
	Available   bool     `json:"available"`
	Reasons     []string `json:"reasons,omitempty"` // why not, one sentence each
	Version     string   `json:"version,omitempty"` // latest release; empty when GitHub could not be reached
	Bridges     []string `json:"bridges"`
	Bridge      string   `json:"bridge,omitempty"` // suggested bridge
	Dir         string   `json:"dir"`
	FreeBytes   uint64   `json:"free_bytes"`
	NeedBytes   uint64   `json:"need_bytes"`
	Name        string   `json:"name"` // suggested VM name
	MemoryMB    int      `json:"memory_mb"`
	CPUs        int      `json:"cpus"`
	Existing    []string `json:"existing,omitempty"` // VMs that already run Home Assistant OS (by title)
	DownloadURL string   `json:"download_url,omitempty"`
}

// HAOSParams is the request to create the VM.
type HAOSParams struct {
	Name     string `json:"name"`
	MemoryMB int    `json:"memory_mb"`
	CPUs     int    `json:"cpus"`
	Bridge   string `json:"bridge"`
	Version  string `json:"version,omitempty"` // empty: latest
}
