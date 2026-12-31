// panel_preview_ico.go 实现零新增依赖的纯 Go .ico 解码器（支持嵌入 PNG 与 1/4/8/24/32 位 DIB + AND 掩码），注册到标准库 image 包。
package preview

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
)

func init() {
	image.RegisterFormat("ico", "\x00\x00\x01\x00", decodeICO, decodeICOConfig)
}

type icoDirEntry struct {
	w, h     int
	bitCount uint16
	size     int
	offset   int
}

var errInvalidICO = errors.New("preview: invalid ico image")

func parseBestICOEntry(raw []byte) (icoDirEntry, []byte, error) {
	if len(raw) < 6 {
		return icoDirEntry{}, nil, errInvalidICO
	}
	if binary.LittleEndian.Uint16(raw[0:2]) != 0 || binary.LittleEndian.Uint16(raw[2:4]) != 1 {
		return icoDirEntry{}, nil, errInvalidICO
	}
	count := int(binary.LittleEndian.Uint16(raw[4:6]))
	if count <= 0 || count > 256 || len(raw) < 6+count*16 {
		return icoDirEntry{}, nil, errInvalidICO
	}
	var best icoDirEntry
	bestArea := 0
	for i := range count {
		base := 6 + i*16
		w, h := int(raw[base]), int(raw[base+1])
		if w == 0 {
			w = 256
		}
		if h == 0 {
			h = 256
		}
		bits := binary.LittleEndian.Uint16(raw[base+6 : base+8])
		sz := int(binary.LittleEndian.Uint32(raw[base+8 : base+12]))
		off := int(binary.LittleEndian.Uint32(raw[base+12 : base+16]))
		if sz <= 0 || off < 6+count*16 || off+sz > len(raw) {
			continue
		}
		area := w * h
		if area > bestArea || (area == bestArea && bits >= best.bitCount) {
			best = icoDirEntry{w: w, h: h, bitCount: bits, size: sz, offset: off}
			bestArea = area
		}
	}
	if bestArea == 0 {
		return icoDirEntry{}, nil, errInvalidICO
	}
	return best, raw[best.offset : best.offset+best.size], nil
}

func decodeICOConfig(r io.Reader) (image.Config, error) {
	raw, err := io.ReadAll(io.LimitReader(r, previewImageHeaderMaxBytes+1))
	if err != nil {
		return image.Config{}, err
	}
	entry, payload, err := parseBestICOEntry(raw)
	if err != nil {
		return image.Config{}, err
	}
	if bytes.HasPrefix(payload, []byte("\x89PNG\r\n\x1a\n")) {
		return png.DecodeConfig(bytes.NewReader(payload))
	}
	w, h := entry.w, entry.h
	if len(payload) >= 40 {
		dw := int(int32(binary.LittleEndian.Uint32(payload[4:8])))
		dh := int(int32(binary.LittleEndian.Uint32(payload[8:12])))
		if dh < 0 {
			dh = -dh
		}
		if dw > 0 && dh/2 > 0 {
			w, h = dw, dh/2
		}
	}
	return image.Config{ColorModel: color.NRGBAModel, Width: w, Height: h}, nil
}

