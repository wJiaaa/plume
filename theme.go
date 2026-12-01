package main

import (
	_ "embed"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/design"
)

//go:embed resources/logo.png
var plumeLogoPNG []byte

var plumeLogoBitmap = mustDecodeBitmap(plumeLogoPNG)

func mustDecodeBitmap(data []byte) *ui.Bitmap {
	bmp, err := ui.DecodeBitmap(data)
	if err != nil {
		panic(err)
	}
	return bmp
}

func plumeBrandLogo(c *ui.Context, key string, size float32) ui.Element {
	return design.BrandLogo(c, key, plumeLogoBitmap, size)
}
