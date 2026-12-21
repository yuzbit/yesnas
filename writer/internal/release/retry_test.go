package release

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A connection that drops is tried again, carrying on from where it stopped; after three failures the error is kept.
func TestDownloadRetries(t *testing.T) {
	old := retryWait
	retryWait = time.Millisecond
	defer func() { retryWait = old }()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())

	data := []byte(strings.Repeat("yesnas", 2000))
	sum := sha256.Sum256(data)
	serve := func(fails int32) (*httptest.Server, *atomic.Int32) {
		var n atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			from := 0
			if v, ok := strings.CutPrefix(r.Header.Get("Range"), "bytes="); ok {
				from, _ = strconv.Atoi(strings.TrimSuffix(v, "-"))
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, len(data)-1, len(data)))
				w.Header().Set("Content-Length", strconv.Itoa(len(data)-from))
				w.WriteHeader(http.StatusPartialContent)
			} else {
				w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			}
			if n.Add(1) <= fails {
				// send part of it, then drop the connection
				w.Write(data[from : from+1000])
				w.(http.Flusher).Flush()
				c, _, _ := w.(http.Hijacker).Hijack()
				c.Close()
				return
			}
			w.Write(data[from:])
		}))
		t.Cleanup(srv.Close)
		return srv, &n
	}

	srv, n := serve(2)
	r := &Release{Version: "9.9.1", Build: 1, File: File{URL: srv.URL, Name: "a.img", Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:])}}
	if _, err := r.Download(context.Background(), nil, nil); err != nil {
		t.Fatalf("after two drops: %v", err)
	}
	if n.Load() != 3 {
		t.Fatalf("%d requests, want 3", n.Load())
	}

	srv, n = serve(100)
	r = &Release{Version: "9.9.2", Build: 1, File: File{URL: srv.URL, Name: "a.img", Size: int64(len(data)) * 10, SHA256: "00"}}
	_, err := r.Download(context.Background(), nil, nil)
	if !errors.Is(err, ErrDownload) && !errors.Is(err, ErrOffline) {
		t.Fatalf("got %v", err)
	}
	if n.Load() != tries {
		t.Fatalf("%d requests, want %d", n.Load(), tries)
	}
}
