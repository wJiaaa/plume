// xlsx_io.go 实现纯 Go .xlsx 模板生成与带 16MiB 解压上限及行数/单元格数硬限制的流式 ZIP/XML 读取（防 ZIP Bomb OOM）。
package sshops

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	// MaxXLSXEntryBytes 限制单个 .xlsx ZIP 条目解压后的最大字节数（16 MiB），彻底防止 ZIP Bomb OOM。
	MaxXLSXEntryBytes int64 = 16 * 1024 * 1024
	// MaxXLSXRows 限制单张工作表解析的最大行数。
	MaxXLSXRows = 10000
	// MaxXLSXCells 限制单张工作表解析的最大单元格总数。
	MaxXLSXCells = 100000
	// MaxXLSXSharedStrings 限制共享字符串表（xl/sharedStrings.xml）的最大条目数。
	MaxXLSXSharedStrings = 100000
)

// ErrXLSXLimitExceeded 表示 .xlsx 文件超出安全体积、行数或单元格数上限（疑似 ZIP Bomb）。
var ErrXLSXLimitExceeded = errors.New("ssh: xlsx exceeds safety limits")

// DefaultDownloadsDir 返回当前用户的默认下载目录路径（若不存在则回退至用户家目录）。
func DefaultDownloadsDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "."
	}
	dl := filepath.Join(home, "Downloads")
	if info, err := os.Stat(dl); err == nil && info.IsDir() {
		return dl
	}
	return home
}

// ExportTemplate 向指定路径导出标准 .xlsx 模板（纯 Go archive/zip + XML，零第三方依赖）。
func ExportTemplate(path string) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("ssh: export path required")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := BuildTemplateXLSX()
	if err != nil {
		return err
	}
	return writeFileAtomic0600(path, data)
}

// BuildTemplateXLSX 生成标准 OOXML .xlsx 模板字节流（表头 + 示例行）。
func BuildTemplateXLSX() ([]byte, error) {
	rows := [][]string{
		{"名称", "主机地址", "端口", "用户名", "密码", "分组", "标签", "备注"},
		{"prod-web-01", "10.0.0.10", "22", "root", "replace-me", "生产环境", "web,nginx", "示例行，导入前请替换为真实信息"},
	}
	return BuildXLSXBytes(rows)
}

// BuildXLSXBytes 将二维字符串表格编码为标准 .xlsx 字节流（供模板导出与单元测试共用）。
func BuildXLSXBytes(rows [][]string) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	files := map[string]string{
		"[Content_Types].xml":        `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/><Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/></Types>`,
		"_rels/.rels":                `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`,
		"xl/workbook.xml":            `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="SSHHosts" sheetId="1" r:id="rId1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/><Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/></Relationships>`,
		"xl/styles.xml":              `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><fonts count="1"><font><sz val="11"/><name val="Calibri"/></font></fonts><fills count="1"><fill><patternFill patternType="none"/></fill></fills><borders count="1"><border/></borders><cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs><cellXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/></cellXfs></styleSheet>`,
		"xl/worksheets/sheet1.xml":   buildSheetXML(rows),
	}

	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			return nil, err
		}
		if _, err := io.WriteString(w, content); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func buildSheetXML(rows [][]string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	b.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)
	for rIdx, row := range rows {
		rowNum := rIdx + 1
		fmt.Fprintf(&b, `<row r="%d">`, rowNum)
		for cIdx, val := range row {
			ref := colIndexToLetters(cIdx) + strconv.Itoa(rowNum)
			var esc bytes.Buffer
			_ = xml.EscapeText(&esc, []byte(val))
			fmt.Fprintf(&b, `<c r="%s" t="inlineStr"><is><t>%s</t></is></c>`, ref, esc.String())
		}
		b.WriteString(`</row>`)
	}
	b.WriteString(`</sheetData></worksheet>`)
	return b.String()
}

