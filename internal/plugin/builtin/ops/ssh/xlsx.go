// xlsx.go 实现 SSH 主机库 .xlsx 导入预览解析、全字段公式注入检测（覆盖前导空白/控制符与密码列风险）与勾选提交。
package sshops

import (
	"archive/zip"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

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

// ParseImportXLSX 解析 .xlsx 文件并结合现有主机库生成导入预览（含公式/注入风险行禁用勾选，严防 ZIP Bomb）。
func ParseImportXLSX(path string, store *Store) (ImportPreview, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return ImportPreview{}, fmt.Errorf("ssh: open xlsx: %w", err)
	}
	defer func() { _ = zr.Close() }()

	sst, err := readSharedStrings(&zr.Reader)
	if err != nil {
		return ImportPreview{}, err
	}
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
		pwdFormulaRisk := false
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
				if col == 4 {
					pwdFormulaRisk = true
				}
			}
			if strings.TrimSpace(val) != "" {
				nonEmpty = true
			}
			if col >= 0 && col < len(cells) {
				if col == 4 {
					cells[col] = val
				} else {
					cells[col] = strings.TrimSpace(val)
				}
			}
		}
		if !nonEmpty && !hasFormula {
			continue
		}
		if idx == 0 && !hasFormula && looksLikeHeaderRow(cells) {
			continue
		}

		item := validateImportRow(rowNum, cells, hasFormula, pwdFormulaRisk, store, seenEndpoints)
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

func validateImportRow(rowNum int, cells []string, hasFormula, pwdFormulaRisk bool, store *Store, seen map[string]bool) ImportRow {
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
		if pwdFormulaRisk {
			reasons = append(reasons, "含公式或密码列风险前缀，已禁用勾选")
		} else {
			reasons = append(reasons, "含公式单元格，已禁用勾选")
		}
	}
	if row.Name == "" || row.Address == "" || row.User == "" || strings.TrimSpace(row.Password) == "" {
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
	if isFormulaRiskCell(val) {
		isFormula = true
	}
	return val, isFormula
}

// isFormulaRiskCell 检测潜在表格公式注入前缀：覆盖原始前导 \t/\r/\n 以及前导空白/控制符（含 \v/\f 与非法 XML 替换符）后的 =/+/-/@。
func isFormulaRiskCell(raw string) bool {
	if raw == "" {
		return false
	}
	switch raw[0] {
	case '\t', '\r', '\n':
		return true
	}
	trimmed := strings.TrimLeftFunc(raw, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\r' || r == '\n' || r == '\v' || r == '\f' ||
			unicode.IsSpace(r) || unicode.IsControl(r) || r == '\uFFFD'
	})
	if trimmed == "" {
		return false
	}
	switch trimmed[0] {
	case '=', '+', '-', '@':
		return true
	}
	return false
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
