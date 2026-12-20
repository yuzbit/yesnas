// Package update checks for and installs new versions of YesNAS from the release center (up.yuzbit.com).
//
// The web process does the checking: it fetches the signed release notes, verifies the signature, and tells the UI whether there is a new version.
// Installation is handed to the root component: it verifies the signature again itself, downloads, checks sha256, trial-runs the new program,
// then replaces yesnas and yesnas-helper in /usr/local/lib/yesnas, keeping the old ones as .old.
package update

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	App = "yesnas"
	// Dir is where the program in the image is; only one running from here upgrades online, not during development.
	Dir     = "/usr/local/lib/yesnas"
	maxSize = 512 << 20
)

// Version and Build are written at build time by -ldflags; Build 0 is a development version.
var (
	Version = "dev"
	Build   = "0"
)

// The release center's address and signing public key. When the key is changed this must change too; old versions only accept the old key.
// For testing they can be replaced at build time: -X yesnas/internal/update.server=… -X yesnas/internal/update.publicKey=…
var (
	server    = "https://up.yuzbit.com"
	publicKey = "Q78fRO50Ei63pOnjixkw1XsEx3rEa5EaR6/afNyfh70="
	key       = mustKey(publicKey)
)

// Programs are the programs in the update package to replace, in this order.
var Programs = []string{"yesnas", "yesnas-helper"}

func mustKey(s string) ed25519.PublicKey {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) != ed25519.PublicKeySize {
		panic("bad update key")
	}
	return b
}

// Platform is the platform of the update package, such as linux-amd64.
func Platform() string { return runtime.GOOS + "-" + runtime.GOARCH }

// Current is the build number that is running.
func Current() int64 {
	n, _ := strconv.ParseInt(Build, 10, 64)
	return n
}

// Updatable says whether this device can upgrade online; when it cannot, gives the reason.
func Updatable() (bool, string) {
	if Current() == 0 {
		return false, "Development builds don't update online"
	}
	exe, err := os.Executable()
	if err != nil {
		return false, "Couldn't find the running program"
	}
	if exe, _ = filepath.EvalSymlinks(exe); filepath.Dir(exe) != Dir {
		return false, "Not running from the system folder, so it doesn't update online"
	}
	return true, ""
}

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
	Notes       string `json:"notes"`
	MinBuild    int64  `json:"minBuild"`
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

// Verify checks the signature, then parses the release notes. If the signature is wrong the content is not looked at.
func (s Signed) Verify() (Manifest, error) {
	var m Manifest
	sig, err := base64.StdEncoding.DecodeString(s.Signature)
	if err != nil || !ed25519.Verify(key, []byte(s.Manifest), sig) {
		return m, errors.New("The update information has a bad signature and was ignored")
	}
	if err := json.Unmarshal([]byte(s.Manifest), &m); err != nil {
		return m, errors.New("The update information is malformed")
	}
	if m.App != App {
		return m, errors.New("The update information isn't for YesNAS")
	}
	return m, nil
}

// File finds the file this device should download.
func (m Manifest) File() (File, bool) {
	for _, f := range m.Files {
		if f.Platform == Platform() && f.URL != "" && len(f.SHA256) == 64 {
			return f, true
		}
	}
	return File{}, false
}

// Check asks the release center for the latest version on a channel (stable or beta). Returns nil when there is no version.
// device is this device's fixed random number, used only to count how many devices run each version.
func Check(ctx context.Context, channel, device string) (*Signed, *Manifest, error) {
	q := url.Values{"platform": {Platform()}, "build": {Build}, "version": {Version}}
	if device != "" {
		q.Set("device", device)
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server+"/v1/"+App+"/"+channel+"?"+q.Encode(), nil)
	if err != nil {
		return nil, nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, nil, errors.New("Couldn't reach the update server")
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return nil, nil, nil
	}
	if res.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("The update server returned an error (%d)", res.StatusCode)
	}
	var s Signed
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&s); err != nil {
		return nil, nil, errors.New("The update server returned something unexpected")
	}
	m, err := s.Verify()
	if err != nil {
		return nil, nil, err
	}
	return &s, &m, nil
}

// Extra downloads a small file published with YesNAS for a platform other than this device's own, such as the list of apps
// offered on first run ("apps"). Its release notes are signed, and the file must match the checksum in them.
func Extra(ctx context.Context, platform string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	get := func(u string, limit int64) ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, errors.New("Couldn't reach the update server")
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("The update server returned an error (%d)", res.StatusCode)
		}
		return io.ReadAll(io.LimitReader(res.Body, limit))
	}
	b, err := get(server+"/v1/"+App+"/stable?"+url.Values{"platform": {platform}}.Encode(), 1<<20)
	if err != nil {
		return nil, err
	}
	var s Signed
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, errors.New("The update server returned something unexpected")
	}
	m, err := s.Verify()
	if err != nil {
		return nil, err
	}
	for _, f := range m.Files {
		if f.Platform != platform || len(f.SHA256) != 64 {
			continue
		}
		body, err := get(f.URL, 1<<20)
		if err != nil {
			return nil, err
		}
		if sum := sha256.Sum256(body); hex.EncodeToString(sum[:]) != strings.ToLower(f.SHA256) {
			return nil, errors.New("The downloaded file doesn't match its checksum")
		}
		return body, nil
	}
	return nil, errors.New("Nothing was published for " + platform)
}

