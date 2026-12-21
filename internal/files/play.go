package files

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"yesnas/internal/httpx"
)

// Videos the browser can't open as they are (mkv and the like) are played through ffmpeg: it moves the picture
// and sound into fragmented MP4 without re-encoding when the browser knows the codec, and re-encodes to H.264
// when it doesn't. Text subtitles are turned into WebVTT. The page feeds the stream to Media Source, so seeking
// asks for a new stream from that point; timestamps stay those of the file.

// streams caps how many videos are played this way at once; re-encoding is far heavier, so it has fewer places
var (
	copySlots   = make(chan struct{}, 6)
	encodeSlots = make(chan struct{}, 2)
)

var textSubs = map[string]bool{"ass": true, "ssa": true, "subrip": true, "srt": true, "mov_text": true, "webvtt": true, "text": true}

type probed struct {
	Format struct {
		Duration string `json:"duration"`
	} `json:"format"`
	Streams []struct {
		Codec   string `json:"codec_name"`
		Type    string `json:"codec_type"`
		Profile string `json:"profile"`
		Level   int    `json:"level"`
		Tags    struct {
			Language string `json:"language"`
			Title    string `json:"title"`
		} `json:"tags"`
		Disposition struct {
			Default int `json:"default"`
		} `json:"disposition"`
	} `json:"streams"`
}

// Sub is one text subtitle track of a video
type Sub struct {
	I    int    `json:"i"` // its number among the subtitle tracks
	Name string `json:"name"`
	Lang string `json:"lang"`
	On   bool   `json:"on"` // the file marks it as the default
}

// Playing tells the page how to play a video through ffmpeg
type Playing struct {
	Duration float64 `json:"duration"`
	Copy     string  `json:"copy"` // Media Source type of the stream without re-encoding; empty when the codec can't be moved as it is
	Encode   string  `json:"encode"`
	Subs     []Sub   `json:"subs"`
}

func probe(ctx context.Context, path string) (*Playing, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-protocol_whitelist", "file", "-show_entries",
		"format=duration:stream=codec_name,codec_type,profile,level:stream_tags=language,title:stream_disposition=default", "-of", "json", "file:"+path).Output()
	if err != nil {
		return nil, errors.New("Couldn't read this video")
	}
	var p probed
	if err := json.Unmarshal(out, &p); err != nil {
		return nil, errors.New("Couldn't read this video")
	}
	pl := &Playing{Subs: []Sub{}, Encode: `video/mp4; codecs="avc1.640028,mp4a.40.2"`}
	pl.Duration, _ = strconv.ParseFloat(p.Format.Duration, 64)
	video, subs := false, 0
	for _, s := range p.Streams {
		switch s.Type {
		case "video":
			if video || s.Codec == "mjpeg" || s.Codec == "png" { // cover pictures count as video too
				continue
			}
			video = true
			if c := codecString(s.Codec, s.Profile, s.Level); c != "" {
				pl.Copy = `video/mp4; codecs="` + c + `,mp4a.40.2"`
			}
		case "subtitle":
			if textSubs[s.Codec] {
				name := s.Tags.Title
				if name == "" {
					name = s.Tags.Language
				}
				pl.Subs = append(pl.Subs, Sub{I: subs, Name: name, Lang: s.Tags.Language, On: s.Disposition.Default == 1})
			}
			subs++
		}
	}
	if !video {
		return nil, errors.New("Couldn't read this video")
	}
	return pl, nil
}

// codecString is the RFC 6381 name of a video codec that can go into MP4 unchanged
func codecString(codec, profile string, level int) string {
	switch codec {
	case "h264":
		p := map[string]string{"Baseline": "42", "Constrained Baseline": "42", "Main": "4d", "High": "64", "High 10": "6e", "High 4:2:2": "7a"}[profile]
		if p == "" || level <= 0 {
			return ""
		}
		return fmt.Sprintf("avc1.%s00%02x", p, level)
	case "hevc":
		if level <= 0 {
			level = 120
		}
		switch profile {
		case "Main":
			return fmt.Sprintf("hvc1.1.6.L%d.90", level)
		case "Main 10":
			return fmt.Sprintf("hvc1.2.4.L%d.90", level)
		}
	}
	return ""
}

func (s *Service) video(w http.ResponseWriter, r *http.Request) (string, bool) {
	path, err := absolute(r.URL.Query().Get("path"))
	if err == nil {
		err = s.check(r.Context(), path, false)
	}
	if err == nil {
		var st os.FileInfo
		if st, err = os.Stat(path); err == nil && (!st.Mode().IsRegular() || kindOf(path, st.Size()) != "video") {
			err = errors.New("Not a video or audio file")
		}
	}
	if err != nil {
		httpx.Fail(w, http.StatusNotFound, err.Error())
		return "", false
	}
	return path, true
}

