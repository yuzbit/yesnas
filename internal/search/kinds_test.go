package search

import (
	"regexp"
	"testing"

	"yesnas/internal/files"
)

// The pattern used in the database must find every name that Kind gives that kind.
func TestKindPattern(t *testing.T) {
	for name, size := range map[string]int64{"a.jpg": 1, "b.RAW": 1 << 20, "c.mp4": 1, "d.flac": 1, "e.pdf": 1, "f.tar": 1, "g.qcow2": 1, "i.ISO": 1, "j.img": 1, "k.dmg": 1, "h.raw": 1 << 30} {
		k := files.Kind(name, size)
		if k == "" || !regexp.MustCompile(files.KindPattern(k)).MatchString(name) {
			t.Errorf("%s: kind %q does not match its pattern", name, k)
		}
	}
	if a, b := files.Kind("ubuntu.iso", 1), files.Kind("a.zip", 1); a != "disc" || b != "zip" {
		t.Error("disk images are not archives", a, b)
	}
	if files.KindPattern("docker") != "" {
		t.Error("an unknown kind has a pattern")
	}
}

// Everything without a card of its own in the app ends up under other, so the cards add up.
func TestBroad(t *testing.T) {
	for name, want := range map[string]string{"a.jpg": "image", "b.mp4": "video", "c.flac": "audio", "d.pdf": "doc", "e.zip": "zip", "f.iso": other, "g.qcow2": other, "h.go": other, "i": other} {
		if got := broad(files.Kind(name, 1)); got != want {
			t.Errorf("%s: %s", name, got)
		}
	}
}
