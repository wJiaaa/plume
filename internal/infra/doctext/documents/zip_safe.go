// zip_safe.go 提供防解压炸弹的 ZIP 读取预算、白名单内嵌图片 DataURI 编码、安全链接过滤与电子表格列标辅助。
package documents

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	maxZipUncompressedBytes = 48 * 1024 * 1024
	maxZipEntriesRead       = 400
	maxZipCentralDirEntries = 10000
	maxInlineImageBytes     = 2 * 1024 * 1024
	maxTotalInlineImgBytes  = 6 * 1024 * 1024
)

var nowFunc = time.Now

type zipArchive struct {
	ctx    context.Context
	reader *zip.Reader
	byName map[string]*zip.File
	budget *zipBudget
}

type zipBudget struct {
	remainBytes int64
	remainFiles int
}

func openZipSafe(ctx context.Context, raw []byte) (*zipArchive, error) {
	if err := checkCtx(ctx); err != nil {
		return nil, err
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, fmt.Errorf("文件格式损坏或不是有效的压缩文档：%v", err)
	}
	if len(zr.File) > maxZipCentralDirEntries {
		return nil, ErrOutputTooLarge
	}
	byName := make(map[string]*zip.File, len(zr.File))
	for i, f := range zr.File {
		if i&2047 == 0 {
			if err := checkCtx(ctx); err != nil {
				return nil, err
			}
		}
		clean := strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(f.Name, "\\", "/")), "/")
		byName[clean] = f
	}
	return &zipArchive{
		ctx:    ctx,
		reader: zr,
		byName: byName,
		budget: &zipBudget{
			remainBytes: maxZipUncompressedBytes,
			remainFiles: maxZipEntriesRead,
		},
	}, nil
}

func (z *zipArchive) readEntry(name string, perEntryLimit int64) ([]byte, error) {
	if err := checkCtx(z.ctx); err != nil {
		return nil, err
	}
	clean := strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(name, "\\", "/")), "/")
	f, ok := z.byName[clean]
	if !ok || f == nil {
		return nil, errors.New("not found")
	}
	if z.budget.remainFiles <= 0 || z.budget.remainBytes <= 0 {
		return nil, ErrOutputTooLarge
	}
	z.budget.remainFiles--
	limit := perEntryLimit
	if limit <= 0 || limit > z.budget.remainBytes {
		limit = z.budget.remainBytes
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()

	var buf bytes.Buffer
	chunk := make([]byte, 32*1024)
	var total int64
	for {
		if err := checkCtx(z.ctx); err != nil {
			return nil, err
		}
		n, rerr := rc.Read(chunk)
		if n > 0 {
			total += int64(n)
			if total > limit {
				return nil, ErrOutputTooLarge
			}
			buf.Write(chunk[:n])
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			return nil, rerr
		}
	}
	z.budget.remainBytes -= total
	if z.budget.remainBytes < 0 {
		z.budget.remainBytes = 0
	}
	return buf.Bytes(), nil
}

// ColumnLabel 将 0-based 列号转换为 Excel 标准字母列标（0->A, 25->Z, 26->AA, 63->BL）。
func ColumnLabel(col int) string {
	if col < 0 {
		return ""
	}
	var buf [8]byte
	pos := len(buf)
	n := col + 1
	for n > 0 && pos > 0 {
		n--
		pos--
		buf[pos] = byte('A' + (n % 26))
		n /= 26
	}
	return string(buf[pos:])
}

// SheetHeaders 生成从 A 开始的 count 个电子表格列标切片。
func SheetHeaders(count int) []string {
	if count <= 0 {
		return nil
	}
	if count > MaxCols {
		count = MaxCols
	}
	headers := make([]string, count)
	for i := 0; i < count; i++ {
		headers[i] = ColumnLabel(i)
	}
	return headers
}

// parseCellRef 解析 Excel 单元格坐标（如 "C12"），返回 0-based 列号和 1-based 行号。
func parseCellRef(ref string) (col int, row int, ok bool) {
	colVal := 0
	seenCol := false
	i := 0
	for i < len(ref) {
		ch := ref[i]
		if ch >= 'A' && ch <= 'Z' {
			colVal = colVal*26 + int(ch-'A'+1)
			seenCol = true
			i++
		} else if ch >= 'a' && ch <= 'z' {
			colVal = colVal*26 + int(ch-'a'+1)
			seenCol = true
			i++
		} else {
			break
		}
		if colVal > 16384 {
			return -1, 0, false
		}
	}
	if !seenCol {
		return -1, 0, false
	}
	if i < len(ref) {
		if r, err := strconv.Atoi(ref[i:]); err == nil && r > 0 {
			row = r
		}
	}
	return colVal - 1, row, true
}

