package files

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"yesnas/internal/events"
	"yesnas/internal/steady"
	"yesnas/internal/storage"
)

const (
	sevenZip = "/usr/lib/7zip/7z"
	rarCodec = "/usr/lib/7zip/Codecs/Rar.so"
	// spare is left free on the storage: what an archive says it holds can't be relied on
	spare = 1 << 30
)

var (
	errLocked   = errors.New("This archive needs a password")
	errWrongKey = errors.New("Wrong password")
	errDamaged  = errors.New("Couldn't extract it. The file may be incomplete or damaged")
)

// tarKinds are the archives tar unpacks, with how each is compressed; 7-Zip would need two passes.
var tarKinds = []struct {
	name *regexp.Regexp
	flag string
}{
	{regexp.MustCompile(`(?i)\.tar$`), ""},
	{regexp.MustCompile(`(?i)\.(tar\.gz|tgz)$`), "--gzip"},
	{regexp.MustCompile(`(?i)\.(tar\.xz|txz)$`), "--xz"},
	{regexp.MustCompile(`(?i)\.(tar\.bz2|tbz2?)$`), "--bzip2"},
	{regexp.MustCompile(`(?i)\.(tar\.zst|tzst)$`), "--zstd"},
}

var (
	zipKinds = regexp.MustCompile(`(?i)\.((zip|7z|rar)(\.001)?|gz|xz|bz2|zst)$`)
	partRe   = regexp.MustCompile(`(?i)\.part(\d+)\.rar$`)
	// stemRe is what comes off an archive's name to make the folder's
	stemRe = regexp.MustCompile(`(?i)(\.part\d+)?(\.tar)?\.[a-z0-9]+$|\.(zip|7z|rar)\.001$`)
	pctRe  = regexp.MustCompile(`(\d+)%`)
)

// inside is what an archive says it holds.
type inside struct {
	size   int64
	locked bool
	probe  string // the smallest locked file, to try a password on
}

// extract unpacks an archive next to itself: one item inside goes there directly, several go in a folder named after the archive.
// Nothing is seen until all of it is out. Like a copy, it moves to the background when it takes longer than a moment.
func (s *Service) extract(path, password string) (later bool, out string, err error) {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false, "", plain(err)
	}
	st, err := os.Stat(real)
	if err != nil {
		return false, "", plain(err)
	}
	name, dir := filepath.Base(path), filepath.Dir(path)
	tar, flag := tarKind(name)
	switch m := partRe.FindStringSubmatch(name); {
	case !st.Mode().IsRegular() || !tar && !zipKinds.MatchString(name):
		return false, "", errors.New("This type of file can't be extracted")
	case m != nil && strings.Trim(m[1], "0") != "1":
		return false, "", errors.New("This is a later part of a split archive. Extract the first part instead")
	case !writable(dir):
		return false, "", fmt.Errorf("You don't have permission to write to \"%s\"", filepath.Base(dir))
	case strings.ContainsAny(password, "\r\n"):
		return false, "", errWrongKey
	}
	ctx, stop := context.WithCancel(context.Background())
	var in inside
	look := func() (err error) {
		if tar {
			return nil
		}
		if in, err = peek(ctx, real, password); err == nil && uint64(in.size)+spare > free(dir) {
			err = errors.New("Not enough space")
		}
		return err
	}
	// a password is asked for before the task starts, except the very first time, when the tool has yet to be installed
	ready := tar || hasTool(name)
	if ready {
		if err := look(); err != nil {
			stop()
			return false, "", err
		}
	}
	step, gate, end := s.jobs.BeginGate(source, fmt.Sprintf("Extract %s", name), fmt.Sprintf("To %s", dir))
	gate.OnStop(stop)
	type result struct {
		out string
		err error
	}
	done := make(chan result, 1)
	go func() {
		defer stop()
		out, err := "", error(nil)
		if !ready {
			if err = getTool(ctx, name); err == nil {
				err = look()
			}
		}
		if err == nil {
			tmp := filepath.Join(dir, tmpName+newID())
			s.copying(tmp, true)
			out, err = unpack(ctx, real, name, tmp, password, tar, flag, step, gate.Paused)
			s.copying(tmp, false)
		}
		if ctx.Err() != nil && gate.Gone() {
			err = errDeleted
		}
		end(err)
		switch {
		case err == nil:
			s.rec.Record(events.Info, source, fmt.Sprintf("Extracted %s to %s", name, out))
		case !gate.Gone():
			s.rec.Record(events.Error, source, fmt.Sprintf("Couldn't extract %s: %s", name, err.Error()))
		}
		s.Changed()
		done <- result{out, err}
	}()
	select {
	case r := <-done:
		return false, r.out, r.err
	case <-time.After(1500 * time.Millisecond):
		return true, "", nil
	}
}

