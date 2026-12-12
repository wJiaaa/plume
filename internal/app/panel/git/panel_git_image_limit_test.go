// panel_git_image_limit_test.go 固定 Git Diff 图片解码前的原有总像素边界。
package git

import (
	"encoding/binary"
	"hash/crc32"
	"testing"
)

func gitImageHeader(width, height uint32) []byte {
	raw := make([]byte, 33)
	copy(raw, "\x89PNG\r\n\x1a\n")
	binary.BigEndian.PutUint32(raw[8:12], 13)
	copy(raw[12:16], "IHDR")
	binary.BigEndian.PutUint32(raw[16:20], width)
	binary.BigEndian.PutUint32(raw[20:24], height)
	raw[24], raw[25] = 8, 6
	binary.BigEndian.PutUint32(raw[29:33], crc32.ChecksumIEEE(raw[12:29]))
	return raw
}

func TestGitDiffImageDimensionsRetainPixelBoundary(t *testing.T) {
	for _, tc := range []struct {
		name          string
		width, height uint32
		want          bool
	}{
		{name: "small", width: 1200, height: 800, want: true},
		{name: "at-64-million", width: 8000, height: 8000, want: true},
		{name: "over-64-million", width: 8000, height: 8001, want: false},
		{name: "wide-under-limit", width: 64000, height: 1000, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := isGitDiffImageDimensionsSafe(gitImageHeader(tc.width, tc.height)); got != tc.want {
				t.Fatalf("原总像素边界改变，%dx%d got=%v want=%v", tc.width, tc.height, got, tc.want)
			}
		})
	}
	if !isGitDiffImageDimensionsSafe([]byte("unknown image format")) {
		t.Fatal("未知头格式应继续交给下游安全解码")
	}
	if bmp, width, height := decodeGitDiffBitmap(gitImageHeader(8000, 8001)); bmp != nil || width != 0 || height != 0 {
		t.Fatalf("超限图片不得进入位图解码，bmp=%v width=%d height=%d", bmp, width, height)
	}
}