// Device is this device's number for the release center: computed from machine-id so the original ID cannot be seen.
func Device() string {
	id, err := os.ReadFile("/etc/machine-id")
	if err != nil || len(strings.TrimSpace(string(id))) == 0 {
		return ""
	}
	sum := sha256.Sum256([]byte("yesnas-release:" + strings.TrimSpace(string(id))))
	return hex.EncodeToString(sum[:16])
}

// Installed is the installed version. Lasting says whether it is still this version after a reboot:
// false when running from memory and the package was not saved to the boot drive; a reboot goes back to the version on the boot drive.
type Installed struct {
	Manifest
	Lasting bool
}

// Install is called by the root component: verify, download, trial-run, then replace the program in dir.
// When running from a USB stick or memory, it also saves a copy of the package to the boot drive, which Boot uses at startup.
// After success the caller must restart both services before the new program starts running.
func Install(ctx context.Context, s Signed, dir string) (Installed, error) {
	out := Installed{}
	m, err := s.Verify()
	out.Manifest = m
	if err != nil {
		return out, err
	}
	if m.Build <= Current() {
		return out, errors.New("Already on this version or newer")
	}
	f, ok := m.File()
	if !ok {
		return out, errors.New("This version has no package for this device")
	}
	if f.Size > maxSize {
		return out, errors.New("The package is too large")
	}
	work, err := os.MkdirTemp(dir, ".update-")
	if err != nil {
		return out, err
	}
	defer os.RemoveAll(work)
	pkg := filepath.Join(work, "pkg")
	if err := download(ctx, f, pkg); err != nil {
		return out, err
	}
	if err := apply(ctx, pkg, m.Build, work, dir); err != nil {
		return out, err
	}
	out.Lasting = true
	if dir == keepFor && Live() {
		saved := save(pkg, s)
		if saved != nil {
			slog.Warn("update: keep package on boot drive", "err", saved)
		}
		out.Lasting = saved == nil || Persistent()
	}
	return out, nil
}

// apply unpacks the package, trial-runs the new program to confirm its build number is build, then replaces the program in dir.
func apply(ctx context.Context, pkg string, build int64, work, dir string) error {
	if err := unpack(pkg, work); err != nil {
		return err
	}
	// run the new program here first; replace only if it runs and the version is right
	got := buildOf(ctx, filepath.Join(work, "yesnas"))
	if got == 0 {
		return errors.New("The new version can't run on this device, so it wasn't installed")
	}
	if got != build {
		return fmt.Errorf("The package is build %d, not build %d as the update information says, so it wasn't installed", got, build)
	}
	return replace(work, dir)
}

// replace swaps the programs in work into dir, keeping the old ones as .old; if an error happens halfway it swaps back, since both programs must have the same version.
func replace(work, dir string) error {
	var done []string
	for _, name := range Programs {
		cur := filepath.Join(dir, name)
		_ = os.Remove(cur + ".old")
		err := os.Link(cur, cur+".old")
		if err == nil || errors.Is(err, os.ErrNotExist) {
			// rename within the same directory; the swap itself is atomic, and the old program that is running is unaffected
			err = os.Rename(filepath.Join(work, name), cur)
		}
		if err != nil {
			for _, back := range done {
				_ = os.Rename(filepath.Join(dir, back)+".old", filepath.Join(dir, back))
			}
			return fmt.Errorf("Couldn't replace the program: %w", err)
		}
		done = append(done, name)
	}
	return nil
}

// buildOf asks a yesnas program for its build number; 0 when it cannot. No environment variables are passed, since an old program that does not know version cannot start either.
func buildOf(ctx context.Context, path string) int64 {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "version")
	cmd.Env = []string{}
	out, err := cmd.Output()
	if err != nil {
		return 0
	}
	n, _ := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	return n
}

func download(ctx context.Context, f File, to string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.URL, nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return errors.New("Couldn't download the package. Check the network")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("Couldn't download the package (%d)", res.StatusCode)
	}
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), io.LimitReader(res.Body, maxSize+1))
	if err != nil {
		return errors.New("The download was interrupted. Try again")
	}
	if n > maxSize || (f.Size > 0 && n != f.Size) || hex.EncodeToString(h.Sum(nil)) != strings.ToLower(f.SHA256) {
		return errors.New("The downloaded package failed verification, so it wasn't installed")
	}
	return out.Close()
}

// unpack extracts only the programs in Programs and ignores the rest; one missing counts as failure.
func unpack(pkg, dir string) error {
	in, err := os.Open(pkg)
	if err != nil {
		return err
	}
	defer in.Close()
	gz, err := gzip.NewReader(in)
	if err != nil {
		return errors.New("The package is malformed")
	}
	tr := tar.NewReader(gz)
	got := map[string]bool{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return errors.New("The package is malformed")
		}
		name := filepath.Base(filepath.Clean(h.Name))
		if h.Typeflag != tar.TypeReg || !contains(Programs, name) || got[name] {
			continue
		}
		out, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o755)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, io.LimitReader(tr, maxSize)); err != nil {
			out.Close()
			return errors.New("The package is incomplete")
		}
		if err := out.Close(); err != nil {
			return err
		}
		got[name] = true
	}
	for _, name := range Programs {
		if !got[name] {
			return fmt.Errorf("The package has no %s", name)
		}
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
