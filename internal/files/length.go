package files

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"yesnas/internal/httpx"
)

// lengths is how long videos and audio play, in milliseconds. It is kept in memory until the file changes.
type lengths struct {
	mu   sync.Mutex
	last map[string]int64
	slot chan struct{} // number read at the same time
}

func (l *lengths) get(ctx context.Context, path string) (int64, error) {
	st, err := os.Stat(path)
	if err != nil {
		return 0, plain(err)
	}
	if k := kindOf(path, st.Size()); !st.Mode().IsRegular() || k != "video" && k != "audio" {
		return 0, errors.New("Not a video or audio file")
	}
	id := fmt.Sprintf("%s|%d|%d", path, st.Size(), st.ModTime().UnixNano())
	l.mu.Lock()
	ms, ok := l.last[id]
	l.mu.Unlock()
	if ok {
		return ms, nil
	}
	select {
	case l.slot <- struct{}{}:
		defer func() { <-l.slot }()
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-protocol_whitelist", "file", "-show_entries", "format=duration", "-of", "csv=p=0", "file:"+path).Output()
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	if err == nil { // damaged files are remembered as 0
		sec, _ := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
		ms = int64(sec * 1000)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.last == nil || len(l.last) > 20_000 {
		l.last = map[string]int64{}
	}
	l.last[id] = ms
	return ms, nil
}

func (s *Service) length(w http.ResponseWriter, r *http.Request) {
	path, err := absolute(r.URL.Query().Get("path"))
	if err == nil {
		err = s.check(r.Context(), path, false)
	}
	var ms int64
	if err == nil {
		ms, err = s.lengths.get(r.Context(), path)
	}
	if err != nil {
		httpx.Fail(w, http.StatusNotFound, err.Error())
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=3600")
	httpx.JSON(w, map[string]int64{"ms": ms})
}
