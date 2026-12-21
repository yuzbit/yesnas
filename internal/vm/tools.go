package vm

// Shared folders in Windows. Windows has no driver ready to use, so, as with other VM software, a tool must be installed inside once:
// the VM has a "YesNAS" disc, and after installation it connects the folders as drives at every login. The user installs it from the screen window (setup.go types the command), or double-clicks the disc.
// Windows reads the disc as it was at boot and does not notice it being changed, so later changes to the list and the script reach it through its inbox.
// Folders are accessed through Samba; each VM has its own account and can see only the folders given to it.

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/binary"
	"hash/crc32"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"yesnas/internal/sharing"
	"yesnas/internal/storage"
)

//go:embed yesnas.vbs
var script string

func (v VM) guest() int64      { return 1e10 + int64(crc32.ChecksumIEEE([]byte(v.ID))) } // never duplicates a YesNAS user's number
func (v VM) guestName() string { return "vm-" + v.ID }
func (f Folder) share() string { return "vm-" + f.ID }

// Guests are the Windows VMs that have shared folders.
func (s *Service) Guests() (out []sharing.Guest) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.list {
		if !v.connected() {
			continue
		}
		g := sharing.Guest{ID: v.guest(), Name: v.guestName()}
		for _, f := range v.Folders {
			g.Folders = append(g.Folders, sharing.GuestFolder{Name: f.share(), Path: f.Path, RO: f.RO})
		}
		g.Folders = append(g.Folders, sharing.GuestFolder{Name: v.boxName(), Path: v.inbox()})
		out = append(out, g)
	}
	return out
}

// password is kept in the VM's folder and deleted with it.
func (v VM) password() (string, error) {
	p := filepath.Join(v.Dir, "share.key")
	b, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		b = []byte(rand.Text())
		err = os.WriteFile(p, b, 0o600)
	}
	return string(b), err
}

// grant updates Samba and the disc according to the current folders; a running VM sees it within seconds.
func (s *Service) grant(ctx context.Context, id string) error {
	v, n, err := s.find(id)
	if err != nil {
		return err
	}
	pass, err := v.password()
	if err != nil {
		return err
	}
	user := v.guest()
	if !v.connected() {
		user = 0
	}
	if err := s.vols.Grant(ctx, user, pass); err != nil {
		return err
	}
	if n.State != "running" && n.State != "paused" {
		return nil
	}
	if err := s.burn(v); err != nil {
		return err
	}
	if err := s.post(v); err != nil {
		return err
	}
	err = qmp(ctx, s.run(v.ID, "qmp"), func(do func(string, any, any) error) error {
		return do("blockdev-change-medium", map[string]any{"id": "tools", "filename": s.run(v.ID, "tools.iso"), "format": "raw", "read-only-mode": "read-only", "force": true}, nil)
	})
	if err != nil { // at startup this disc did not exist yet; it will after a restart
		slog.Warn("tools disc", "vm", v.ID, "err", err)
	}
	return nil
}

// burn writes the disc. It is replaced by a new file, so the old disc in use is unaffected.
func (s *Service) burn(v VM) error {
	pass, err := v.password()
	if err != nil {
		return err
	}
	files := []discFile{
		{"AUTORUN.INF", []byte("[autorun]\r\nshellexecute=YESNAS.VBS\r\naction=YesNAS\r\nshell=install\r\nshell\\install=YesNAS\r\nshell\\install\\command=wscript.exe YESNAS.VBS\r\nlabel=YesNAS\r\n")},
		{"LIST.TXT", wide(listText(v, pass))},
	}
	if b, err := os.ReadFile(s.driver()); err == nil { // the script installs it; not there yet while downloading
		files = append(files, discFile{"VIRTIO.MSI", b})
	}
	b := disc("YESNAS", append(files, discFile{"YESNAS.VBS", wide(script)}))
	p := s.run(v.ID, "tools.iso")
	if err := os.WriteFile(p+".new", b, 0o600); err != nil {
		return err
	}
	return os.Rename(p+".new", p)
}