func colIndexToLetters(idx int) string {
	var out []byte
	n := idx + 1
	for n > 0 {
		rem := (n - 1) % 26
		out = append([]byte{byte('A' + rem)}, out...)
		n = (n - 1) / 26
	}
	return string(out)
}

func colLettersToIndex(ref string) int {
	col := 0
	for i := 0; i < len(ref); i++ {
		ch := ref[i]
		if ch >= 'A' && ch <= 'Z' {
			col = col*26 + int(ch-'A'+1)
		} else if ch >= 'a' && ch <= 'z' {
			col = col*26 + int(ch-'a'+1)
		} else {
			break
		}
	}
	return col - 1
}

func readZipEntryLimited(f *zip.File, limit int64) ([]byte, error) {
	if f.UncompressedSize64 > uint64(limit) {
		return nil, fmt.Errorf("%w: entry %s declared size %d exceeds %d bytes", ErrXLSXLimitExceeded, f.Name, f.UncompressedSize64, limit)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()
	data, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w: entry %s exceeds %d bytes", ErrXLSXLimitExceeded, f.Name, limit)
	}
	return data, nil
}

func readSharedStrings(zr *zip.Reader) ([]string, error) {
	for _, f := range zr.File {
		if !strings.EqualFold(f.Name, "xl/sharedStrings.xml") {
			continue
		}
		data, err := readZipEntryLimited(f, MaxXLSXEntryBytes)
		if err != nil {
			return nil, err
		}
		dec := xml.NewDecoder(bytes.NewReader(data))
		var out []string
		for {
			tok, err := dec.Token()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return nil, fmt.Errorf("ssh: decode sharedStrings: %w", err)
			}
			se, ok := tok.(xml.StartElement)
			if !ok || se.Name.Local != "si" {
				continue
			}
			if len(out) >= MaxXLSXSharedStrings {
				return nil, fmt.Errorf("%w: sharedStrings exceeds %d entries", ErrXLSXLimitExceeded, MaxXLSXSharedStrings)
			}
			var si xlsxSI
			if err := dec.DecodeElement(&si, &se); err != nil {
				return nil, fmt.Errorf("ssh: decode sharedStrings item: %w", err)
			}
			out = append(out, joinSI(si))
		}
		return out, nil
	}
	return nil, nil
}

func readFirstWorksheet(zr *zip.Reader) (xlsxWorksheet, error) {
	var target *zip.File
	for _, f := range zr.File {
		if strings.EqualFold(f.Name, "xl/worksheets/sheet1.xml") {
			target = f
			break
		}
		if target == nil && strings.HasPrefix(strings.ToLower(f.Name), "xl/worksheets/sheet") && strings.HasSuffix(strings.ToLower(f.Name), ".xml") {
			target = f
		}
	}
	if target == nil {
		return xlsxWorksheet{}, errors.New("ssh: xlsx missing worksheet")
	}
	data, err := readZipEntryLimited(target, MaxXLSXEntryBytes)
	if err != nil {
		return xlsxWorksheet{}, err
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	var ws xlsxWorksheet
	totalCells := 0
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return xlsxWorksheet{}, fmt.Errorf("ssh: decode worksheet: %w", err)
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "row" {
			continue
		}
		if len(ws.Rows) >= MaxXLSXRows {
			return xlsxWorksheet{}, fmt.Errorf("%w: worksheet exceeds %d rows", ErrXLSXLimitExceeded, MaxXLSXRows)
		}
		var row xlsxRow
		if err := dec.DecodeElement(&row, &se); err != nil {
			return xlsxWorksheet{}, fmt.Errorf("ssh: decode worksheet row: %w", err)
		}
		totalCells += len(row.Cells)
		if totalCells > MaxXLSXCells {
			return xlsxWorksheet{}, fmt.Errorf("%w: worksheet exceeds %d cells", ErrXLSXLimitExceeded, MaxXLSXCells)
		}
		ws.Rows = append(ws.Rows, row)
	}
	return ws, nil
}
