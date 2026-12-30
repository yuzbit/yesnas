package search

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/lib/pq"
	"golang.org/x/sys/unix"

	"yesnas/internal/files"
)

// date notes when files on local storage were put there, and when photos and videos were taken. A change to a file makes it new again.
func (s *Service) date(ctx context.Context) {
	roots := []string{}
	for _, p := range s.places() {
		if !remote(p) {
			roots = append(roots, strings.TrimSuffix(p.Path, "/")+"/")
		}
	}
	for ctx.Err() == nil {
		paths, added, taken, err := s.undated(ctx, roots)
		if err == nil && len(paths) > 0 {
			_, err = s.db.ExecContext(ctx, `UPDATE search SET added = n.added, taken = n.taken
				FROM unnest($1::text[], $2::bigint[], $3::bigint[]) n(path, added, taken) WHERE search.path = n.path`, pq.Array(paths), pq.Array(added), pq.Array(taken))
		}
		if err != nil {
			if ctx.Err() == nil {
				slog.Warn("search dates", "err", err)
			}
			return
		}
		if len(paths) == 0 {
			return
		}
	}
}

// undated reads the dates of the next files that have none yet, newest first. Every one of them gets an answer, so none comes back.
func (s *Service) undated(ctx context.Context, roots []string) (paths []string, added, taken []int64, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT path, size, mtime FROM search WHERE added IS NULL AND NOT dir
		AND EXISTS (SELECT FROM unnest($1::text[]) r WHERE starts_with(path, r)) ORDER BY mtime DESC LIMIT 200`, pq.Array(roots))
	if err != nil {
		return nil, nil, nil, err
	}
	defer rows.Close()
	var sizes []int64
	for rows.Next() {
		var path string
		var size, mtime int64
		if err := rows.Scan(&path, &size, &mtime); err != nil {
			return nil, nil, nil, err
		}
		paths, sizes, added = append(paths, path), append(sizes, size), append(added, mtime)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, nil, err
	}
	for i, path := range paths {
		if at := born(path); at > 0 {
			added[i] = at
		}
		taken = append(taken, takenAt(ctx, path, sizes[i]))
	}
	return paths, added, taken, ctx.Err()
}

// born is when the file came to be on this storage; 0 when the file system doesn't say.
func born(path string) int64 {
	var st unix.Statx_t
	if unix.Statx(unix.AT_FDCWD, path, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_BTIME, &st) != nil || st.Mask&unix.STATX_BTIME == 0 || st.Btime.Sec <= 0 {
		return 0
	}
	return st.Btime.Sec*1000 + int64(st.Btime.Nsec)/1e6
}

// takenAt is when a photo or video was taken, as the camera wrote it into the file; 0 when it doesn't say.
func takenAt(ctx context.Context, path string, size int64) int64 {
	switch files.Kind(filepath.Base(path), size) {
	case "image":
		f, err := os.Open(path)
		if err != nil {
			return 0
		}
		defer f.Close()
		return photoDate(f, strings.ToLower(filepath.Ext(path)))
	case "video":
		return videoDate(ctx, path)
	}
	return 0
}

func videoDate(ctx context.Context, path string) int64 {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	const apple = "com.apple.quicktime.creationdate" // where it was taken, with the time zone
	out, err := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-protocol_whitelist", "file", "-show_entries", "format_tags=creation_time,"+apple, "-of", "json", "file:"+path).Output()
	var got struct {
		Format struct {
			Tags map[string]string `json:"tags"`
		} `json:"format"`
	}
	if err != nil || json.Unmarshal(out, &got) != nil {
		return 0
	}
	for _, v := range []string{got.Format.Tags[apple], got.Format.Tags["creation_time"]} {
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05-0700"} {
			if at, err := time.Parse(layout, v); err == nil && at.Year() > 1980 { // cameras without a clock write 1904 or 1970
				return at.UnixMilli()
			}
		}
	}
	return 0
}

var (
	// the start of the camera's notes: in JPEG and HEIC, and in PNG
	notes  = regexp.MustCompile(`(?:Exif\x00\x00|eXIf)(?:II\*\x00|MM\x00\*)`)
	rawExt = regexp.MustCompile(`^\.(tiff?|dng|nef|arw|cr2|pef|srw)$`)
)

// photoDate finds the camera's notes in a picture and reads the date in them.
func photoDate(f io.ReaderAt, ext string) int64 {
	if rawExt.MatchString(ext) { // the whole file has the form of the notes
		return noteDate(f, 0)
	}
	most := int64(256 << 10)
	if ext == ".heic" || ext == ".heif" || ext == ".avif" { // may be after the picture
		most = 16 << 20
	}
	const step, over = 256 << 10, 16
	buf := make([]byte, step+over)
	for at := int64(0); at < most; at += step {
		n, err := f.ReadAt(buf, at)
		if m := notes.FindIndex(buf[:n]); m != nil {
			return noteDate(f, at+int64(m[1])-4)
		}
		if err != nil {
			return 0
		}
	}
	return 0
}

// noteDate reads when the picture was taken from the notes that begin at base.
func noteDate(f io.ReaderAt, base int64) int64 {
	head := make([]byte, 8)
	if _, err := f.ReadAt(head, base); err != nil {
		return 0
	}
	var order binary.ByteOrder = binary.LittleEndian
	if head[0] == 'M' {
		order = binary.BigEndian
	}
	// the entries of one table: tag → its value, or where that is
	table := func(at uint32) map[uint16][]byte {
		count := make([]byte, 2)
		if _, err := f.ReadAt(count, base+int64(at)); err != nil {
			return nil
		}
		all := make([]byte, 12*min(int(order.Uint16(count)), 500))
		n, _ := f.ReadAt(all, base+int64(at)+2)
		out := map[uint16][]byte{}
		for i := 0; i+12 <= n; i += 12 {
			out[order.Uint16(all[i:])] = all[i+4 : i+12]
		}
		return out
	}
	const more, original, digitized, zone = 0x8769, 0x9003, 0x9004, 0x9011
	to, ok := table(order.Uint32(head[4:]))[more]
	if !ok {
		return 0
	}
	exif := table(order.Uint32(to[4:]))
	text := func(tag uint16) string {
		v, ok := exif[tag]
		if !ok {
			return ""
		}
		n := order.Uint32(v)
		if n <= 4 || n > 64 {
			return ""
		}
		b := make([]byte, n)
		if _, err := f.ReadAt(b, base+int64(order.Uint32(v[4:]))); err != nil {
			return ""
		}
		return string(bytes.TrimRight(b, "\x00 "))
	}
	for _, tag := range []uint16{original, digitized} {
		v := text(tag)
		if at, err := time.Parse("2006:01:02 15:04:05-07:00", v+text(zone)); err == nil && at.Year() > 1900 {
			return at.UnixMilli()
		}
		if at, err := time.ParseInLocation("2006:01:02 15:04:05", v, time.Local); err == nil && at.Year() > 1900 {
			return at.UnixMilli()
		}
	}
	return 0
}