// listText: the first line has the account, password and inbox, the second the NAS addresses, and each following line one share and its display name.
func listText(v VM, pass string) string {
	// on the network shared with the NAS, 10.0.2.2 is the NAS. Windows can use only one account per address; when already connected with another account, switch to the name
	host, _ := os.Hostname()
	servers := []string{storage.LanAddr(), host + ".local"}
	if v.Net == "nat" {
		servers = append([]string{"10.0.2.2"}, servers...)
	}
	list := []string{v.guestName() + "\t" + pass + "\t" + v.boxName(), strings.Join(servers, "\t")}
	for _, f := range v.Folders {
		list = append(list, f.share()+"\t"+filepath.Base(f.Path))
	}
	return strings.Join(list, "\n") + "\n"
}

// post puts the current list and script in the inbox, where the running tools pick them up.
func (s *Service) post(v VM) error {
	pass, err := v.password()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(v.inbox(), 0o700); err != nil {
		return err
	}
	for name, b := range map[string][]byte{listName: wide(listText(v, pass)), scriptName: wide(script)} {
		tmp := filepath.Join(v.drops(), "post-"+newID())
		if err := os.WriteFile(tmp, b, 0o600); err != nil {
			return err
		}
		if err := os.Rename(tmp, filepath.Join(v.inbox(), name)); err != nil {
			_ = os.Remove(tmp)
			return err
		}
	}
	return nil
}

// wide converts to the UTF-16 that Windows scripts understand.
func wide(s string) []byte {
	b := []byte{0xff, 0xfe}
	for _, c := range utf16.Encode([]rune(strings.ReplaceAll(s, "\n", "\r\n"))) {
		b = binary.LittleEndian.AppendUint16(b, c)
	}
	return b
}

type discFile struct {
	name string
	data []byte
}

// disc generates an ISO 9660 disc with a single level; files must be sorted by name, and names are uppercase 8.3 format.
func disc(label string, files []discFile) []byte {
	const sector, root = 2048, 20
	both32 := func(n int) []byte {
		return binary.BigEndian.AppendUint32(binary.LittleEndian.AppendUint32(nil, uint32(n)), uint32(n))
	}
	both16 := func(n int) []byte {
		return binary.BigEndian.AppendUint16(binary.LittleEndian.AppendUint16(nil, uint16(n)), uint16(n))
	}
	record := func(name string, at, size int, flag byte) []byte {
		b := append([]byte{0, 0}, both32(at)...)
		b = append(b, both32(size)...)
		b = append(b, 126, 1, 1, 0, 0, 0, 0, flag, 0, 0)
		b = append(b, both16(1)...)
		b = append(append(b, byte(len(name))), name...)
		if len(b)%2 == 1 {
			b = append(b, 0)
		}
		b[0] = byte(len(b))
		return b
	}
	dir := append(record("\x00", root, sector, 2), record("\x01", root, sector, 2)...)
	at, body := root+1, []byte{}
	for _, f := range files {
		flag := byte(1) // hide everything except the script to be double-clicked
		if strings.HasSuffix(f.name, ".VBS") {
			flag = 0
		}
		dir = append(dir, record(f.name+";1", at, len(f.data), flag)...)
		n := (len(f.data) + sector - 1) / sector
		body = append(append(body, f.data...), make([]byte, n*sector-len(f.data))...)
		at += n
	}
	out := make([]byte, (root+1)*sector)
	pvd := out[16*sector:]
	copy(pvd, "\x01CD001\x01")
	copy(pvd[8:], strings.Repeat(" ", 64))
	copy(pvd[40:], label)
	copy(pvd[80:], both32(at))
	copy(pvd[120:], both16(1))
	copy(pvd[124:], both16(1))
	copy(pvd[128:], both16(sector))
	copy(pvd[132:], both32(10)) // length of the path table
	pvd[140] = 18
	pvd[151] = 19
	copy(pvd[156:], record("\x00", root, sector, 2))
	copy(pvd[190:], strings.Repeat(" ", 623))
	for _, i := range []int{813, 830, 847, 864} { // leave all dates blank
		copy(pvd[i:], strings.Repeat("0", 16))
	}
	pvd[881] = 1
	copy(out[17*sector:], "\xffCD001\x01")
	copy(out[18*sector:], []byte{1, 0, root, 0, 0, 0, 1, 0, 0, 0})
	copy(out[19*sector:], []byte{1, 0, 0, 0, 0, root, 0, 1, 0, 0})
	copy(out[root*sector:], dir)
	return append(out, body...)
}
