package release

import (
	"context"
	"os"
	"testing"
)

// TestHistoryLive reads the real release center: WRITER_LIVE=1 go test -run HistoryLive ./internal/release
func TestHistoryLive(t *testing.T) {
	if os.Getenv("WRITER_LIVE") == "" {
		t.Skip("set WRITER_LIVE")
	}
	l, err := History(context.Background(), Image, 6)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range l {
		t.Logf("%s build %d %s %d bytes", r.Version, r.Build, r.PublishedAt, r.File.Size)
	}
	if len(l) == 0 {
		t.Fatal("no verified releases")
	}
}