func tarKind(name string) (bool, string) {
	for _, k := range tarKinds {
		if k.name.MatchString(name) {
			return true, k.flag
		}
	}
	return false, ""
}

func isRar(name string) bool { return regexp.MustCompile(`(?i)\.rar(\.001)?$`).MatchString(name) }

func hasTool(name string) bool { return exists(sevenZip) && (!isRar(name) || exists(rarCodec)) }

// getTool has the helper install 7-Zip from Ubuntu.
func getTool(ctx context.Context, name string) error {
	if _, err := storage.CallHelper(ctx, "system/archiver", []byte("{}")); err != nil {
		return err
	}
	if !hasTool(name) {
		return errors.New("Couldn't install the tool that extracts archives")
	}
	return nil
}

// unpack puts what is in the archive into the hidden folder tmp first, then in its place beside it.
func unpack(ctx context.Context, real, name, tmp, password string, tar bool, flag string, step func(float64), paused func() bool) (string, error) {
	if err := os.Mkdir(tmp, 0o700); err != nil {
		return "", plain(err)
	}
	defer removeAll(tmp)
	var err error
	if tar {
		err = untar(ctx, real, tmp, flag, step, paused)
	} else {
		args := append([]string{"x", "-y", "-spd", "-bso0", "-bsp1", "-o" + tmp}, charset(real)...)
		_, err = confined(ctx, filepath.Dir(real), tmp, strings.NewReader(password+"\n"), step, paused, sevenZip, append(args, "--", real)...)
	}
	if err != nil {
		return "", err
	}
	if err := settle(tmp); err != nil {
		return "", plain(err)
	}
	list, err := os.ReadDir(tmp)
	if err != nil {
		return "", plain(err)
	}
	if len(list) == 0 {
		return "", errors.New("There is nothing in this archive")
	}
	from, to := tmp, stemRe.ReplaceAllString(name, "")
	if len(list) == 1 {
		if n, err := checkName(list[0].Name()); err == nil && n == list[0].Name() {
			from, to = filepath.Join(tmp, n), n
		}
	}
	if to == "" {
		to = name + " 2"
	}
	if from == tmp {
		_ = os.Chmod(tmp, 0o775)
	}
	to = vacant(filepath.Join(filepath.Dir(tmp), to))
	return to, plain(os.Rename(from, to))
}

// settle makes what came out ordinary files and folders. Links are dropped: one pointing outside would let whoever opens it
// read what they have no permission for.
func settle(dir string) error {
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case p == dir:
			return nil
		case d.IsDir():
			_ = os.Chmod(p, 0o775) // before it is read
			return nil
		case !d.Type().IsRegular():
			return os.Remove(p)
		}
		i, err := d.Info()
		if err != nil {
			return err
		}
		_ = os.Chmod(p, i.Mode().Perm()&0o111|0o664)
		return nil
	})
}

