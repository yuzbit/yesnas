package containers

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewerImage(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "d.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	remote := map[string]string{"lscr.io/linuxserver/jackett:latest": "sha256:new", "yuzbit/download:latest": "sha256:same"}
	asked := 0
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch p := r.URL.Path; {
		case strings.HasPrefix(p, "/distribution/"):
			asked++
			ref := strings.TrimSuffix(strings.TrimPrefix(p, "/distribution/"), "/json")
			if d, ok := remote[ref]; ok {
				_ = json.NewEncoder(w).Encode(map[string]any{"Descriptor": map[string]string{"digest": d}})
				return
			}
			w.WriteHeader(http.StatusNotFound)
		case p == "/images/sha256:j/json":
			_, _ = w.Write([]byte(`{"Created":"2026-12-18T07:03:30Z","RepoDigests":["lscr.io/linuxserver/jackett@sha256:old"],"Config":{"Labels":{"org.opencontainers.image.version":"v0.25.212-ls70"}}}`))
		case p == "/images/sha256:d/json":
			_, _ = w.Write([]byte(`{"Created":"2026-12-22T01:00:00Z","RepoDigests":["yuzbit/download@sha256:same"],"Config":{"Labels":{}}}`))
		case p == "/images/sha256:l/json": // built here
			_, _ = w.Write([]byte(`{"Created":"2026-12-01T00:00:00Z","RepoDigests":[],"Config":{"Labels":{}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	srv.Listener = l
	srv.Start()
	defer srv.Close()

	s := &Service{docker: NewDocker(sock), changed: make(chan struct{}, 1)}
	s.ups.images, s.ups.remote = map[string]imageInfo{}, map[string]string{}
	list := []Container{
		{Name: "downloads-jackett-1", Image: "lscr.io/linuxserver/jackett:latest", ImageID: "sha256:j", Project: "downloads"},
		{Name: "downloads-server-1", Image: "yuzbit/download", ImageID: "sha256:d", Project: "downloads"},
		{Name: "mine", Image: "mine:local", ImageID: "sha256:l"},
	}
	s.versions(t.Context(), list)
	if list[0].Version != "v0.25.212-ls70" || list[0].Built == 0 || list[0].Newer {
		t.Fatalf("before looking: %+v", list[0])
	}
	if newer, known := s.lookUp(t.Context(), list[1:2]); newer || !known {
		t.Fatalf("download: newer %v known %v", newer, known)
	}
	if newer, known := s.lookUp(t.Context(), list[2:]); newer || known {
		t.Fatalf("local image: newer %v known %v", newer, known)
	}
	if newer, known := s.lookUp(t.Context(), list); !newer || !known {
		t.Fatalf("all: newer %v known %v", newer, known)
	}
	if asked != 3 { // the image built here isn't asked about
		t.Fatalf("asked the registry %d times", asked)
	}
	s.versions(t.Context(), list)
	if !list[0].Newer || list[1].Newer || list[2].Newer {
		t.Fatalf("newer: %v %v %v", list[0].Newer, list[1].Newer, list[2].Newer)
	}
	// after updating, the container runs an image pulled as the new digest
	list[0].ImageID = "sha256:j2"
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"Created":"2026-12-22T07:03:30Z","RepoDigests":["lscr.io/linuxserver/jackett@sha256:new"],"Config":{"Labels":{}}}`))
	})
	s.versions(t.Context(), list)
	if list[0].Newer {
		t.Fatal("still newer after updating")
	}
}