// play describes a video for playing through ffmpeg
func (s *Service) play(w http.ResponseWriter, r *http.Request) {
	path, ok := s.video(w, r)
	if !ok {
		return
	}
	p, err := probe(r.Context(), path)
	if err != nil {
		httpx.Fail(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	httpx.JSON(w, p)
}

// stream sends the video from second t as fragmented MP4: copied (mode=copy) or re-encoded to H.264
func (s *Service) stream(w http.ResponseWriter, r *http.Request) {
	path, ok := s.video(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	t, _ := strconv.ParseFloat(q.Get("t"), 64)
	encode := q.Get("mode") != "copy"
	slots := copySlots
	if encode {
		slots = encodeSlots
	}
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	default:
		httpx.Fail(w, http.StatusServiceUnavailable, "Too many videos are playing. Try again later")
		return
	}
	args := []string{"-n10", "ffmpeg", "-nostdin", "-v", "error", "-protocol_whitelist", "file"}
	if t > 0 {
		args = append(args, "-ss", strconv.FormatFloat(t, 'f', 3, 64))
	}
	args = append(args, "-copyts", "-i", "file:"+path, "-map", "0:v:0", "-map", "0:a:0?", "-sn", "-dn")
	vc, ac := firstCodecs(r.Context(), path)
	switch {
	case encode:
		args = append(args, "-c:v", "libx264", "-preset", "veryfast", "-crf", "22", "-pix_fmt", "yuv420p", "-profile:v", "high", "-level", "4.0",
			"-vf", "scale='min(1920,iw)':-2", "-g", "48", "-threads", "4")
	case vc == "hevc":
		args = append(args, "-c:v", "copy", "-tag:v", "hvc1") // the name Safari and Chrome play HEVC in MP4 under
	default:
		args = append(args, "-c:v", "copy")
	}
	// AAC is the sound every browser plays in MP4; copy it when it already is
	if ac == "aac" {
		args = append(args, "-c:a", "copy")
	} else {
		args = append(args, "-c:a", "aac", "-b:a", "192k", "-ac", "2")
	}
	// frag_discont keeps the file's own timestamps, so a stream started later lands at the right place
	args = append(args, "-muxdelay", "0", "-avoid_negative_ts", "disabled", "-movflags", "frag_keyframe+empty_moov+default_base_moof+frag_discont", "-f", "mp4", "pipe:1")
	cmd := exec.CommandContext(r.Context(), "nice", args...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := cmd.Start(); err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "ffmpeg: "+err.Error())
		return
	}
	defer func() { _ = cmd.Wait() }()
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "no-store")
	rc := http.NewResponseController(w)
	buf := make([]byte, 256<<10)
	for {
		n, err := out.Read(buf)
		if n > 0 {
			_ = rc.SetWriteDeadline(time.Now().Add(2 * time.Minute)) // the page stops reading while it has enough ahead
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			_ = rc.Flush()
		}
		if err != nil { // the end, or ffmpeg stopped
			return
		}
	}
}

// firstCodecs names the codecs of the first picture and sound tracks
func firstCodecs(ctx context.Context, path string) (video, audio string) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for _, k := range []string{"v:0", "a:0"} {
		out, _ := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-protocol_whitelist", "file", "-select_streams", k, "-show_entries", "stream=codec_name", "-of", "csv=p=0", "file:"+path).Output()
		if k == "v:0" {
			video = strings.TrimSpace(string(out))
		} else {
			audio = strings.TrimSpace(string(out))
		}
	}
	return video, audio
}

// subtitle sends text subtitle track i as WebVTT
func (s *Service) subtitle(w http.ResponseWriter, r *http.Request) {
	path, ok := s.video(w, r)
	if !ok {
		return
	}
	i, err := strconv.Atoi(r.URL.Query().Get("i"))
	if err != nil || i < 0 {
		httpx.Fail(w, http.StatusBadRequest, "Invalid request")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "nice", "-n10", "ffmpeg", "-nostdin", "-v", "error", "-protocol_whitelist", "file", "-i", "file:"+path,
		"-map", "0:s:"+strconv.Itoa(i), "-f", "webvtt", "pipe:1").Output()
	if err != nil {
		httpx.Fail(w, http.StatusUnprocessableEntity, "Couldn't read these subtitles")
		return
	}
	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	_, _ = w.Write(out)
}
