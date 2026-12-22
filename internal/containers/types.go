package containers

// Container is a container's configuration and state; the constantly changing usage is in Usage.
// Environment variables often contain passwords, so only their names are provided.
type Container struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Image     string    `json:"image"`
	ImageID   string    `json:"imageId"`
	State     string    `json:"state"`            // running / exited / paused / restarting / created / dead
	Health    string    `json:"health,omitempty"` // healthy / unhealthy / starting
	ExitCode  int       `json:"exitCode"`
	Project   string    `json:"project,omitempty"` // Compose project
	Dir       string    `json:"dir,omitempty"`     // project directory
	Restart   string    `json:"restart"`
	MemLimit  uint64    `json:"memLimit"`  // bytes, 0 means unlimited
	CreatedAt int64     `json:"createdAt"` // Unix milliseconds
	StartedAt int64     `json:"startedAt"` // 0 when not running
	Ports     []Port    `json:"ports"`
	Mounts    []Mount   `json:"mounts"`
	Networks  []Address `json:"networks"`
	Env       []string  `json:"env"`
	Service   string    `json:"service,omitempty"` // its service in the Compose project
	Version   string    `json:"version,omitempty"` // the version its image gives, if any
	Built     int64     `json:"built,omitempty"`   // when its image was built, Unix milliseconds
	Newer     bool      `json:"newer,omitempty"`   // the registry has a newer image for its tag
	file      string    // Compose file
	service   string
	restarts  int
	pid       int
}

func (c Container) Running() bool { return c.State == "running" }

type Port struct {
	Host      uint16 `json:"host"`
	Container uint16 `json:"container"`
	Proto     string `json:"proto"`
	Local     bool   `json:"local"` // only the local machine may access it
}

type Mount struct {
	Type   string `json:"type"`   // bind / volume
	Source string `json:"source"` // host directory or volume name
	Target string `json:"target"`
	RO     bool   `json:"ro"`
}

type Address struct {
	Network string `json:"network"`
	IP      string `json:"ip"`
}

// Usage is the resource usage of a running container.
type Usage struct {
	CPU float64 `json:"cpu"` // % of the whole machine
	Mem uint64  `json:"mem"` // bytes
	Rx  float64 `json:"rx"`  // download, bytes/second
	Tx  float64 `json:"tx"`
}

// Engine is the rest of Docker's resources.
type Engine struct {
	Version  string    `json:"version"`
	Compose  string    `json:"compose"`
	Root     string    `json:"root"` // new projects are placed here
	Projects []Project `json:"projects"`
	Ifaces   []Iface   `json:"ifaces"`
	Images   []Image   `json:"images"`
	Volumes  []Volume  `json:"volumes"`
	Networks []Network `json:"networks"`
	Auto     []string  `json:"auto"` // containers and projects that update automatically
}

type Image struct {
	ID        string   `json:"id"`
	Tags      []string `json:"tags"`
	Size      uint64   `json:"size"`
	CreatedAt int64    `json:"createdAt"`
}

type Volume struct {
	Name      string `json:"name"`
	Driver    string `json:"driver"`
	Path      string `json:"path"`
	CreatedAt int64  `json:"createdAt"`
	Project   string `json:"project"`
}

type Network struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Driver   string `json:"driver"`
	Subnet   string `json:"subnet"`
	Gateway  string `json:"gateway"`
	Internal bool   `json:"internal"`
	Project  string `json:"project"`
	Parent   string `json:"parent"`  // network interface used by macvlan
	IPRange  string `json:"ipRange"` // address range allocated to containers
}
