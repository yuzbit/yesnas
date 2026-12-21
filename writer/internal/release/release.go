// Package release finds the latest YesNAS image in the release center (up.yuzbit.com), downloads it into a local cache
// and checks it. It follows the same rules as yesnas/internal/update: the release notes must carry a valid ed25519 signature
// before anything in them is used, and a file only counts when its size and sha256 match the signed notes.
package release

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const App = "yesnas"

// Self is this app's own ID at the release center, used to look for a newer YesNAS Writer.
const Self = "yesnas-writer"

// Image is the platform written to USB drives; ISO is the image for virtual machines, only used to recognize local files.
const (
	Image = "usb-amd64"
	ISO   = "iso-amd64"
)

// The release center's address and signing public key; the same key YesNAS itself trusts.
var (
	server    = "https://up.yuzbit.com"
	publicKey = "Q78fRO50Ei63pOnjixkw1XsEx3rEa5EaR6/afNyfh70="
	key       = mustKey(publicKey)
)

func mustKey(s string) ed25519.PublicKey {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) != ed25519.PublicKeySize {
		panic("bad release key")
	}
	return b
}

// Error codes the UI translates.
var (
	ErrOffline      = errors.New("offline")
	ErrBadSignature = errors.New("bad_signature")
	ErrNotFound     = errors.New("not_found")
	ErrDownload     = errors.New("download")
	ErrChecksum     = errors.New("checksum")
)

// Signed is what the release center returns: the original release notes and their signature.
type Signed struct {
	Manifest  string `json:"manifest"`
	Signature string `json:"signature"`
	KeyID     string `json:"keyId"`
}

type Manifest struct {
	App         string `json:"app"`
	Channel     string `json:"channel"`
	Version     string `json:"version"`
	Build       int64  `json:"build"`
	PublishedAt string `json:"publishedAt"`
	Files       []File `json:"files"`
}

type File struct {
	Platform string `json:"platform"`
	Name     string `json:"name"`
	URL      string `json:"url"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256"`
}

// Release is one verified image: the version it belongs to and the file to download.
type Release struct {
	Version     string `json:"version"`
	Build       int64  `json:"build"`
	PublishedAt string `json:"publishedAt"`
	File        File   `json:"file"`
	signed      Signed
}

// Verify checks the signature, then parses the release notes. If the signature is wrong the content is not looked at.
func (s Signed) Verify() (Manifest, error) { return s.verify(App) }

func (s Signed) verify(app string) (Manifest, error) {
	var m Manifest
	sig, err := base64.StdEncoding.DecodeString(s.Signature)
	if err != nil || !ed25519.Verify(key, []byte(s.Manifest), sig) {
		return m, ErrBadSignature
	}
	if err := json.Unmarshal([]byte(s.Manifest), &m); err != nil || m.App != app {
		return m, ErrBadSignature
	}
	return m, nil
}

// client has no overall timeout (an image takes minutes); connecting gives up after 8 seconds, so an unreachable
// server is reported quickly, and a download that stops receiving is ended by stall.
var client = &http.Client{Transport: &http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	DialContext:           (&net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
	TLSHandshakeTimeout:   8 * time.Second,
	ResponseHeaderTimeout: 15 * time.Second,
	IdleConnTimeout:       90 * time.Second,
	ForceAttemptHTTP2:     true,
}}

// Latest asks for the newest stable image of a platform. Only the platform is sent, nothing about this computer.
func Latest(ctx context.Context, platform string) (*Release, error) {
	return latest(ctx, App, url.Values{"platform": {platform}})
}

// Update looks for a YesNAS Writer newer than this copy's version. It returns nil when this copy is the newest
// (or Writer has no release yet). The download link must be on dl.yuzbit.com over https. The check carries this
// copy's version and the random device id, which is how the release center counts the versions in use.
func Update(ctx context.Context, version string) (*Release, error) {
	build := BuildOf(version)
	q := url.Values{"platform": {Desktop}, "version": {version}, "build": {fmt.Sprint(build)}}
	if d := Device(); d != "" {
		q.Set("device", d)
	}
	r, err := latest(ctx, Self, q)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if r.Build <= build || !strings.HasPrefix(r.File.URL, "https://dl.yuzbit.com/") {
		return nil, nil
	}
	return r, nil
}