func untar(ctx context.Context, path, to, flag string, step func(float64), paused func() bool) error {
	f, err := steady.Open(path)
	if err != nil {
		return plain(err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return plain(err)
	}
	args := []string{"-x", "-f", "-", "-C", to, "--no-same-owner", "--no-same-permissions", "--delay-directory-restore"}
	if flag != "" {
		args = append(args, flag)
	}
	last := time.Now()
	var got int64
	in := readerFunc(func(b []byte) (int, error) {
		n, err := f.Read(b)
		if got += int64(n); time.Since(last) > time.Second && st.Size() > 0 {
			last = time.Now()
			step(min(99, float64(got)/float64(st.Size())*100))
		}
		return n, err
	})
	_, err = confined(ctx, "", to, in, func(float64) {}, paused, "/usr/bin/tar", args...)
	return err
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(b []byte) (int, error) { return f(b) }

// peek reads the archive's list, and tries the password when there is one to try.
func peek(ctx context.Context, path, password string) (inside, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	enc := charset(path)
	args := append([]string{"l", "-slt", "-spd", "-bsp0"}, enc...)
	b, err := confined(ctx, filepath.Dir(path), "", strings.NewReader(password+"\n"), nil, nil, sevenZip, append(args, "--", path)...)
	if err != nil {
		if errors.Is(err, errWrongKey) && password == "" {
			err = errLocked
		}
		return inside{}, err
	}
	in := listed(b)
	if !in.locked {
		return in, nil
	}
	if password == "" {
		return in, errLocked
	}
	// a wrong password would otherwise only show once everything has been gone through; when trying takes long, extracting will tell
	quick, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	args = append([]string{"t", "-spd", "-bso0", "-bsp0"}, enc...)
	_, err = confined(quick, filepath.Dir(path), "", strings.NewReader(password+"\n"), nil, nil, sevenZip, append(args, "-i!"+in.probe, "--", path)...)
	if errors.Is(err, errWrongKey) {
		return in, err
	}
	return in, nil
}

// listed reads 7z l -slt: blocks of "Name = value", one per item, after a line of dashes.
func listed(b []byte) (in inside) {
	_, b, _ = bytes.Cut(b, []byte("\n----------\n"))
	path, size, least := "", int64(0), int64(-1)
	for line := range bytes.Lines(b) {
		k, v, _ := strings.Cut(strings.TrimRight(string(line), "\r\n"), " = ")
		switch k {
		case "Path":
			path, size = v, 0
		case "Size":
			size, _ = strconv.ParseInt(v, 10, 64)
			in.size += max(0, size)
		case "Encrypted":
			if v == "+" {
				in.locked = true
				if size > 0 && (least < 0 || size < least) {
					in.probe, least = path, size
				}
			}
		}
	}
	return in
}

// charset is how a ZIP's names are written when it doesn't say: Windows in Chinese writes GBK, macOS writes UTF-8.
func charset(path string) []string {
	if !strings.EqualFold(filepath.Ext(path), ".zip") {
		return nil
	}
	z, err := zip.OpenReader(path)
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) || z == nil {
		return nil
	}
	defer z.Close()
	plain := true
	for _, f := range z.File {
		if !f.NonUTF8 {
			continue
		}
		if !utf8.ValidString(f.Name) {
			return []string{"-mcp=936"}
		}
		plain = false
	}
	if plain {
		return nil
	}
	return []string{"-mcp=65001"}
}

// confined runs a program that may only read the folder read and write the folder write (either can be empty), and returns what
// it printed. An archive can come from anywhere; one made to take over the program gets nothing out of it.
func confined(ctx context.Context, read, write string, in io.Reader, step func(float64), paused func() bool, name string, args ...string) ([]byte, error) {
	exe := fmt.Sprintf("/proc/%d/exe", os.Getpid()) // the original file has been replaced after an update
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	cmd := exec.CommandContext(ctx, exe, append([]string{"confined", read, write, name}, args...)...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C.UTF-8", "HOME=/nonexistent"}
	cmd.Stdin = in
	cmd.WaitDelay = 5 * time.Second
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	group := func(sig syscall.Signal) error { return syscall.Kill(-cmd.Process.Pid, sig) }
	cmd.Cancel = func() error { return group(syscall.SIGKILL) } // tar has its decompressor with it
	var out, bad bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &tail{b: &bad}
	if step != nil {
		cmd.Stdout = percent(step)
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	var wait sync.WaitGroup
	over := make(chan struct{})
	if write != "" {
		wait.Go(func() {
			held := false
			for {
				select {
				case <-over:
					return
				case <-time.After(300 * time.Millisecond):
				}
				if free(write) < spare/2 {
					cancel(errors.New("Not enough space"))
					return
				}
				if now := paused(); now != held {
					held = now
					_ = group(map[bool]syscall.Signal{true: syscall.SIGSTOP, false: syscall.SIGCONT}[now])
				}
			}
		})
	}
	err := cmd.Wait()
	close(over)
	wait.Wait()
	if err == nil {
		return out.Bytes(), nil
	}
	if ctx.Err() != nil {
		return nil, context.Cause(ctx)
	}
	return nil, reason(bad.String() + out.String())
}

// reason turns what 7-Zip or tar complained about into words for people.
func reason(text string) error {
	has := func(list ...string) bool {
		for _, x := range list {
			if strings.Contains(text, x) {
				return true
			}
		}
		return false
	}
	switch {
	case has("Wrong password", "Cannot open encrypted archive", "Enter password"):
		return errWrongKey
	case has("No space left", "not enough space"):
		return errors.New("Not enough space")
	case has("Missing volume"):
		return errors.New("Some parts of this archive are missing. Put them all in the same folder")
	case has("File name too long"):
		return errors.New("Name is too long")
	case has("Unsupported Method"):
		return errors.New("This archive is compressed in a way that isn't supported")
	}
	return errDamaged
}

// percent picks the progress out of what 7-Zip prints.
func percent(step func(float64)) io.Writer {
	last := time.Time{}
	return writerFunc(func(b []byte) (int, error) {
		if m := pctRe.FindAllSubmatch(b, -1); m != nil && time.Since(last) > time.Second {
			last = time.Now()
			n, _ := strconv.Atoi(string(m[len(m)-1][1]))
			step(min(99, float64(n)))
		}
		return len(b), nil
	})
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(b []byte) (int, error) { return f(b) }

// tail keeps the first 64 KB: one line for every bad file could go on forever.
type tail struct{ b *bytes.Buffer }

func (t *tail) Write(b []byte) (int, error) {
	if room := 64<<10 - t.b.Len(); room > 0 {
		t.b.Write(b[:min(room, len(b))])
	}
	return len(b), nil
}
