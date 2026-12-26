package contactsheet

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"

	"github.com/disintegration/imaging"
	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	_ "golang.org/x/image/webp"
)

// Page decodes one bounded image at a time. A broken source keeps its slot.
func Page(code string, first, total int, files [][]byte) ([]byte, []int, error) {
	if len(files) < 1 || len(files) > 10 || first < 1 || first+len(files)-1 > total {
		return nil, nil, fmt.Errorf("invalid image page")
	}
	cols := min(3, len(files))
	if len(files) == 4 {
		cols = 2
	}
	rows := (len(files) + cols - 1) / cols
	width := (1440-24)/cols - 24
	dst := image.NewRGBA(image.Rect(0, 0, 1440, 104+rows*472))
	bg := image.NewUniform(color.RGBA{237, 240, 243, 255})
	ink := image.NewUniform(color.RGBA{22, 34, 54, 255})
	draw.Draw(dst, dst.Bounds(), bg, image.Point{}, draw.Src)
	f, e := opentype.Parse(gobold.TTF)
	if e != nil {
		return nil, nil, e
	}
	large, e := opentype.NewFace(f, &opentype.FaceOptions{DPI: 72, Size: 96})
	if e != nil {
		return nil, nil, e
	}
	defer large.Close()
	small, e := opentype.NewFace(f, &opentype.FaceOptions{DPI: 72, Size: 52})
	if e != nil {
		return nil, nil, e
	}
	defer small.Close()
	d := font.Drawer{Dst: dst, Face: small, Src: ink, Dot: fixed.P(24, 69)}
	d.DrawString(fmt.Sprintf("[#%s]    %d / %d     ·     %d–%d", code, (first-1)/10+1, (total+9)/10, first, first+len(files)-1))
	var missing []int
	for i, data := range files {
		x, y := 24+i%cols*(width+24), 104+i/cols*472
		area := image.Rect(x, y, x+width, y+448)
		draw.Draw(dst, area, image.White, image.Point{}, draw.Src)
		cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
		var img image.Image
		if err == nil && cfg.Height > 0 && cfg.Width > 0 && cfg.Width <= 24000000/cfg.Height {
			img, _ = imaging.Decode(bytes.NewReader(data), imaging.AutoOrientation(true))
		}
		if img == nil {
			missing = append(missing, first+i)
			d.Face = small
			d.Src = ink
			d.Dot = fixed.P(x+32, y+300)
			d.DrawString("Unavailable")
		} else {
			b := img.Bounds()
			w, h := width, 324
			if b.Dx()*h > b.Dy()*w {
				h = max(1, b.Dy()*w/b.Dx())
			} else {
				w = max(1, b.Dx()*h/b.Dy())
			}
			p := image.Pt(x+(width-w)/2, y+118+(324-h)/2)
			draw.ApproxBiLinear.Scale(dst, image.Rect(0, 0, w, h).Add(p), img, b, draw.Over, nil)
		}
		label := fmt.Sprint(first + i)
		d.Face = large
		tw := d.MeasureString(label).Ceil()
		bw := max(112, tw+40)
		for dy := 0; dy < 112; dy++ {
			inset := 0
			v := max(0, 22-min(dy, 111-dy))
			for (22-inset)*(22-inset)+v*v > 22*22 {
				inset++
			}
			draw.Draw(dst, image.Rect(x+inset, y+dy, x+bw-inset, y+dy+1), ink, image.Point{}, draw.Src)
		}
		d.Src = image.White
		d.Dot = fixed.P(x+(bw-tw)/2, y+91)
		d.DrawString(label)
	}
	var out bytes.Buffer
	e = png.Encode(&out, dst)
	return out.Bytes(), missing, e
}
