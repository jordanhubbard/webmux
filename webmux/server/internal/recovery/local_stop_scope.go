package recovery

// linuxWorkloadIdentity identifies the cgroup that first owned a local shell.
// The scope name alone is not authority: a replacement can reuse a unit name.
type linuxWorkloadIdentity struct {
	Boot   ExecutionBoot `json:"boot"`
	Unit   string        `json:"unit"`
	Group  string        `json:"group"`
	Device uint64        `json:"device"`
	Inode  uint64        `json:"inode"`
	PID    int           `json:"pid"`
	Birth  string        `json:"birth"`
}
