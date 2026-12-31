// Package doctext 提供纯 Go 零 cgo 的文档文字层抽取引擎：
// 支持 PDF（逐页抽字 + 康熙/CJK 部首单字 NFKC + 扫描件识别）、DOCX/ODT（含页眉页脚）、
// PPTX/ODP（按页含备注）、XLSX/XLSM/XLSB/ODS（每表 CSV）以及 12 类 ZIP 压缩包清单。
package doctext

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

const (
	// MaxChars 为单份文档抽取的字符上限（与旧版 MAX_CHARS = 120_000 一致）。
	MaxChars = 120_000
	// MaxDocumentBytes 限制读入内存解析的单份文档最大体积（64 MiB），防止恶意巨型文件 OOM。
	MaxDocumentBytes = 64 * 1024 * 1024
	// maxArchiveUncompressedBytes 限制单份 ZIP/PDF 文档解压到内存的总预算（32 MiB），防解压炸弹。
	maxArchiveUncompressedBytes = 32 * 1024 * 1024
	// maxArchiveEntries 限制单份 Office/ODF 文档最多解压的条目数。
	maxArchiveEntries = 200
)

type zipBudget struct {
	remainBytes int64
	remainFiles int
}

func newZipBudget() *zipBudget {
	return &zipBudget{remainBytes: maxArchiveUncompressedBytes, remainFiles: maxArchiveEntries}
}

func (b *zipBudget) readEntry(f *zip.File, perEntryLimit int64) ([]byte, error) {
	if f == nil {
		return nil, os.ErrNotExist
	}
	if b.remainFiles <= 0 || b.remainBytes <= 0 {
		return nil, fmt.Errorf("archive decompression budget exceeded")
	}
	b.remainFiles--
	limit := perEntryLimit
	if limit <= 0 || limit > b.remainBytes {
		limit = b.remainBytes
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, limit))
	b.remainBytes -= int64(len(data))
	if b.remainBytes < 0 {
		b.remainBytes = 0
	}
	return data, err
}

// UnreadableReason 说明文件里明明可能有文字、却没能抽出来的原因；空值表示没有这种情况。
type UnreadableReason string

const (
	UnreadableEncrypted   UnreadableReason = "encrypted"   // 文件加了密
	UnreadableUnsupported UnreadableReason = "unsupported" // 用了还不支持的存储方式，或数据已损坏
)

// Result 表示一次文档抽字结果；不支持的格式返回 (nil, nil)，无文字层扫描件返回 ImageOnly=true，
// 抽不出文字但不是扫描件时 Unreadable 写明原因。
type Result struct {
	Text       string
	Truncated  bool
	FullLength int
	ImageOnly  bool
	Unreadable UnreadableReason
	PageCount  int
}

var (
	zipLikeExts = map[string]bool{
		".zip": true, ".jar": true, ".war": true, ".ipa": true,
		".apk": true, ".aar": true, ".whl": true, ".nupkg": true,
		".vsix": true, ".epub": true, ".xpi": true, ".crx": true,
	}
	extractableExts = map[string]bool{
		".pdf": true, ".docx": true, ".odt": true, ".pptx": true, ".odp": true,
		".xlsx": true, ".xlsm": true, ".xlsb": true, ".ods": true,
		".zip": true, ".jar": true, ".war": true, ".ipa": true,
		".apk": true, ".aar": true, ".whl": true, ".nupkg": true,
		".vsix": true, ".epub": true, ".xpi": true, ".crx": true,
	}
	multiBlankLineRe = regexp.MustCompile(`\n{3,}`)
)

// IsExtractableExt 判断扩展名是否属于 doctext 支持抽字或列清单的文档格式（旧式 .doc/.xls/.ppt 返回 false）。
func IsExtractableExt(ext string) bool {
	e := strings.ToLower(strings.TrimSpace(ext))
	if e != "" && !strings.HasPrefix(e, ".") {
		e = "." + e
	}
	return extractableExts[e]
}

