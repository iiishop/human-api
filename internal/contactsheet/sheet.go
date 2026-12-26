package contactsheet

import (
	"errors"
	"image"
	"math"
	"strconv"

	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

// Render preserves input order and aspect ratio, with one-based labels.
func Render(images []image.Image) (*image.RGBA, error) {
	if len(images) == 0 || len(images) > 64 {
		return nil, errors.New("expected 1 to 64 images")
	}
	const cell = 256
	cols := int(math.Ceil(math.Sqrt(float64(len(images)))))
	rows := (len(images) + cols - 1) / cols
	dst := image.NewRGBA(image.Rect(0, 0, cols*cell, rows*cell))
	draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
	label := font.Drawer{Dst: dst, Src: image.Black, Face: basicfont.Face7x13}
	for i, img := range images {
		if img == nil || img.Bounds().Empty() {
			return nil, errors.New("empty image")
		}
		x, y := i%cols*cell, i/cols*cell
		b := img.Bounds()
		scale := float64(cell-32) / float64(max(b.Dx(), b.Dy()))
		w, h := max(1, int(float64(b.Dx())*scale)), max(1, int(float64(b.Dy())*scale))
		p := image.Pt(x+(cell-w)/2, y+(cell-h-20)/2)
		draw.ApproxBiLinear.Scale(dst, image.Rect(0, 0, w, h).Add(p), img, b, draw.Over, nil)
		label.Dot = fixed.P(x+cell/2-7, y+cell-7)
		label.DrawString(strconv.Itoa(i + 1))
	}
	return dst, nil
}
