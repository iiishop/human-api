package contactsheet

import (
	"image"
	"testing"
)

func TestSheet(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 20, 10))
	sheet, e := Render([]image.Image{img, img})
	if e != nil || sheet.Bounds().Dx() <= sheet.Bounds().Dy() {
		t.Fatal(e)
	}
	if _, e = Render(nil); e == nil {
		t.Fatal("empty sheet")
	}
}