// Extract 从本地文件路径抽取文档文字层（单次限流读防 TOCTOU）；不支持的扩展名返回 (nil, nil)。
func Extract(path string) (*Result, error) {
	ext := strings.ToLower(filepath.Ext(path))
	if !extractableExts[ext] {
		return nil, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, nil
	}
	if !info.Mode().IsRegular() || info.Size() > MaxDocumentBytes {
		return nil, os.ErrInvalid
	}
	raw, err := io.ReadAll(io.LimitReader(f, MaxDocumentBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > MaxDocumentBytes {
		return nil, os.ErrInvalid
	}
	return ExtractBytes(filepath.Base(path), raw)
}

// ExtractBytes 根据文件名扩展名从字节切片抽取文档文字层；不支持的格式返回 (nil, nil)。
func ExtractBytes(name string, raw []byte) (*Result, error) {
	ext := strings.ToLower(filepath.Ext(name))
	if !extractableExts[ext] {
		return nil, nil
	}
	if len(raw) > MaxDocumentBytes {
		return nil, os.ErrInvalid
	}
	switch ext {
	case ".pdf":
		return extractPDF(raw)
	case ".docx":
		return extractDOCX(raw)
	case ".odt":
		return extractODT(raw)
	case ".pptx":
		return extractPPTX(raw)
	case ".odp":
		return extractODP(raw)
	case ".xlsx", ".xlsm":
		return extractXLSX(raw)
	case ".xlsb":
		return extractXLSB(raw)
	case ".ods":
		return extractODS(raw)
	default:
		if zipLikeExts[ext] {
			return extractZipListing(raw)
		}
		return nil, nil
	}
}

// FoldCJKRadicals 仅对 CJK 部首补充（U+2E80..U+2EFF）与康熙部首（U+2F00..U+2FDF）逐字做 NFKC 正规化，
// 且仅当折叠结果恰为单个 rune 时替换，严禁整段 NFKC 以免破坏全角标点与数学符号。
func FoldCJKRadicals(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if (r >= 0x2E80 && r <= 0x2EFF) || (r >= 0x2F00 && r <= 0x2FDF) {
			folded := norm.NFKC.String(string(r))
			if utf8.RuneCountInString(folded) == 1 {
				b.WriteString(folded)
				continue
			}
		}
		b.WriteRune(r)
	}
	return b.String()
}

// TidyText 清洗不可见注入控制符（Unicode Tag/Bidi/非法 C0），去除行尾空白、规范换行并压缩连续空行。
func TidyText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = stripInvisibleControlRunes(s)
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " \t")
	}
	joined := strings.Join(lines, "\n")
	joined = multiBlankLineRe.ReplaceAllString(joined, "\n\n")
	return strings.TrimSpace(joined)
}

func stripInvisibleControlRunes(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r >= 0xE0000 && r <= 0xE007F: // Unicode Tags（防隐形提示词注入）
			continue
		case (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) || r == 0x200E || r == 0x200F || r == 0x061C: // Bidi 覆盖/隔离控制符
			continue
		case r < 0x20 && r != '\t' && r != '\n' && r != '\r':
			continue
		case r == 0x7F:
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// TruncateMaxChars 按字符（rune）数截断文本至上限，返回截断后正文、是否发生截断及原始字符总数。
func TruncateMaxChars(s string, maxChars int) (string, bool, int) {
	if maxChars <= 0 {
		maxChars = MaxChars
	}
	runes := []rune(s)
	if len(runes) <= maxChars {
		return s, false, len(runes)
	}
	return string(runes[:maxChars]), true, len(runes)
}

func finalizeResult(text string, pageCount int) *Result {
	tidy := TidyText(text)
	truncatedText, truncated, fullLen := TruncateMaxChars(tidy, MaxChars)
	return &Result{
		Text:       truncatedText,
		Truncated:  truncated,
		FullLength: fullLen,
		PageCount:  pageCount,
	}
}

// LooksBinary 判断样本前 8192 字节是否含 NUL 或非空白 C0 控制字符占比超过 5%。
func LooksBinary(raw []byte) bool {
	if len(raw) == 0 {
		return false
	}
	sample := raw
	if len(sample) > 8192 {
		sample = sample[:8192]
	}
	if bytes.IndexByte(sample, 0) >= 0 {
		return true
	}
	ctrl := 0
	for _, b := range sample {
		if b < 0x20 && b != '\t' && b != '\n' && b != '\r' {
			ctrl++
		}
	}
	return float64(ctrl)/float64(len(sample)) > 0.05
}
