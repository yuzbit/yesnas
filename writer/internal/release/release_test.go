package release

import (
	"context"
	"errors"
	"os"
	"testing"
)

func TestBadSignature(t *testing.T) {
	s := Signed{Manifest: `{"app":"yesnas","version":"9.9.9"}`, Signature: "AAAA"}
	if _, err := s.Verify(); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("want ErrBadSignature, got %v", err)
	}
}

func TestSafeName(t *testing.T) {
	for n, ok := range map[string]bool{"a.img": true, "../a": false, "a/b": false, "..": false, "": false, `a\b`: false} {
		if safeName(n) != ok {
			t.Errorf("safeName(%q) = %v", n, !ok)
		}
	}
}

// TestLatest talks to the real release center; set WRITER_ONLINE=1 to run it.
func TestLatest(t *testing.T) {
	if os.Getenv("WRITER_ONLINE") == "" {
		t.Skip("set WRITER_ONLINE=1")
	}
	r, err := Latest(context.Background(), Image)
	if err != nil {
		t.Fatal(err)
	}
	if r.File.Platform != Image || r.File.Size <= 0 || len(r.File.SHA256) != 64 {
		t.Fatalf("unexpected %+v", r)
	}
	t.Logf("%s build %d: %s %d bytes", r.Version, r.Build, r.File.Name, r.File.Size)
}

func TestBuildOf(t *testing.T) {
	for v, want := range map[string]int64{"0.7.1": 7001, "0.1.0": 1000, "1.2.3": 1002003, "1.0": 0, "x": 0} {
		if got := BuildOf(v); got != want {
			t.Errorf("BuildOf(%q) = %d, want %d", v, got, want)
		}
	}
}
