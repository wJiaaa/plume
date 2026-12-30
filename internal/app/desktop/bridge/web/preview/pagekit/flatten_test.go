package pagekit

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func TestFlattenPNGPutsPageColorBehindTransparentPixels(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	src.SetNRGBA(1, 0, color.NRGBA{R: 200, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(FlattenPNG(buf.Bytes(), "#102030")))
	if err != nil {
		t.Fatal(err)
	}
	if got := color.NRGBAModel.Convert(img.At(0, 0)); got != (color.NRGBA{R: 0x10, G: 0x20, B: 0x30, A: 255}) {
		t.Errorf("透明处应露出正文底色，实际 %v", got)
	}
	if got := color.NRGBAModel.Convert(img.At(1, 0)); got != (color.NRGBA{R: 200, A: 255}) {
		t.Errorf("不透明处应保持原样，实际 %v", got)
	}
	if raw := []byte("not a png"); !bytes.Equal(FlattenPNG(raw, "#102030"), raw) {
		t.Error("解不开的图片应原样返回")
	}
}
