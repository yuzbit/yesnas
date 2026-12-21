package vm

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// The bottoms of screens from real VMs: the Windows installer twice, black screens, a text console, a firmware message and three desktops.
func TestOnDesktop(t *testing.T) {
	for name, want := range map[string]bool{
		"installer.png": false, "installer-progress.png": false, "black.png": false, "text.png": false, "cursor.png": false, "firmware.png": false,
		"start-menu.png": true, "desktop.png": true, "explorer.png": true,
	} {
		f, err := os.Open(filepath.Join("testdata", "screens", name))
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		if got := onDesktop(img); got != want {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}
}
