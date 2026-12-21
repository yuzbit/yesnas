package vm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDownload(t *testing.T) {
	body := strings.Repeat("yesnas", 100_000)
	sum := sha256.Sum256([]byte(body))
	cut := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if cut { // the first time gives only half
			cut = false
			w.Header().Set("Content-Length", "600000")
			_, _ = w.Write([]byte(body[:300_000]))
			return
		}
		http.ServeContent(w, r, "", time.Time{}, strings.NewReader(body))
	}))
	defer srv.Close()
	dir := t.TempDir()
	p, err := download(t.Context(), remote{srv.URL + "/a.iso", hex.EncodeToString(sum[:])}, dir, func(float64) {})
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != body {
		t.Error("wrong content")
	}
	if _, err := download(t.Context(), remote{srv.URL + "/b.iso", strings.Repeat("0", 64)}, dir, func(float64) {}); err == nil {
		t.Error("accepted a bad checksum")
	}
	if l, _ := filepath.Glob(dir + "/b.iso*"); len(l) != 0 {
		t.Error(l)
	}
}

// Delete only recognizes folders it created itself.
func TestWipe(t *testing.T) {
	s, dir := &Service{sockets: t.TempDir(), state: t.TempDir()}, t.TempDir()
	mine, other := filepath.Join(vmsIn(dir), "a-abcdefgh"), filepath.Join(vmsIn(dir), "a-hgfedcba")
	_ = os.MkdirAll(mine, 0o755)
	_ = os.MkdirAll(other, 0o755)
	s.wipe(VM{ID: "abcdefgh", Dir: other})
	s.wipe(VM{Dir: mine})
	for _, d := range []string{mine, other} {
		if _, err := os.Stat(d); err != nil {
			t.Error("removed", d)
		}
	}
	s.wipe(VM{ID: "abcdefgh", Dir: mine})
	if _, err := os.Stat(mine); err == nil {
		t.Error("kept")
	}
}

func TestArgs(t *testing.T) {
	s := &Service{sockets: "/run/x"}
	a := s.args(VM{ID: "abcdefgh", Kind: "linux", CPU: 2, RAM: 1024, MAC: "52:54:00:00:00:01", Dir: `/mnt/a, b"c`}, true, "")
	if !slices.ContainsFunc(a, func(x string) bool { return strings.Contains(x, `/mnt/a, b\"c/disk.qcow2`) }) || !slices.Contains(a, "tap,id=net,fd=3") || slices.Contains(a, "-S") {
		t.Error(a)
	}
}

// The official site's format may change: with YESNAS_TEST_IMAGES=1 it really queries, without downloading.
func TestImages(t *testing.T) {
	if os.Getenv("YESNAS_TEST_IMAGES") == "" {
		t.Skip()
	}
	for _, i := range Images {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		r, err := i.find(ctx)
		if err == nil {
			var res *http.Response
			if res, err = http.Head(r.url); err == nil && res.StatusCode != 200 {
				t.Error(res.Status)
			}
		}
		t.Log(i.Name, r, err)
		if err != nil {
			t.Error(i.Name, err)
		}
		cancel()
	}
}
