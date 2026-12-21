package security

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"yesnas/internal/httpx"
	"yesnas/internal/i18n"
)

// Candidate is an entry that can be picked directly when adding a "port reachable from the internet".
type Candidate struct {
	Port  int    `json:"port"`
	Name  string `json:"name"`
	Group string `json:"group"`           // YesNAS, share services, websites, containers
	Admin bool   `json:"admin,omitempty"` // admin page: follows when the port changes
	TCP   bool   `json:"tcp"`             // the protocols it uses, ticked when it is added
	UDP   bool   `json:"udp"`
}

func (s *Service) portRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/security/ports", func(w http.ResponseWriter, r *http.Request) {
		list := s.candidates(r.Context())
		for i := range list {
			list[i].Name, list[i].Group = i18n.R(r, list[i].Name), i18n.R(r, list[i].Group)
		}
		httpx.JSON(w, list)
	})
}

// candidates lists the ports this NAS is listening on that may be needed from the internet.
func (s *Service) candidates(ctx context.Context) []Candidate {
	on := listeningPorts()
	out := []Candidate{}
	if p := s.Admin(); p > 0 {
		out = append(out, Candidate{Port: p, Name: "YesNAS admin page", Group: "YesNAS", Admin: true, TCP: true})
	}
	ssh := sshPort()
	for _, c := range []Candidate{
		{Port: ssh, Name: "SSH", Group: "Sharing services", TCP: true},
		{Port: 445, Name: "SMB file sharing", Group: "Sharing services", TCP: true},
		{Port: 2049, Name: "NFS file sharing", Group: "Sharing services", TCP: true, UDP: true},
		{Port: 21, Name: "FTP", Group: "Sharing services", TCP: true},
		{Port: 80, Name: "Website HTTP", Group: "Websites", TCP: true},
		{Port: 443, Name: "Website HTTPS", Group: "Websites", TCP: true},
	} {
		if on[strconv.Itoa(c.Port)] {
			out = append(out, c)
		}
	}
	for _, c := range containerPorts(ctx) {
		if !slices.ContainsFunc(out, func(o Candidate) bool { return o.Port == c.Port }) {
			out = append(out, c)
		}
	}
	return out
}

// sshPort reads the port from the sshd settings; 22 if unset.
func sshPort() int {
	files, _ := filepath.Glob("/etc/ssh/sshd_config.d/*.conf")
	for _, f := range append(files, "/etc/ssh/sshd_config") {
		b, _ := os.ReadFile(f)
		for line := range strings.Lines(string(b)) {
			x := strings.Fields(line)
			if len(x) == 2 && strings.EqualFold(x[0], "Port") {
				if n, err := strconv.Atoi(x[1]); err == nil {
					return n // sshd uses the first value that appears
				}
			}
		}
	}
	return 22
}

// containerPorts are the container ports mapped onto all network interfaces; ones bound only to 127.0.0.1 cannot be reached from the internet anyway.
func containerPorts(ctx context.Context) []Candidate {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, "docker", "ps", "--format", "{{.Names}}\t{{.Ports}}").Output()
	if err != nil {
		return nil
	}
	return parseDockerPorts(string(b))
}

// parseDockerPorts reads the ports from docker ps, e.g. openspeedtest	0.0.0.0:9000->3000/tcp, [::]:9000->3000/tcp
func parseDockerPorts(text string) []Candidate {
	var out []Candidate
	for line := range strings.Lines(text) {
		name, ports, _ := strings.Cut(strings.TrimSpace(line), "\t")
		for _, p := range strings.Split(ports, ", ") {
			host, _, ok := strings.Cut(p, "->")
			if !ok || strings.HasPrefix(host, "127.") || strings.HasPrefix(host, "[::1]") {
				continue
			}
			n, err := strconv.Atoi(host[strings.LastIndex(host, ":")+1:])
			if err != nil {
				continue
			}
			udp := strings.HasSuffix(p, "/udp")
			if i := slices.IndexFunc(out, func(c Candidate) bool { return c.Port == n }); i >= 0 {
				// the same port published again, as IPv6 or for the other protocol
				out[i].TCP, out[i].UDP = out[i].TCP || !udp, out[i].UDP || udp
				continue
			}
			out = append(out, Candidate{Port: n, Name: name, Group: "Containers", TCP: !udp, UDP: udp})
		}
	}
	return out
}
