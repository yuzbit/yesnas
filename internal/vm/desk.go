package vm

// Whether Windows has reached its desktop. Until then, during installation, first-start setup, the lock screen and signing in,
// its shortcuts, sending things and installing the tools can't work, so the page holds them back.
// The desktop is recognized by the taskbar: an even bar along the bottom that stands out from what is above it,
// with the clock at its right end. The installer has a similar strip along the bottom, but nothing at its right end.

import (
	"context"
	"image"
	"math"
	"time"
)

// onDesktop: the bar is 48 points high, or more with larger scaling; the part looked at, right of the middle, holds no buttons in Windows 10 or 11.
func onDesktop(img image.Image) bool {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 320 || h < 120 {
		return false
	}
	x0, x1 := b.Min.X+w*62/100, b.Min.X+w*80/100
	bar, barDev := tone(img, x0, x1, b.Max.Y-40, b.Max.Y-8)
	above, aboveDev := tone(img, x0, x1, b.Max.Y-110, b.Max.Y-60)
	_, clockDev := tone(img, b.Max.X-w*10/100, b.Max.X-4, b.Max.Y-44, b.Max.Y-4)
	return barDev < 4 && (math.Abs(bar-above) > 6 || aboveDev > 8) && clockDev > 15
}

// tone is the average brightness of an area and how much it varies.
func tone(img image.Image, x0, x1, y0, y1 int) (mean, dev float64) {
	var sum, sq, n float64
	for y := y0; y < y1; y += 2 {
		for x := x0; x < x1; x += 2 {
			r, g, b, _ := img.At(x, y).RGBA()
			l := (0.299*float64(r) + 0.587*float64(g) + 0.114*float64(b)) / 257
			sum, sq, n = sum+l, sq+l*l, n+1
		}
	}
	mean = sum / n
	return mean, math.Sqrt(max(sq/n-mean*mean, 0))
}

// watchDesks looks at each running Windows VM until its desktop appears, seen twice in a row; then it counts until the VM starts again.
func (s *Service) watchDesks(ctx context.Context) {
	seen := map[string]int64{} // seen once at the last look
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
		type look struct {
			id    string
			since int64
		}
		var list []look
		s.mu.Lock()
		for _, v := range s.list {
			n := s.at(v.ID)
			if v.Kind == "windows" && n.State == "running" && n.Since != 0 && s.desks[v.ID] != n.Since && !v.fromCD() {
				list = append(list, look{v.ID, n.Since})
			}
		}
		s.mu.Unlock()
		for _, l := range list {
			img, err := s.shot(ctx, l.id)
			if err != nil || !onDesktop(img) {
				delete(seen, l.id)
				continue
			}
			if seen[l.id] != l.since {
				seen[l.id] = l.since
				continue
			}
			s.mu.Lock()
			if s.desks == nil {
				s.desks = map[string]int64{}
			}
			s.desks[l.id] = l.since
			s.mu.Unlock()
		}
	}
}
