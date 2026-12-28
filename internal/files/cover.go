package files

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"os/exec"
	"strings"
)

// videoCover is the first frame of a video, so that the picture goes on from its cover when it starts playing.
// When a film opens on black, it is a later one. It has the colors the video is shown in, for HDR too.
func videoCover(ctx context.Context, path string, px int) ([]byte, error) {
	matrix, tone := colorsOf(ctx, path)
	var first []byte
	var lastErr error
	for _, at := range []string{"", "1", "5"} {
		b, err := frameAt(ctx, path, at, matrix, px)
		var img image.Image
		if err == nil {
			img, err = jpeg.Decode(bytes.NewReader(b))
		}
		if err != nil {
			lastErr = err
			continue
		}
		dark := isDark(img)
		if dark && first != nil {
			continue
		}
		if tone != nil {
			var out bytes.Buffer
			if err := jpeg.Encode(&out, tone(img), &jpeg.Options{Quality: 88}); err != nil {
				return nil, err
			}
			b = out.Bytes()
		}
		if !dark {
			return b, nil
		}
		first = b
	}
	if first == nil {
		return nil, lastErr
	}
	return first, nil
}

// colorsOf reads what ffmpeg says about the video, such as yuv420p10le(tv, bt2020nc/bt2020/arib-std-b67): the color matrix
// to assume when it doesn't state one, and how HDR becomes normal colors.
func colorsOf(ctx context.Context, path string) (string, func(image.Image) image.Image) {
	out, _ := exec.CommandContext(ctx, "ffmpeg", "-hide_banner", "-nostdin", "-protocol_whitelist", "file", "-i", "file:"+path).CombinedOutput() // always fails, as there is no output
	return colorsIn(string(out))
}

func colorsIn(info string) (string, func(image.Image) image.Image) {
	for line := range strings.Lines(info) {
		if !strings.Contains(line, "Stream #") || !strings.Contains(line, "Video:") || strings.Contains(line, "attached pic") {
			continue
		}
		switch {
		case strings.Contains(line, "arib-std-b67"):
			return "", toneHLG
		case strings.Contains(line, "smpte2084"):
			return "", tonePQ
		case !strings.Contains(line, "bt709") && !strings.Contains(line, "smpte170m") && !strings.Contains(line, "bt470bg") && !strings.Contains(line, "bt2020"):
			return "bt709", nil // players take it for that too
		}
		break
	}
	return "", nil
}

func frameAt(ctx context.Context, path, at, matrix string, px int) ([]byte, error) {
	args := []string{"-nostdin", "-v", "error", "-protocol_whitelist", "file,pipe", "-threads", "2"}
	if at != "" {
		args = append(args, "-ss", at)
	}
	// a JPEG has the bt601 matrix; without saying so ffmpeg doesn't convert, and red gets darker
	scale := fmt.Sprintf("scale='min(%d,iw)':'min(%d,ih)':force_original_aspect_ratio=decrease:out_color_matrix=bt601:out_range=pc", px, px)
	if matrix != "" {
		scale += ":in_color_matrix=" + matrix
	}
	args = append(args, "-i", "file:"+path, "-vf", scale+",format=yuvj420p", "-frames:v", "1", "-q:v", "3", "-f", "mjpeg", "pipe:1")
	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	b, err := cmd.Output()
	if err == nil && len(b) == 0 {
		err = errors.New("no image")
	}
	if err != nil {
		return nil, fmt.Errorf("ffmpeg: %w %.200s", err, stderr.String())
	}
	return b, nil
}

// isDark tells whether nearly all of it is black; a night scene has some light in it.
func isDark(img image.Image) bool {
	b := img.Bounds()
	step := max(1, max(b.Dx(), b.Dy())/200)
	lit, all := 0, 0
	for y := b.Min.Y; y < b.Max.Y; y += step {
		for x := b.Min.X; x < b.Max.X; x += step {
			r, g, bl, _ := img.At(x, y).RGBA()
			if max(r, g, bl)>>8 > 40 {
				lit++
			}
			all++
		}
	}
	return lit*50 < all
}
