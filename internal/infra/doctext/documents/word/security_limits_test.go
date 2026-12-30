// security_limits_test.go 验证 Word 页眉页脚全局输出预算与脚注/尾注上下文取消边界。
package word

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"plume/internal/infra/doctext/documents/ooxml"
)

func buildWordTestZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create zip entry %s: %v", name, err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatalf("write zip entry %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func TestWordHFSharedOutputBudgetAndNotesCancel(t *testing.T) {
	hfFiles := map[string][]byte{
		"word/header1.xml":   []byte(`<?xml version="1.0"?><w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:r><w:t>` + strings.Repeat("A", 4000) + `</w:t></w:r></w:p></w:hdr>`),
		"word/header2.xml":   []byte(`<?xml version="1.0"?><w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:r><w:t>` + strings.Repeat("B", 4000) + `</w:t></w:r></w:p></w:hdr>`),
		"word/footnotes.xml": []byte(`<?xml version="1.0"?><w:footnotes xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:footnote w:id="1"><w:p><w:r><w:t>n1</w:t></w:r></w:p></w:footnote></w:footnotes>`),
	}
	zaHF, err := ooxml.OpenZipSafe(context.Background(), buildWordTestZip(t, hfFiles))
	if err != nil {
		t.Fatal(err)
	}
	sheet := loadWordStyleSheet(zaHF)
	stHF := &ooxml.HTMLRenderState{Ctx: context.Background(), Archive: zaHF, BaseDir: "word", OutputLimit: 5000}
	if err := appendHFSection(context.Background(), stHF, sheet, "word/header", "header"); !errors.Is(err, ooxml.ErrOutputTooLarge) {
		t.Fatalf("多页眉共享全局输出预算超限必须返回 ErrOutputTooLarge，got=%v", err)
	}

	canceledNotesCtx, cancelNotes := context.WithCancel(context.Background())
	cancelNotes()
	stNotes := &ooxml.HTMLRenderState{Ctx: canceledNotesCtx, Archive: zaHF, BaseDir: "word", OutputLimit: 65536}
	if err := appendNotesSection(stNotes, "word/footnotes.xml", "footnote", "脚注"); err == nil {
		t.Fatal("appendNotesSection 在已取消 ctx 下必须返回错误")
	}
}
