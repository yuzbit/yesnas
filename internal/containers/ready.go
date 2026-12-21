package containers

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"yesnas/internal/httpx"
)

// readyClient asks an app's own web page; it doesn't follow redirects (a sign-in redirect already means the page is up)
var readyClient = &http.Client{
	Timeout:       3 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// ready says whether the web page on a port answers yet: an app is often running a while before its page does.
// Only ports a running container publishes can be asked about.
func (s *Service) ready(w http.ResponseWriter, r *http.Request) {
	port, err := strconv.ParseUint(r.URL.Query().Get("port"), 10, 16)
	if err != nil || !s.published(uint16(port)) {
		httpx.Fail(w, http.StatusBadRequest, "Unknown port")
		return
	}
	httpx.JSON(w, map[string]bool{"ready": answers(r.Context(), int(port))})
}

func (s *Service) published(port uint16) bool {
	for _, c := range *s.current.Load() {
		for _, p := range c.Ports {
			if p.Host == port && c.State == "running" {
				return true
			}
		}
	}
	return false
}

// answers: any reply below 500 counts; while starting, apps behind their own proxy often reply 502
func answers(ctx context.Context, port int) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+strconv.Itoa(port)+"/", nil)
	if err != nil {
		return false
	}
	res, err := readyClient.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	return res.StatusCode < 500
}
