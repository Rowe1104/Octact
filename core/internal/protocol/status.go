package protocol

// PeerStatus contains only the machine details sent over /v2/status.
// Connection observations belong to the caller.
type PeerStatus struct {
	NodeID            string `json:"node_id"`
	Name              string `json:"name"`
	Hostname          string `json:"hostname"`
	OS                string `json:"os"`
	Arch              string `json:"arch"`
	Display           bool   `json:"has_display"`
	Shell             string `json:"default_shell"`
	Version           string `json:"version"`
	CPUs              int    `json:"cpu_count"`
	Memory            uint64 `json:"memory_bytes"`
	Available         uint64 `json:"available_memory_bytes"`
	Disk              uint64 `json:"disk_bytes"`
	Free              uint64 `json:"disk_free_bytes"`
	Active            int    `json:"active_sessions"`
	EasyTierEnabled   bool   `json:"easytier_enabled"`
	EasyTierConnected bool   `json:"easytier_connected"`
	MeshIP            string `json:"mesh_ip"`
}
