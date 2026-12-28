package files

import (
	"image"
	"image/color"
	"math"
	"sync"
)

// HDR videos (HLG as iPhones record them, and PQ) in the colors a phone shows them in on a normal screen. The curve was measured
// on Apple's own conversion to BT.709, so that a cover doesn't change its colors when the video starts.

// toneCurve is the brightness on the screen (0-255) by the light in the scene, for grays
var toneCurve = [][2]float64{
	{0, 0}, {.0008, 8}, {.0033, 22}, {.0075, 34}, {.0133, 45}, {.0208, 55}, {.03, 64}, {.0408, 73}, {.0533, 82}, {.0675, 90},
	{.0833, 98}, {.1026, 107}, {.128, 117}, {.1616, 128}, {.2061, 140}, {.265, 155}, {.3428, 171}, {.5818, 208}, {1, 255},
}

// toneOut has it at steps of the square root, as most of the change is in the dark
var toneOut = sync.OnceValue(func() *[4097]uint8 {
	var out [4097]uint8
	k := 0
	for i := range out {
		x := math.Pow(float64(i)/4096, 2/.9)
		for k < len(toneCurve)-2 && x > toneCurve[k+1][0] {
			k++
		}
		a, b := toneCurve[k], toneCurve[k+1]
		out[i] = uint8(math.Round(min(255, a[1]+(b[1]-a[1])*(x-a[0])/(b[0]-a[0]))))
	}
	return &out
})

func hlgLight(s float64) float64 {
	if s <= .5 {
		return s * s / 3
	}
	return (math.Exp((s-.55991073)/.17883277) + .28466892) / 12
}

// pqLight takes 1000 nits as the brightest, and undoes what a screen adds to HLG
func pqLight(s float64) float64 {
	p := math.Pow(s, 1/78.84375)
	nits := 10000 * math.Pow(max(p-.8359375, 0)/(18.8515625-18.6875*p), 1/.1593017578125)
	return math.Pow(min(nits/1000, 1), 1/1.2)
}

func toneHLG(img image.Image) image.Image { return tone(img, hlgLight) }
func tonePQ(img image.Image) image.Image  { return tone(img, pqLight) }

func tone(img image.Image, light func(float64) float64) image.Image {
	var in [256]float64
	for i := range in {
		in[i] = light(float64(i) / 255)
	}
	curve := toneOut()
	show := func(x float64) uint8 { return curve[int(math.Sqrt(min(max(x, 0), 1))*4096)] }
	b := img.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := range b.Dy() {
		for x := range b.Dx() {
			c := color.RGBAModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.RGBA)
			r, g, bl := in[c.R], in[c.G], in[c.B]
			k := 0.0
			if l := .2627*r + .678*g + .0593*bl; l > 0 {
				k = math.Pow(l, -.1)
			}
			// from BT.2020 to BT.709
			out.SetRGBA(x, y, color.RGBA{
				show(k * (1.6605*r - .5876*g - .0728*bl)),
				show(k * (-.1246*r + 1.1329*g - .0083*bl)),
				show(k * (-.0182*r - .1006*g + 1.1187*bl)), 255,
			})
		}
	}
	return out
}