// History asks for the newest n stable images of a platform, newest first, the latest included. Each is signed
// like the latest one and checked the same way; one that fails is left out rather than failing the list.
func History(ctx context.Context, platform string, n int) ([]*Release, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	q := url.Values{"platform": {platform}, "limit": {fmt.Sprint(n)}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server+"/v1/"+App+"/stable/history?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, ErrOffline
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return nil, ErrNotFound // a release center without the list yet
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: status %d", ErrOffline, res.StatusCode)
	}
	var body struct{ Releases []Signed }
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&body); err != nil {
		return nil, ErrBadSignature
	}
	var out []*Release
	for _, s := range body.Releases {
		m, err := s.verify(App)
		if err != nil {
			continue
		}
		if r, err := pick(m, platform, s); err == nil {
			out = append(out, r)
		}
	}
	return out, nil
}

// BuildOf turns a version like 1.2.3 into its build number, 1002003, the way YesNAS numbers its builds.
func BuildOf(version string) int64 {
	var a, b, c int64
	if n, _ := fmt.Sscanf(version, "%d.%d.%d", &a, &b, &c); n != 3 {
		return 0
	}
	return a*1000000 + b*1000 + c
}

func latest(ctx context.Context, app string, q url.Values) (*Release, error) {
	platform := q.Get("platform")
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server+"/v1/"+app+"/stable?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, ErrOffline
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return nil, ErrNotFound
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: status %d", ErrOffline, res.StatusCode)
	}
	var s Signed
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&s); err != nil {
		return nil, ErrBadSignature
	}
	m, err := s.verify(app)
	if err != nil {
		return nil, err
	}
	r, err := pick(m, platform, s)
	if err == nil && app == App {
		save(platform, s)
	}
	return r, err
}

func pick(m Manifest, platform string, s Signed) (*Release, error) {
	for _, f := range m.Files {
		if f.Platform == platform && f.URL != "" && f.Size > 0 && len(f.SHA256) == 64 && safeName(f.Name) {
			f.SHA256 = strings.ToLower(f.SHA256)
			return &Release{Version: m.Version, Build: m.Build, PublishedAt: m.PublishedAt, File: f, signed: s}, nil
		}
	}
	return nil, ErrNotFound
}

