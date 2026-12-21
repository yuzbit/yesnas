package backup

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"yesnas/internal/i18n"

	"yesnas/internal/sharing"
	"yesnas/internal/steady"
	"yesnas/internal/sys"
)

func inside(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, "/")+"/")
}

func volumeOf(path string, vols []sharing.Volume) *sharing.Volume {
	for i := range vols {
		if inside(path, vols[i].Path) {
			return &vols[i]
		}
	}
	return nil
}

func byID(id string, vols []sharing.Volume) *sharing.Volume {
	if i := slices.IndexFunc(vols, func(v sharing.Volume) bool { return v.Pool == id }); i >= 0 {
		return &vols[i]
	}
	return nil
}

// folder is the version's folder name. Always UTC: changing time zones and daylight saving must never upset the order.
func folder(ms int64) string { return time.UnixMilli(ms).UTC().Format(stamp) }

// hidden starts the name of the folder an unfinished backup was written in by older versions.
const hidden = ".partial-"

// workName is the visible folder an unfinished backup is written in, i18n.DiskWorking and the job suffix:
// people browsing the share see a backup is under way, and only when it is complete is it renamed to a version.
// It is the same in every language, like the version names, so it never needs translating.
func (j Job) workName() string { return "Backing up" + suffix(j.ID) }

// leftovers are folders an interrupted backup was written in by older versions: a hidden one, then one named after the task.
func (j Job) leftovers(root string) []string {
	out := []string{filepath.Join(root, hidden+j.ID), filepath.Join(root, i18n.DiskWorking+suffix(j.ID))}
	for _, p := range []string{"*" + i18n.DiskWorkingOld, "* (in progress)"} {
		m, _ := filepath.Glob(filepath.Join(root, p+suffix(j.ID)))
		out = append(out, m...)
	}
	return out
}

// tag tells different jobs in the same folder apart; early jobs have their own folder, which is empty.
func (j Job) tag() string {
	if j.Folder != "" {
		return ""
	}
	return j.ID
}

// suffix is the 4 digits after the version name for job id; it is always the same for the same job.
func suffix(id string) string {
	if id == "" {
		return ""
	}
	return fmt.Sprintf("-%04d", crc32.ChecksumIEEE([]byte(id))%10000)
}

// owned checks whether the version dir belongs to job id; when id is empty, look at the marker one level up, which is how early jobs are laid out.
func owned(dir, id string) bool {
	if id == "" {
		_, err := os.Stat(filepath.Join(filepath.Dir(dir), marker))
		return err == nil
	}
	b, err := steady.ReadFile(filepath.Join(dir, marker))
	return err == nil && string(b) == id
}

// versions are the versions job id already has, newest first.
func versions(root, id string) []int64 {
	out := []int64{}
	list, _ := os.ReadDir(root)
	for _, x := range list {
		name, ok := strings.CutSuffix(x.Name(), suffix(id))
		if t, err := time.Parse(stamp, name); ok && err == nil && x.IsDir() && owned(filepath.Join(root, x.Name()), id) {
			out = append(out, t.UnixMilli())
		}
	}
	slices.Sort(out)
	slices.Reverse(out)
	return out
}

// drop deletes an old version; it only recognizes backup folders created by this program.
func drop(dir, id string) error {
	if !owned(dir, id) {
		return errors.New("Not a backup of this task: " + dir)
	}
	if _, err := time.Parse(stamp, strings.TrimSuffix(filepath.Base(dir), suffix(id))); err != nil {
		return err
	}
	// delete the marker last: if interrupted midway, it can still be recognized next time
	clear := func() error {
		list, err := os.ReadDir(dir)
		for _, x := range list {
			if x.Name() != marker {
				err = errors.Join(err, os.RemoveAll(filepath.Join(dir, x.Name())))
			}
		}
		if err != nil {
			return err
		}
		return os.RemoveAll(dir)
	}
	if clear() == nil {
		return nil
	}
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, _ error) error { // add write permission to read-only folders first
		if d != nil && d.IsDir() {
			_ = os.Chmod(p, 0o700)
		}
		return nil
	})
	return clear()
}

// unique is the folder name of each item in the backup; a number is added on duplicates.
func unique(srcs []string) []string {
	out := []string{}
	for _, p := range srcs {
		base := filepath.Base(p)
		if p == Sys {
			base = i18n.DiskSysBackup // the folder name older versions used, so existing versions line up
		}
		name := base
		for i := 2; slices.Contains(out, name); i++ {
			name = base + " " + strconv.Itoa(i)
		}
		out = append(out, name)
	}
	return out
}

