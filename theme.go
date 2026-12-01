package main

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/assets"
	"plume/internal/ui/design"
)

var plumeLogoBitmap = mustDecodeBitmap(assets.BrandLogoPNG())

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