// safeName accepts a plain file name, so the name from the notes can't point outside the cache.
func safeName(n string) bool {
	return n != "" && n == filepath.Base(n) && n != "." && n != ".." && !strings.ContainsAny(n, `/\`)
}

// Progress reports bytes done out of total.
type Progress func(done, total int64)

// CacheDir is where downloaded images are kept, one folder per build.
func CacheDir() (string, error) {
	d, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "YesNAS Writer"), nil
}

// Path is where this release's image is stored in the cache.
func (r *Release) Path() (string, error) {
	d, err := CacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, fmt.Sprintf("%s-%d", r.Version, r.Build), r.File.Name), nil
}

// tries is how many times a download is attempted before giving up, waiting retryWait, then twice that, in between.
const tries = 3

var retryWait = 2 * time.Second

// Download makes sure the image is in the cache and matches its checksum, resuming a partial download.
// A file already in the cache is checked again rather than trusted.
func (r *Release) Download(ctx context.Context, check, fetch Progress) (string, error) {
	path, err := r.Path()
	if err != nil {
		return "", err
	}
	if fi, err := os.Stat(path); err == nil && fi.Size() == r.File.Size {
		sum, err := HashFile(ctx, path, check)
		if err != nil {
			return "", err
		}
		if sum == r.File.SHA256 {
			return path, nil
		}
		_ = os.Remove(path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	part := path + ".part"
	// a dropped or stalled connection is tried again a few times, carrying on from what already arrived
	for try := 1; ; try++ {
		err = r.fetch(ctx, part, fetch)
		if err == nil {
			break
		}
		if try == tries || !(errors.Is(err, ErrOffline) || errors.Is(err, ErrDownload)) || ctx.Err() != nil {
			return "", err
		}
		log.Printf("download: %v; trying again (%d of %d)", err, try+1, tries)
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(retryWait * time.Duration(try)):
		}
	}
	if err := os.Rename(part, path); err != nil {
		return "", err
	}
	if b, err := json.Marshal(r.signed); err == nil {
		_ = os.WriteFile(filepath.Join(filepath.Dir(path), "release.json"), b, 0o644)
	}
	return path, nil
}

func (r *Release) fetch(ctx context.Context, part string, progress Progress) error {
	f, err := os.OpenFile(part, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	have, _ := f.Seek(0, io.SeekEnd)
	if have > r.File.Size {
		have = 0
	}
	h := sha256.New()
	if have > 0 {
		// hash what is already there, then continue from its end
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if _, err := io.CopyN(h, f, have); err != nil {
			return err
		}
	}
	// a connection that stops sending is given up after stall, so the progress never freezes for good
	outer := ctx
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	idle := time.AfterFunc(stall, cancel)
	defer idle.Stop()
	stalled := func(err error) error {
		if outer.Err() != nil {
			return outer.Err()
		}
		if ctx.Err() != nil {
			return ErrOffline
		}
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.File.URL, nil)
	if err != nil {
		return err
	}
	if have > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
	}
	res, err := client.Do(req)
	if err != nil {
		return stalled(ErrOffline)
	}
	defer res.Body.Close()
	switch {
	case have > 0 && res.StatusCode == http.StatusPartialContent:
	case res.StatusCode == http.StatusOK:
		// the server sent the whole file: start over
		have = 0
		h.Reset()
	default:
		return fmt.Errorf("%w: status %d", ErrDownload, res.StatusCode)
	}
	if err := f.Truncate(have); err != nil {
		return err
	}
	if _, err := f.Seek(have, io.SeekStart); err != nil {
		return err
	}
	w := &counter{w: io.MultiWriter(f, h), done: have, total: r.File.Size, progress: progress}
	body := &resetReader{r: res.Body, t: idle}
	n, err := io.Copy(w, io.LimitReader(body, r.File.Size-have+1))
	if err != nil {
		return stalled(ErrDownload)
	}
	if have+n != r.File.Size || hex.EncodeToString(h.Sum(nil)) != r.File.SHA256 {
		_ = f.Truncate(0)
		return ErrChecksum
	}
	return f.Sync()
}

// HashFile returns the sha256 of a file as lowercase hex.
func HashFile(ctx context.Context, path string, progress Progress) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	h := sha256.New()
	w := &counter{w: h, total: fi.Size(), progress: progress}
	if _, err := io.Copy(w, &ctxReader{ctx: ctx, r: f}); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type counter struct {
	w           io.Writer
	done, total int64
	progress    Progress
	last        time.Time
}

func (c *counter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.done += int64(n)
	if c.progress != nil && (time.Since(c.last) > 100*time.Millisecond || c.done == c.total) {
		c.last = time.Now()
		c.progress(c.done, c.total)
	}
	return n, err
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// The last release notes seen for a platform are kept, so the window can show the latest image at once on the
// next start while the release center is asked again.
func savedPath(platform string) (string, error) {
	d, err := CacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "latest-"+platform+".json"), nil
}

func save(platform string, s Signed) {
	p, err := savedPath(platform)
	if err != nil {
		return
	}
	if b, err := json.Marshal(s); err == nil && os.MkdirAll(filepath.Dir(p), 0o755) == nil {
		_ = os.WriteFile(p, b, 0o644)
	}
}

// Saved is the last release seen for a platform, verified again; it needs no network.
func Saved(platform string) (*Release, error) {
	p, err := savedPath(platform)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var s Signed
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, err
	}
	m, err := s.verify(App)
	if err != nil {
		return nil, err
	}
	return pick(m, platform, s)
}

// stall is how long a download may go without receiving anything.
var stall = 30 * time.Second

// resetReader pushes the stall timer back each time data arrives.
type resetReader struct {
	r io.Reader
	t *time.Timer
}

func (r *resetReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if n > 0 {
		r.t.Reset(stall)
	}
	return n, err
}
