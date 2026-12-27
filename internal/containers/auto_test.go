package containers

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"yesnas/internal/events"
)

type notes struct{ list []string }

func (n *notes) Record(_ events.Level, _, msg string) { n.list = append(n.list, msg) }

// A registry too busy at first is asked again later, only about what it didn't give out; when it stays busy, the log says so.
func TestAutoUpdateAgain(t *testing.T) {
	pulls, waits := pullWaits, autoWaits
	pullWaits, autoWaits = nil, []time.Duration{time.Millisecond, time.Millisecond}
	defer func() { pullWaits, autoWaits = pulls, waits }()

	for name, c := range map[string]struct{ busy, asked, noted int }{
		"passes": {busy: 2, asked: 3},
		"stays":  {busy: 99, asked: 3, noted: 1},
		"free":   {busy: 0, asked: 1},
	} {
		sock := filepath.Join(t.TempDir(), "d.sock")
		l, err := net.Listen("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		asked := map[string]int{}
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.URL.Path == "/images/create":
				image := r.URL.Query().Get("fromImage")
				asked[image]++
				if image == "x/busy:latest" && asked[image] <= c.busy {
					_ = json.NewEncoder(w).Encode(map[string]string{"error": "toomanyrequests: retry-after: 820.815µs, allowed: 44000/minute"})
				}
			case strings.HasSuffix(r.URL.Path, "/json"): // nothing newer
				_, _ = w.Write([]byte(`{"Id":"sha256:same"}`))
			}
		}))
		srv.Listener = l
		srv.Start()
		rec := &notes{}
		s := &Service{docker: NewDocker(sock), rec: rec}
		s.prefs.Store(&Prefs{Auto: []string{autoContainer("busy"), autoContainer("calm")}})
		s.current.Store(&[]Container{
			{Name: "busy", Image: "x/busy:latest", ImageID: "sha256:same", State: "running"},
			{Name: "calm", Image: "x/calm:latest", ImageID: "sha256:same", State: "running"},
			{Name: "off", Image: "x/off:latest", ImageID: "sha256:same", State: "running"},
		})
		s.updateAll(t.Context())
		srv.Close()
		if asked["x/busy:latest"] != c.asked || asked["x/calm:latest"] != 1 || asked["x/off:latest"] != 0 || len(rec.list) != c.noted {
			t.Errorf("%s: asked %v, noted %v", name, asked, rec.list)
		}
	}
}