func human(n uint64) string {
	f, u := float64(n), []string{"B", "KB", "MB", "GB", "TB"}
	i := 0
	for ; f >= 1000 && i < len(u)-1; i++ {
		f /= 1000
	}
	if i == 0 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f %s", f, u[i])
}

var (
	percent = regexp.MustCompile(`^\s*([\d,]+)B?\s+(\d{1,3})%\s`) // bytes sent so far, then the percentage
	total   = regexp.MustCompile(`^Total (transferred )?file size: ([\d,]+)`)
)

// amount is the size of one backup: sent is what was transferred this time, size is all the content.
type amount struct{ sent, size uint64 }

// progress receives the percentage done and how many bytes have been sent so far.
type progress func(pct float64, sent int64)

// meter turns the bytes sent so far into a speed in bytes per second, smoothed over the last few seconds.
type meter struct {
	at   time.Time
	sent int64
	rate float64
}

func (m *meter) add(sent int64) float64 {
	now := time.Now()
	if m.at.IsZero() || sent < m.sent { // a new item starts counting from zero again
		m.at, m.sent = now, sent
		return m.rate
	}
	dt := now.Sub(m.at).Seconds()
	if dt < 0.9 {
		return m.rate
	}
	r := float64(sent-m.sent) / dt
	if m.rate > 0 {
		r = (m.rate + r) / 2
	}
	m.at, m.sent, m.rate = now, sent, r
	return r
}

// rsync copies the content in from to to. link is the previous version, to which unchanged files are linked directly;
// with exact, extras in to are deleted. how is the type of network storage. unread is the number of items without read permission; all other errors count as failure.
func rsync(ctx context.Context, from, to, link string, exact bool, how style, step progress) (n amount, unread int, err error) {
	args := append(how.args(), "--no-devices", "--no-specials", "--no-inc-recursive", "--info=progress2", "--stats", "--outbuf=L", "--exclude=.yesnas-trash", "--exclude=/.snapshots", "--exclude=.yesnas-upload-*", "--exclude=/lost+found", "--exclude=/"+marker)
	if exact {
		args = append(args, "--delete")
	}
	if link != "" {
		if _, err := os.Stat(link); err == nil {
			args = append(args, "--link-dest="+link)
		}
	}
	args = append(args, "--", from+"/", to+"/")
	cmd := exec.CommandContext(ctx, "nice", append([]string{"-n10", "ionice", "-c2", "-n7", "rsync"}, args...)...)
	cmd.Env = append(os.Environ(), "LC_ALL=C.UTF-8")
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 20 * time.Second
	var fail bytes.Buffer
	cmd.Stderr = &fail
	out, err := cmd.StdoutPipe()
	if err != nil {
		return n, 0, err
	}
	if err := cmd.Start(); err != nil {
		return n, 0, errors.New("rsync isn't installed")
	}
	last := time.Time{}
	lines := bufio.NewScanner(out)
	lines.Split(sys.SplitProgress)
	for lines.Scan() {
		if m := total.FindStringSubmatch(lines.Text()); m != nil {
			b, _ := strconv.ParseUint(strings.ReplaceAll(m[2], ",", ""), 10, 64)
			if m[1] != "" {
				n.sent = b
			} else {
				n.size = b
			}
		} else if m := percent.FindStringSubmatch(lines.Text()); m != nil && step != nil && time.Since(last) > time.Second {
			last = time.Now()
			b, _ := strconv.ParseInt(strings.ReplaceAll(m[1], ",", ""), 10, 64)
			p, _ := strconv.ParseFloat(m[2], 64)
			step(p, b)
		}
	}
	err = cmd.Wait()
	var exit *exec.ExitError
	if err == nil || ctx.Err() != nil || !errors.As(err, &exit) {
		return n, 0, err
	}
	switch exit.ExitCode() {
	case 24: // some file was deleted during the backup
		return n, 0, nil
	case 23:
		reason := ""
		for l := range strings.Lines(fail.String()) {
			l = strings.TrimSpace(l)
			switch {
			case l == "" || strings.HasPrefix(l, "rsync error:") || strings.Contains(l, "IO error encountered"):
			case strings.HasPrefix(l, "rsync: ") && strings.Contains(l, "[sender]") && strings.Contains(l, "Permission denied (13)"):
				unread++
			case reason == "":
				reason = l
			}
		}
		if reason == "" && unread > 0 {
			return n, unread, nil
		}
		return n, unread, errors.New("Some files couldn't be copied: " + reason)
	}
	if strings.Contains(fail.String(), "No space left") {
		return n, 0, errors.New("Not enough space")
	}
	first, _, _ := strings.Cut(strings.TrimSpace(fail.String()), "\n")
	return n, 0, errors.New("Copy failed: " + first)
}
