// zip_safe_test.go 验证 ZIP 中央目录条目数上限与防解压炸弹边界。
package ooxml

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestOpenZipSafeRejectsExcessCentralDirEntries(t *testing.T) {
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	for i := 0; i < MaxZipCentralDirEntries+5; i++ {
		_, err := zw.CreateHeader(&zip.FileHeader{Name: fmt.Sprintf("f%d", i), Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenZipSafe(context.Background(), zbuf.Bytes()); !errors.Is(err, ErrOutputTooLarge) {
		t.Fatalf("超过 %d 条目录项的 ZIP 必须返回 ErrOutputTooLarge，got=%v", MaxZipCentralDirEntries, err)
	}
}
