// xlsx.go 纯 Go 零三方依赖实现 SSH 主机库 .xlsx 模板导出与解析导入（校验必填、端口、重复与含公式行禁用勾选）。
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

type xlsxSST struct {
	Items []xlsxSI `xml:"si"`
}
type xlsxSI struct {
	T string    `xml:"t"`
	R []xlsxRun `xml:"r"`
}
type xlsxRun struct {
	T string `xml:"t"`
}
type xlsxWorksheet struct {
	Rows []xlsxRow `xml:"sheetData>row"`
}
type xlsxRow struct {
	Num   int        `xml:"r,attr"`
	Cells []xlsxCell `xml:"c"`
}
type xlsxCell struct {
	Ref     string       `xml:"r,attr"`
	Type    string       `xml:"t,attr"`
	Formula *xlsxFormula `xml:"f"`
	Value   string       `xml:"v"`
	Inline  *xlsxSI      `xml:"is"`
}
type xlsxFormula struct {
	Body string `xml:",chardata"`
}

// ParseImportXLSX 解析 .xlsx 文件并结合现有主机库生成导入预览（含公式单元格行禁用勾选）。
func ParseImportXLSX(path string, store *Store) (ImportPreview, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return ImportPreview{}, fmt.Errorf("ssh: open xlsx: %w", err)
	}
	defer zr.Close()

	sst := readSharedStrings(&zr.Reader)
	sheetData, err := readFirstWorksheet(&zr.Reader)
	if err != nil {
		return ImportPreview{}, err
	}

	preview := ImportPreview{Path: path}
	seenEndpoints := map[string]bool{}

	for idx, xrow := range sheetData.Rows {
		rowNum := xrow.Num
		if rowNum <= 0 {
			rowNum = idx + 1
		}
		cells := make([]string, 8)
		hasFormula := false
		nonEmpty := false

		for ci, c := range xrow.Cells {
			col := ci
			if c.Ref != "" {
				if parsedCol := colLettersToIndex(c.Ref); parsedCol >= 0 {
					col = parsedCol
				}
			}
			val, isFormula := decodeXLSXCell(c, sst)
			if isFormula {
				hasFormula = true
			}
			if strings.TrimSpace(val) != "" {
				nonEmpty = true
			}
			if col >= 0 && col < len(cells) {
				cells[col] = strings.TrimSpace(val)
			}
		}
		if !nonEmpty && !hasFormula {
			continue
		}
		if idx == 0 && looksLikeHeaderRow(cells) {
			continue
		}

		item := validateImportRow(rowNum, cells, hasFormula, store, seenEndpoints)
		preview.Rows = append(preview.Rows, item)
		switch {
		case item.HasFormula:
			preview.FormulaCount++
		case item.Duplicate:
			preview.DuplicateCnt++
		case !item.Selectable:
			preview.ErrorCount++
		default:
			preview.ValidCount++
		}
	}
	return preview, nil
}

// CommitImport 将预览中用户已勾选且允许导入（Selectable && Selected && !HasFormula）的行写入加密主机库。
func CommitImport(store *Store, preview ImportPreview) (imported int, skipped int, err error) {
	if store == nil {
		return 0, 0, errors.New("ssh: store unavailable")
	}
	for _, row := range preview.Rows {
		if !row.Selected || !row.Selectable || row.HasFormula {
			skipped++
			continue
		}
		_, uerr := store.Upsert(HostInput{
			Name:     row.Name,
			Address:  row.Address,
			Port:     row.Port,
			User:     row.User,
			Password: row.Password,
			Group:    row.Group,
			Tags:     row.Tags,
			Notes:    row.Notes,
		})
		if uerr != nil {
			return imported, skipped, uerr
		}
		imported++
	}
	return imported, skipped, nil
}