func decodeICO(r io.Reader) (image.Image, error) {
	raw, err := io.ReadAll(io.LimitReader(r, previewImageGoMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > previewImageGoMaxBytes {
		return nil, errInvalidICO
	}
	_, payload, err := parseBestICOEntry(raw)
	if err != nil {
		return nil, err
	}
	if bytes.HasPrefix(payload, []byte("\x89PNG\r\n\x1a\n")) {
		if !IsImageDimensionsSafe(payload) {
			return nil, errInvalidICO
		}
		return png.Decode(bytes.NewReader(payload))
	}
	return decodeICODIB(payload)
}

func decodeICODIB(payload []byte) (image.Image, error) {
	w, h, bpp, hdrSize, clrUsed, topDown, err := parseICODIBHeader(payload)
	if err != nil {
		return nil, err
	}
	palette, off, err := parseICODIBPalette(payload, hdrSize, bpp, clrUsed)
	if err != nil {
		return nil, err
	}
	rowStride := ((w*bpp + 31) / 32) * 4
	xorEnd := off + rowStride*h
	if xorEnd > len(payload) {
		return nil, errInvalidICO
	}
	xorData := payload[off:xorEnd]
	maskStride := ((w + 31) / 32) * 4
	var maskData []byte
	if xorEnd+maskStride*h <= len(payload) {
		maskData = payload[xorEnd : xorEnd+maskStride*h]
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	hasAlpha := false
	for y := range h {
		srcY := h - 1 - y
		if topDown {
			srcY = y
		}
		row := xorData[srcY*rowStride:]
		for x := range w {
			px := readICODIBPixel(row, x, bpp, palette)
			if bpp == 32 && px.A != 0 {
				hasAlpha = true
			}
			img.SetNRGBA(x, y, px)
		}
	}
	if maskData != nil && (bpp != 32 || !hasAlpha) {
		applyICOANDMask(img, maskData, maskStride, w, h, topDown)
	}
	return img, nil
}

func parseICODIBHeader(payload []byte) (w, h, bpp, hdrSize, clrUsed int, topDown bool, err error) {
	if len(payload) < 40 {
		return 0, 0, 0, 0, 0, false, errInvalidICO
	}
	hdrSize = int(binary.LittleEndian.Uint32(payload[0:4]))
	w = int(int32(binary.LittleEndian.Uint32(payload[4:8])))
	rawH := int(int32(binary.LittleEndian.Uint32(payload[8:12])))
	planes := binary.LittleEndian.Uint16(payload[12:14])
	bpp = int(binary.LittleEndian.Uint16(payload[14:16]))
	comp := binary.LittleEndian.Uint32(payload[16:20])
	clrUsed = int(binary.LittleEndian.Uint32(payload[32:36]))
	if rawH < 0 {
		topDown = true
		rawH = -rawH
	}
	h = rawH / 2
	if hdrSize < 40 || hdrSize > len(payload) || w <= 0 || h <= 0 || planes != 1 || comp != 0 || int64(w)*int64(h) > maxPreviewImagePixel {
		return 0, 0, 0, 0, 0, false, errInvalidICO
	}
	return w, h, bpp, hdrSize, clrUsed, topDown, nil
}

func parseICODIBPalette(payload []byte, hdrSize, bpp, clrUsed int) ([]color.NRGBA, int, error) {
	if bpp == 24 || bpp == 32 {
		return nil, hdrSize, nil
	}
	if bpp != 1 && bpp != 4 && bpp != 8 {
		return nil, 0, errInvalidICO
	}
	nColors := clrUsed
	if nColors <= 0 || nColors > (1<<bpp) {
		nColors = 1 << bpp
	}
	if hdrSize+nColors*4 > len(payload) {
		return nil, 0, errInvalidICO
	}
	palette := make([]color.NRGBA, nColors)
	for i := range nColors {
		p := payload[hdrSize+i*4 : hdrSize+i*4+4]
		palette[i] = color.NRGBA{R: p[2], G: p[1], B: p[0], A: 255}
	}
	return palette, hdrSize + nColors*4, nil
}

func readICODIBPixel(row []byte, x, bpp int, palette []color.NRGBA) color.NRGBA {
	switch bpp {
	case 32:
		i := x * 4
		return color.NRGBA{R: row[i+2], G: row[i+1], B: row[i], A: row[i+3]}
	case 24:
		i := x * 3
		return color.NRGBA{R: row[i+2], G: row[i+1], B: row[i], A: 255}
	case 8:
		idx := int(row[x])
		if idx < len(palette) {
			return palette[idx]
		}
	case 4:
		b := row[x/2]
		idx := int((b >> 4) & 0x0F)
		if x&1 == 1 {
			idx = int(b & 0x0F)
		}
		if idx < len(palette) {
			return palette[idx]
		}
	case 1:
		idx := int((row[x/8] >> uint(7-(x&7))) & 1)
		if idx < len(palette) {
			return palette[idx]
		}
	}
	return color.NRGBA{}
}

func applyICOANDMask(img *image.NRGBA, maskData []byte, maskStride, w, h int, topDown bool) {
	for y := range h {
		srcY := h - 1 - y
		if topDown {
			srcY = y
		}
		mrow := maskData[srcY*maskStride:]
		for x := range w {
			transparent := ((mrow[x/8] >> uint(7-(x&7))) & 1) != 0
			px := img.NRGBAAt(x, y)
			if transparent {
				px.A = 0
			} else {
				px.A = 255
			}
			img.SetNRGBA(x, y, px)
		}
	}
}