// safeHyperlink 仅放行 http / https / mailto 外部链接，过滤 javascript: / file: / data: 等危险协议。
func safeHyperlink(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "mailto":
		return s
	default:
		return ""
	}
}

// inlineImageDataURI 校验内嵌图片属于安全位图白名单（PNG/JPEG/GIF/WebP/BMP）并编码为 data: URI。
func inlineImageDataURI(entryPath string, data []byte) (string, bool) {
	if len(data) == 0 || len(data) > maxInlineImageBytes {
		return "", false
	}
	mime := detectAllowedImageMIME(entryPath, data)
	if mime == "" {
		return "", false
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data), true
}

func detectAllowedImageMIME(entryPath string, data []byte) string {
	switch {
	case len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}):
		return "image/png"
	case len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF:
		return "image/jpeg"
	case len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a"):
		return "image/gif"
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp"
	case len(data) >= 2 && data[0] == 'B' && data[1] == 'M':
		return "image/bmp"
	}
	// 扩展名二次兜底（仍绝不放行 SVG/HTML/XML 等可执行类型）。
	switch strings.ToLower(path.Ext(entryPath)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".bmp":
		return "image/bmp"
	default:
		return ""
	}
}

func resolveOOXMLTarget(baseDir, target string) string {
	t := strings.ReplaceAll(strings.TrimSpace(target), "\\", "/")
	if t == "" {
		return ""
	}
	if strings.HasPrefix(t, "/") {
		return strings.TrimPrefix(path.Clean(t), "/")
	}
	return strings.TrimPrefix(path.Clean("/"+path.Join(baseDir, t)), "/")
}

func sortNatural(names []string) {
	sort.Slice(names, func(i, j int) bool {
		return naturalLess(names[i], names[j])
	})
}

func naturalLess(a, b string) bool {
	ia, ib := 0, 0
	for ia < len(a) && ib < len(b) {
		da := a[ia] >= '0' && a[ia] <= '9'
		db := b[ib] >= '0' && b[ib] <= '9'
		if da && db {
			ea, eb := ia, ib
			for ea < len(a) && a[ea] >= '0' && a[ea] <= '9' {
				ea++
			}
			for eb < len(b) && b[eb] >= '0' && b[eb] <= '9' {
				eb++
			}
			na, _ := strconv.Atoi(a[ia:ea])
			nb, _ := strconv.Atoi(b[ib:eb])
			if na != nb {
				return na < nb
			}
			ia, ib = ea, eb
			continue
		}
		if a[ia] != b[ib] {
			return a[ia] < b[ib]
		}
		ia++
		ib++
	}
	return len(a) < len(b)
}

// formatFloatClean 将电子表格浮点数格式化为紧凑可读字符串。
func formatFloatClean(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// finalizeGridTable 按实际出现的最大列数对齐每行长度并生成 A..BL 表头。
func finalizeGridTable(name string, rows [][]Cell, rowNums []int, maxColSeen, totalRows int) GridTable {
	totalCols := maxColSeen
	if totalCols < 1 && len(rows) > 0 {
		totalCols = 1
	}
	shownCols := totalCols
	truncatedCols := false
	if shownCols > MaxCols {
		shownCols = MaxCols
		truncatedCols = true
	}
	for i := range rows {
		if len(rows[i]) < shownCols {
			padded := make([]Cell, shownCols)
			copy(padded, rows[i])
			rows[i] = padded
		} else if len(rows[i]) > shownCols {
			rows[i] = rows[i][:shownCols]
		}
	}
	if totalRows < len(rows) {
		totalRows = len(rows)
	}
	return GridTable{
		Name:           name,
		Kind:           "sheet",
		Headers:        SheetHeaders(shownCols),
		ShowRowNumbers: true,
		RowNumbers:     rowNums,
		Rows:           rows,
		TotalRows:      totalRows,
		TotalCols:      totalCols,
		TruncatedRows:  totalRows > len(rows),
		TruncatedCols:  truncatedCols,
	}
}