func validateImportRow(rowNum int, cells []string, hasFormula bool, store *Store, seen map[string]bool) ImportRow {
	row := ImportRow{
		RowNum:     rowNum,
		Name:       cells[0],
		Address:    cells[1],
		User:       cells[3],
		Password:   cells[4],
		Group:      cells[5],
		Tags:       normalizeTags([]string{cells[6]}),
		Notes:      cells[7],
		HasFormula: hasFormula,
	}

	portStr := strings.TrimSpace(cells[2])
	portValid := true
	if portStr == "" {
		row.Port = DefaultSSHPort
	} else {
		p, err := strconv.Atoi(portStr)
		if err != nil || p < 1 || p > 65535 {
			portValid = false
		} else {
			row.Port = p
		}
	}

	var reasons []string
	if hasFormula {
		reasons = append(reasons, "含公式单元格，已禁用勾选")
	}
	if row.Name == "" || row.Address == "" || row.User == "" || row.Password == "" {
		reasons = append(reasons, "缺少必填字段（名称/主机地址/用户名/密码）")
	}
	if !portValid {
		reasons = append(reasons, "端口非法（须为 1-65535）")
	}
	if row.Address != "" && row.User != "" && portValid {
		epKey := duplicateKey(row.User, row.Address, row.Port)
		if seen[epKey] || (store != nil && store.HasDuplicateEndpoint(row.User, row.Address, row.Port)) {
			row.Duplicate = true
			reasons = append(reasons, "重复主机（已存在相同 用户名@地址:端口）")
		} else if !hasFormula && len(reasons) == 0 {
			seen[epKey] = true
		}
	}

	if len(reasons) == 0 {
		row.Selectable = true
		row.Selected = true
	} else {
		row.Selectable = false
		row.Selected = false
		row.Reason = strings.Join(reasons, "；")
	}
	return row
}

func looksLikeHeaderRow(cells []string) bool {
	c0 := strings.ToLower(strings.TrimSpace(cells[0]))
	c1 := strings.ToLower(strings.TrimSpace(cells[1]))
	return (c0 == "名称" || c0 == "name" || c0 == "主机名") &&
		(c1 == "主机地址" || c1 == "host" || c1 == "address" || c1 == "ip")
}

func decodeXLSXCell(c xlsxCell, sst []string) (string, bool) {
	isFormula := c.Formula != nil
	var val string
	switch c.Type {
	case "s":
		if idx, err := strconv.Atoi(strings.TrimSpace(c.Value)); err == nil && idx >= 0 && idx < len(sst) {
			val = sst[idx]
		}
	case "inlineStr":
		if c.Inline != nil {
			val = joinSI(*c.Inline)
		}
	default:
		val = c.Value
	}
	if strings.HasPrefix(strings.TrimSpace(val), "=") {
		isFormula = true
	}
	return val, isFormula
}

func joinSI(si xlsxSI) string {
	if len(si.R) == 0 {
		return si.T
	}
	var b strings.Builder
	for _, r := range si.R {
		b.WriteString(r.T)
	}
	return b.String()
}

func readSharedStrings(zr *zip.Reader) []string {
	for _, f := range zr.File {
		if strings.EqualFold(f.Name, "xl/sharedStrings.xml") {
			rc, err := f.Open()
			if err != nil {
				return nil
			}
			defer rc.Close()
			var sst xlsxSST
			if xml.NewDecoder(rc).Decode(&sst) != nil {
				return nil
			}
			out := make([]string, len(sst.Items))
			for i, item := range sst.Items {
				out[i] = joinSI(item)
			}
			return out
		}
	}
	return nil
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
	rc, err := target.Open()
	if err != nil {
		return xlsxWorksheet{}, err
	}
	defer rc.Close()
	var ws xlsxWorksheet
	if err := xml.NewDecoder(rc).Decode(&ws); err != nil {
		return xlsxWorksheet{}, fmt.Errorf("ssh: decode worksheet: %w", err)
	}
	return ws, nil
}
