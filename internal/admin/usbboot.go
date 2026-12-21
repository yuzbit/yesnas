package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"yesnas/internal/sys"
)

// Stick is a USB drive the computer can start from: it has an EFI system partition.
type Stick struct {
	Disk string `json:"disk"` // such as sdb
	Name string `json:"name"` // model or label, for people to recognize it
	Size int64  `json:"size"` // bytes
	part string // partition number of the EFI system partition
}

// stickLabel names the firmware boot entry made for a one-time start from a USB drive.
const stickLabel = "YesNAS USB drive"

var stickEntry = regexp.MustCompile(`^Boot([0-9A-Fa-f]{4})\*?\s+(.*?)(\t|$)`)

type blk struct {
	Name     string    `json:"name"`
	Type     string    `json:"type"`
	Tran     *string   `json:"tran"`
	PartType *string   `json:"parttype"`
	PartN    *int      `json:"partn"`
	Size     int64     `json:"size"`
	Model    *string   `json:"model"`
	Label    *string   `json:"label"`
	Mounts   []*string `json:"mountpoints"`
	Children []blk     `json:"children"`
}

// Sticks lists the USB drives the NAS could start from at the next restart. Empty when it didn't start with UEFI,
// since then the firmware can't be told to start from one just once. The drive the system runs from now is left out.
func Sticks(ctx context.Context) []Stick {
	if _, err := os.Stat("/sys/firmware/efi"); err != nil {
		return nil
	}
	out, err := exec.CommandContext(ctx, "lsblk", "-J", "-b", "-o", "NAME,TYPE,TRAN,PARTTYPE,PARTN,SIZE,MODEL,LABEL,MOUNTPOINTS").Output()
	if err != nil {
		return nil
	}
	var all struct{ Blockdevices []blk }
	if json.Unmarshal(out, &all) != nil {
		return nil
	}
	return sticks(all.Blockdevices)
}

func sticks(devs []blk) []Stick {
	var list []Stick
	for _, d := range devs {
		if d.Type != "disk" || d.Tran == nil || *d.Tran != "usb" || runsFrom(d) {
			continue
		}
		s := Stick{Disk: d.Name, Size: d.Size}
		for _, p := range d.Children {
			// the EFI system partition: its GPT type, or 0xef in an MBR table, as on ISO images written to a drive
			if p.PartType != nil && p.PartN != nil && (strings.EqualFold(*p.PartType, "c12a7328-f81f-11d2-ba4b-00a0c93ec93b") || *p.PartType == "0xef") {
				s.part = fmt.Sprint(*p.PartN)
				break
			}
		}
		if s.part == "" {
			continue
		}
		for _, p := range append([]blk{d}, d.Children...) {
			if p.Label != nil && *p.Label != "" && s.Name == "" {
				s.Name = *p.Label
			}
		}
		if d.Model != nil && strings.TrimSpace(*d.Model) != "" {
			s.Name = strings.TrimSpace(*d.Model)
		}
		list = append(list, s)
	}
	return list
}

// runsFrom reports whether the running system uses this drive, such as a YesNAS started from the stick itself.
func runsFrom(d blk) bool {
	for _, m := range d.Mounts {
		if m != nil && (*m == "/" || *m == "/boot/efi" || strings.HasPrefix(*m, "/run/live")) {
			return true
		}
	}
	for _, c := range d.Children {
		if runsFrom(c) {
			return true
		}
	}
	return false
}

// stickBoot tells the firmware to start from the USB drive once, at the next start, and restarts.
// The entry isn't added to the boot order, so the start after that is from the NAS's own drive again.
func stickBoot(ctx context.Context, disk string) error {
	var s *Stick
	for _, x := range Sticks(ctx) {
		if x.Disk == disk {
			s = &x
			break
		}
	}
	if s == nil {
		return errors.New("This USB drive can't be started from, or it was removed")
	}
	out, err := exec.CommandContext(ctx, "efibootmgr").Output()
	if err != nil {
		return fmt.Errorf("efibootmgr: %w", err)
	}
	for line := range strings.Lines(string(out)) { // left from an earlier time
		if m := stickEntry.FindStringSubmatch(strings.TrimSpace(line)); m != nil && strings.TrimSpace(m[2]) == stickLabel {
			if err := sys.Run(ctx, "efibootmgr", "--quiet", "--bootnum", m[1], "--delete-bootnum"); err != nil {
				return err
			}
		}
	}
	made, err := exec.CommandContext(ctx, "efibootmgr", "--create-only", "--disk", "/dev/"+s.Disk, "--part", s.part,
		"--label", stickLabel, "--loader", `\EFI\BOOT\BOOTX64.EFI`).CombinedOutput()
	if err != nil {
		return fmt.Errorf("efibootmgr --create-only: %s", strings.TrimSpace(string(made)))
	}
	num := ""
	for line := range strings.Lines(string(made)) {
		if m := stickEntry.FindStringSubmatch(strings.TrimSpace(line)); m != nil && strings.TrimSpace(m[2]) == stickLabel {
			num = m[1]
		}
	}
	if num == "" {
		return errors.New("The firmware didn't keep the new boot entry")
	}
	if err := sys.Run(ctx, "efibootmgr", "--quiet", "--bootnext", num); err != nil {
		return err
	}
	time.AfterFunc(2*time.Second, func() { _ = sys.Run(context.Background(), "systemctl", "reboot") }) // so the web page gets the result first
	return nil
}
