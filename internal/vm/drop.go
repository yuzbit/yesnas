package vm

// Pasting text and dragging in files in the console. Each Windows VM has an inbox that only it can see,
// which a tool inside Windows checks every second: text goes to the clipboard, files are moved to the desktop.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"yesnas/internal/httpx"
)

const (
	toolsNow   = 3 // tools version; 3 also installs the memory driver
	toolsInbox = 2 // the first version that can receive files
	clipName   = "yesnas-clip.txt"
	pingName   = "yesnas-ping"
	listName   = "yesnas-list.txt"   // the current list of shares, as on the disc
	scriptName = "yesnas-script.vbs" // the current tools, which replace older ones
	maxClip    = 1 << 20
)

func (v VM) drops() string   { return filepath.Join(v.Dir, "drop") }
func (v VM) inbox() string   { return filepath.Join(v.drops(), "ready") }
func (v VM) boxName() string { return "vm-" + v.ID + "-in" }
func (v VM) connected() bool { return v.Kind == "windows" } // every Windows VM has an account and an inbox, ready before the tools are installed

// errNoTools: sending things needs the YesNAS tools in Windows, which the user installs from the screen window.
var errNoTools = errors.New("Install the YesNAS tools in Windows first")

// receive makes sure Windows can receive things.
func (s *Service) receive(ctx context.Context, id string) (VM, error) {
	v, n, err := s.find(id)
	switch {
	case err != nil:
		return v, err
	case v.Kind != "windows":
		return v, errors.New("Only Windows VMs are supported")
	case n.State != "running":
		return v, errors.New("Start the VM first")
	}
	if !v.Tools || v.ToolsV < toolsInbox {
		return v, errNoTools
	}
	return v, s.account(ctx, v)
}

// account sets up the VM's account and inbox once per run of YesNAS: a setup cut short earlier would otherwise leave Windows locked out for good.
func (s *Service) account(ctx context.Context, v VM) error {
	s.boxes.Lock()
	defer s.boxes.Unlock()
	if s.granted[v.ID] {
		return nil
	}
	if err := s.grant(ctx, v.ID); err != nil {
		return err
	}
	if s.granted == nil {
		s.granted = map[string]bool{}
	}
	s.granted[v.ID] = true
	return nil
}

// install sets up the inbox, then installs the tools from the disc, when the user asks.
func (s *Service) install(ctx context.Context, v VM) error {
	if err := s.account(ctx, v); err != nil {
		return err
	}
	return s.putTools(ctx, v)
}

// nudge makes Windows look at the inbox again. It caches folder contents forever; only changes made through Samba notify it.
func (s *Service) nudge(ctx context.Context, v VM) {
	pass, err := v.password()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "smbclient", "//127.0.0.1/"+v.boxName(), "-U", v.guestName(), "-c", "mkdir "+pingName+"; rmdir "+pingName)
	cmd.Env = append(os.Environ(), "PASSWD="+pass)
	if b, err := cmd.CombinedOutput(); err != nil {
		slog.Warn("vm drop notify", "vm", v.ID, "err", err, "out", string(b))
	}
}

// paste puts text on Windows' clipboard, then presses Ctrl+V.
func (s *Service) paste(ctx context.Context, id, text string) error {
	if text != "" {
		v, err := s.receive(ctx, id)
		if err != nil {
			return err
		}
		tmp, at := filepath.Join(v.drops(), "clip-"+newID()), filepath.Join(v.inbox(), clipName)
		text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\x00", "")
		if err := os.WriteFile(tmp, wide(text), 0o600); err != nil {
			return errors.New("Couldn't write the text")
		}
		if err := os.Rename(tmp, at); err != nil {
			_ = os.Remove(tmp)
			return errors.New("Couldn't write the text")
		}
		s.nudge(ctx, v)
		taken := false
		for end := time.Now().Add(12 * time.Second); !taken && time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			_, err := os.Lstat(at)
			taken = os.IsNotExist(err)
		}
		if !taken {
			_ = os.Remove(at)
			return errors.New("Windows isn't responding. Sign in to the desktop and try again.")
		}
	}
	return s.keys(ctx, id, "ctrl", "v")
}

// stage is where a batch of files is uploaded first; once complete the whole batch is moved into the inbox, so Windows never gets half of it.
func (s *Service) stage(ctx context.Context, id string) (string, error) {
	v, err := s.receive(ctx, id)
	if err != nil {
		return "", err
	}
	if old, _ := filepath.Glob(filepath.Join(v.drops(), "new-*")); len(old) > 0 { // abandoned without finishing
		for _, p := range old {
			if i, err := os.Lstat(p); err == nil && time.Since(i.ModTime()) > 48*time.Hour {
				_ = os.RemoveAll(p)
			}
		}
	}
	dir := filepath.Join(v.drops(), "new-"+newID())
	return dir, os.Mkdir(dir, 0o700)
}

func (s *Service) arrive(ctx context.Context, id, dir string) error {
	v, _, err := s.find(id)
	if err != nil {
		return err
	}
	if filepath.Dir(dir) != v.drops() || !strings.HasPrefix(filepath.Base(dir), "new-") {
		return errors.New("Invalid path")
	}
	list, err := os.ReadDir(dir)
	if err != nil {
		return errors.New("The file is gone")
	}
	for _, e := range list {
		to := filepath.Join(v.inbox(), e.Name())
		if _, err := os.Lstat(to); err == nil || e.Name() == clipName { // the previous one with the same name has not been taken yet
			to = filepath.Join(v.inbox(), newID()+"-"+e.Name())
		}
		if err := os.Rename(filepath.Join(dir, e.Name()), to); err != nil {
			slog.Warn("vm drop", "vm", id, "err", err)
			return errors.New("Couldn't send it to Windows")
		}
	}
	s.nudge(ctx, v)
	return os.Remove(dir)
}

func (s *Service) dropRoutes(mux *http.ServeMux) {
	route := func(name string, fn func(ctx context.Context, id string, q struct{ Text, Dir string }) (any, error)) {
		mux.HandleFunc("POST /api/v1/vms/{id}/"+name, func(w http.ResponseWriter, r *http.Request) {
			var q struct{ Text, Dir string }
			b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 6*maxClip))
			if err != nil || json.Unmarshal(b, &q) != nil || len(q.Text) > maxClip {
				httpx.Fail(w, http.StatusBadRequest, "The text is too long. Save it as a file and drag that in.")
				return
			}
			out, err := fn(context.WithoutCancel(r.Context()), r.PathValue("id"), q)
			if err != nil {
				httpx.Fail(w, http.StatusConflict, err.Error())
				return
			}
			httpx.JSON(w, out)
		})
	}
	none := map[string]string{}
	route("paste", func(ctx context.Context, id string, q struct{ Text, Dir string }) (any, error) {
		return none, s.paste(ctx, id, q.Text)
	})
	route("drop", func(ctx context.Context, id string, _ struct{ Text, Dir string }) (any, error) {
		dir, err := s.stage(ctx, id)
		return map[string]string{"dir": dir}, err
	})
	route("dropped", func(ctx context.Context, id string, q struct{ Text, Dir string }) (any, error) {
		return none, s.arrive(ctx, id, q.Dir)
	})
}
