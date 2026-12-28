package files

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	"yesnas/internal/httpx"
)

var (
	imageExt = regexp.MustCompile(`(?i)\.(jpe?g|png|gif|webp|heic|heif|avif|bmp|tiff?)$`)
	videoExt = regexp.MustCompile(`(?i)\.(mp4|mov|mkv|avi|webm|m4v|ts|m2ts|wmv|flv)$`)
	pdfExt   = regexp.MustCompile(`(?i)\.pdf$`)
)

const maxPDF = 64 << 20 // it is read into memory

// thumbs generates thumbnails with ffmpeg and caches them on the drive; they are regenerated after the file changes.
type thumbs struct {
	dir  string
	slot chan struct{} // number generated at the same time
	page chan struct{} // the same for documents, which take more memory
}

func newThumbs() *thumbs {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = os.TempDir()
	}
	return &thumbs{filepath.Join(dir, "yesnas", "thumbs"), make(chan struct{}, 3), make(chan struct{}, 1)}
}

var sizes = map[string]int{"s": 400, "l": 1920}

func (t *thumbs) get(ctx context.Context, path, size string) (string, error) {
	px, ok := sizes[size]
	if !ok {
		return "", errors.New("Invalid size")
	}
	video, pdf := videoExt.MatchString(path), pdfExt.MatchString(path)
	if !video && !pdf && !imageExt.MatchString(path) {
		return "", errors.New("No thumbnail")
	}
	st, err := os.Stat(path)
	if err != nil {
		return "", plain(err)
	}
	if !st.Mode().IsRegular() || pdf && st.Size() > maxPDF {
		return "", errors.New("No thumbnail")
	}
	id := fmt.Appendf(nil, "%s|%d|%d|%d", path, st.Size(), st.ModTime().UnixNano(), px)
	if heicExt.MatchString(path) {
		id = append(id, "|2"...) // old ones had only one small piece
	}
	sum := sha256.Sum256(id)
	name := hex.EncodeToString(sum[:16])
	out := filepath.Join(t.dir, name[:2], name+".jpg")
	if exists(out) {
		return out, nil
	}
	slot := t.slot
	if pdf {
		slot = t.page
	}
	select {
	case slot <- struct{}{}:
		defer func() { <-slot }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	if exists(out) {
		return out, nil
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o700); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tmp := out + "." + newID()
	defer os.Remove(tmp)
	if pdf {
		if err := pdfCover(ctx, path, tmp, px); err != nil {
			return "", err
		}
		return out, os.Rename(tmp, out)
	}
	fit := resize(ctx, path, px)
	// only local files may be read: formats like playlists reference other addresses
	make := func(seek ...string) error {
		args := append([]string{"-nostdin", "-v", "error", "-protocol_whitelist", "file", "-threads", "2"}, seek...)
		args = append(append(args, "-i", "file:"+path), fit...)
		args = append(args, "-frames:v", "1", "-q:v", "4", "-f", "mjpeg", "-y", tmp)
		b, err := exec.CommandContext(ctx, "ffmpeg", args...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("ffmpeg: %w %.200s", err, b)
		}
		if st, err := os.Stat(tmp); err != nil || st.Size() == 0 {
			return errors.New("No image")
		}
		return nil
	}
	if video {
		err = make("-ss", "5")
	}
	if !video || err != nil { // for videos under 5 seconds, take the first frame
		err = make()
	}
	if err != nil {
		return "", err
	}
	return out, os.Rename(tmp, out)
}

// pdfCover draws the first page in another process, so a corrupt file cannot take down this program.
func pdfCover(ctx context.Context, path, out string, px int) error {
	exe := fmt.Sprintf("/proc/%d/exe", os.Getpid()) // the original file has been replaced after an update
	cmd := exec.CommandContext(ctx, "nice", "-n10", exe, "pdf-cover", path, out, strconv.Itoa(px))
	cmd.Env = append(os.Environ(), "GOMEMLIMIT=600MiB")
	if b, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("pdf: %w %.200s", err, b)
	}
	return nil
}

func (s *Service) thumb(w http.ResponseWriter, r *http.Request) {
	path, err := absolute(r.URL.Query().Get("path"))
	if err == nil {
		err = s.check(r.Context(), path, false)
	}
	if err == nil {
		path, err = s.thumbs.get(r.Context(), path, r.URL.Query().Get("size"))
	}
	if err != nil {
		httpx.Fail(w, http.StatusNotFound, err.Error())
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeFile(w, r, path)
}
