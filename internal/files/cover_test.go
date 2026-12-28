package files

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"os/exec"
	"path/filepath"
	"testing"
)

// Compared with what AVFoundation makes of an HLG video in BT.709.
func TestToneHLGLooksLikeApple(t *testing.T) {
	for _, c := range []struct {
		in   [3]float64
		want [3]int
	}{
		{[3]float64{0, 0, 0}, [3]int{0, 0, 0}},
		{[3]float64{.5, .5, .5}, [3]int{98, 98, 98}},
		{[3]float64{1, 1, 1}, [3]int{255, 255, 255}},
		{[3]float64{.6, .2, .2}, [3]int{148, 0, 35}},
		{[3]float64{.2, .6, .2}, [3]int{0, 124, 9}},
		{[3]float64{.2, .6, .6}, [3]int{0, 124, 118}},
		{[3]float64{.6, .45, .38}, [3]int{135, 82, 71}},
		{[3]float64{.35, .5, .7}, [3]int{17, 97, 149}},
	} {
		img := image.NewRGBA(image.Rect(0, 0, 1, 1))
		at := func(v float64) uint8 { return uint8(v*255 + .5) }
		img.SetRGBA(0, 0, color.RGBA{at(c.in[0]), at(c.in[1]), at(c.in[2]), 255})
		got := toneHLG(img).(*image.RGBA).RGBAAt(0, 0)
		for i, g := range []uint8{got.R, got.G, got.B} {
			if d := int(g) - c.want[i]; d < -9 || d > 9 {
				t.Errorf("%v: got %v, want %v", c.in, got, c.want)
				break
			}
		}
	}
}

func TestVideoCover(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	make := func(name string, colors ...string) string {
		out := filepath.Join(t.TempDir(), name)
		args, join := []string{"-v", "error"}, ""
		for i, c := range colors {
			args = append(args, "-f", "lavfi", "-i", "color="+c+":s=1920x1080:r=10:d=2")
			join += "[" + string(rune('0'+i)) + "]"
		}
		args = append(args, "-filter_complex", join+"concat=n="+string(rune('0'+len(colors)))+",scale=out_color_matrix=bt709,format=yuv420p",
			"-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709", "-c:v", "mpeg4", "-q:v", "2", out)
		if b, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, b)
		}
		return out
	}
	for _, c := range []struct {
		name   string
		colors []string
		want   color.RGBA
	}{
		{"first.mp4", []string{"red", "lime"}, color.RGBA{255, 0, 0, 255}},
		{"dark.mp4", []string{"black", "lime", "blue"}, color.RGBA{0, 0, 255, 255}}, // black for the first two seconds
		{"short.mp4", []string{"black"}, color.RGBA{0, 0, 0, 255}},
	} {
		b, err := videoCover(context.Background(), make(c.name, c.colors...), 480)
		if err != nil {
			t.Fatal(c.name, err)
		}
		img, err := jpeg.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		if s := img.Bounds().Size(); s != (image.Point{480, 270}) {
			t.Error(c.name, "size", s)
		}
		got := color.RGBAModel.Convert(img.At(200, 100)).(color.RGBA)
		for i, d := range []int{int(got.R) - int(c.want.R), int(got.G) - int(c.want.G), int(got.B) - int(c.want.B)} {
			if d < -8 || d > 8 {
				t.Errorf("%s: channel %d: got %v, want %v", c.name, i, got, c.want)
			}
		}
	}
}

func TestColorsIn(t *testing.T) {
	line := func(s string) string { return "  Stream #0:0: Video: hevc (Main 10) (hvc1), " + s + ", 1920x1080\n" }
	for s, want := range map[string][2]any{
		"yuv420p10le(tv, bt2020nc/bt2020/arib-std-b67)": {"", true},
		"yuv420p10le(tv, bt2020nc/bt2020/smpte2084)":    {"", true},
		"yuv420p(tv, bt709)":                            {"", false},
		"yuv420p":                                       {"bt709", false},
	} {
		if matrix, tone := colorsIn(line(s)); matrix != want[0] || (tone != nil) != want[1] {
			t.Error(s, matrix, tone != nil)
		}
	}
}
