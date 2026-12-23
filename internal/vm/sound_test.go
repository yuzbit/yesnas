package vm

import (
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
)

const vncHello = "RFB 003.008\n\x01\x01\x00\x00\x00\x00" + "\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00" + "\x00\x00\x00\x02vm"

func TestSound(t *testing.T) {
	ack := "\x00\x00\x00\x01" + strings.Repeat("\x00", 8) + "\xff\xff\xfe\xfd"
	l := &link{Reader: strings.NewReader(vncHello + ack + "\xff\x01\x00\x01" + "\xff\x01\x00\x02\x00\x00\x00\x04abcd" + "\xff\x01\x00\x00" + "\xff\x01\x00\x01" + "\xff\x01\x00\x02\x00\x00\x00\x04efgh")}
	got := ""
	if err := readSound(l, func(b []byte) error { got += string(b); return nil }); !errors.Is(err, io.EOF) || got != "abcdefgh" {
		t.Fatal(got, err)
	}
	if !strings.HasSuffix(l.Buffer.String(), "\xff\x01\x00\x02\x03\x02\x00\x00\xbb\x80\xff\x01\x00\x00") {
		t.Fatalf("%x", l.Buffer.String())
	}
	for _, s := range []string{strings.Repeat("\x00", 16), ack + "\x02aaa", ack + "\xff\x01\x00\x02\xff\xff\xff\xff"} {
		if err := readSound(&link{Reader: strings.NewReader(vncHello + s)}, func([]byte) error { return nil }); err == nil || errors.Is(err, io.EOF) {
			t.Error("want a refusal", err)
		}
	}
}

// Adding the sound card must leave every other device as it was, or snapshots and Windows drivers break.
func TestSoundCard(t *testing.T) {
	s := &Service{sockets: t.TempDir()}
	v := VM{ID: "abcdefgh", Kind: "windows", CPU: 2, RAM: 1024, MAC: "52:54:00:00:00:01", Dir: t.TempDir()}
	was := s.args(v, false, "")
	v.Sound = true
	now := s.args(v, false, "")
	if !slices.Contains(now, soundCard[1]) || slices.Contains(was, soundCard[1]) {
		t.Fatal(now)
	}
	now = slices.DeleteFunc(now, func(a string) bool {
		return slices.Contains(soundCard, a) || strings.HasPrefix(a, "none,id=snd") || a == "-audiodev"
	})
	for i := range now {
		now[i] = strings.TrimSuffix(now[i], ",audiodev=snd")
	}
	if !slices.Equal(now, slices.DeleteFunc(was, func(a string) bool { return a == "-device" })) {
		t.Fatalf("other hardware changed:\n%v\n%v", was, now)
	}
}
