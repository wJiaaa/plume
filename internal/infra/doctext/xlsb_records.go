// xlsb_records.go 解读 XLSB（BIFF12）里的工作簿、样式和单元格记录，供抽字与只读表格预览共享。
package doctext

import (
	"encoding/binary"
	"fmt"
	"math"
	"strconv"
)

const (
	xlsbRecNumFmt       = 0x002C
	xlsbRecXF           = 0x002F
	xlsbRecWorkbookPr   = 0x0099
	xlsbRecSheet        = 0x009C
	xlsbRecBeginCellXFs = 0x0269
	xlsbRecEndCellXFs   = 0x026A
)

// XLSBSheet 是 XLSB 工作簿里登记的一张表，按界面上的标签顺序排列。
type XLSBSheet struct {
	Name  string
	RelID string // 在 xl/_rels/workbook.bin.rels 里对应的关系号
}

// ParseXLSBWorkbook 读取 xl/workbook.bin 里的工作表清单，以及是否采用 1904 日期基准。
func ParseXLSBWorkbook(data []byte) (sheets []XLSBSheet, date1904 bool) {
	readBIFF12Records(data, func(recID uint32, p []byte) bool {
		switch recID {
		case xlsbRecWorkbookPr:
			date1904 = len(p) >= 4 && p[0]&0x01 != 0
		case xlsbRecSheet:
			if len(p) <= 12 {
				return true
			}
			relID, n := ReadXLWideString(p[8:])
			if n > 0 && 8+n < len(p) {
				name, _ := ReadXLWideString(p[8+n:])
				sheets = append(sheets, XLSBSheet{Name: name, RelID: relID})
			}
		}
		return len(sheets) < 256
	})
	return sheets, date1904
}

// ParseXLSBStyleBook 读取 xl/styles.bin 里的数字格式与单元格样式，供数值按格式显示。
func ParseXLSBStyleBook(data []byte, date1904 bool) *ExcelStyleBook {
	formats := map[int]string{}
	var cellFormats []int
	inCellXFs := false
	readBIFF12Records(data, func(recID uint32, p []byte) bool {
		switch recID {
		case xlsbRecNumFmt:
			if len(p) >= 6 && len(formats) < 4096 {
				if code, _ := ReadXLWideString(p[2:]); code != "" {
					formats[int(binary.LittleEndian.Uint16(p[0:2]))] = code
				}
			}
		case xlsbRecBeginCellXFs:
			inCellXFs = true
		case xlsbRecEndCellXFs:
			inCellXFs = false
		case xlsbRecXF:
			if inCellXFs && len(p) >= 4 && len(cellFormats) < 65536 {
				cellFormats = append(cellFormats, int(binary.LittleEndian.Uint16(p[2:4])))
			}
		}
		return true
	})
	return NewExcelStyleBook(date1904, formats, cellFormats)
}

// XLSBCell 是解读好的一个 XLSB 单元格。
type XLSBCell struct {
	Col     int
	Text    string
	Numeric bool
}

// DecodeXLSBCell 解读一条单元格记录；不是单元格记录、或记录残缺时返回 false。
// 公式单元格取文件里存着的结果，公式本身以二进制保存，不还原。
func DecodeXLSBCell(recID uint32, p []byte, shared []string, styles *ExcelStyleBook) (XLSBCell, bool) {
	if recID < 0x0002 || recID > 0x000B || len(p) < 9 {
		return XLSBCell{}, false
	}
	cell := XLSBCell{Col: int(binary.LittleEndian.Uint32(p[0:4]))}
	styleIdx := int(binary.LittleEndian.Uint32(p[4:8]) & 0x00FFFFFF)
	value := p[8:]
	switch recID {
	case 0x0002: // BrtCellRk
		if len(value) < 4 {
			return XLSBCell{}, false
		}
		cell.Text, cell.Numeric = styles.FormatFloat(styleIdx, DecodeRKNumber(binary.LittleEndian.Uint32(value)))
	case 0x0005, 0x0009: // BrtCellReal / BrtFmlaNum
		if len(value) < 8 {
			return XLSBCell{}, false
		}
		cell.Text, cell.Numeric = styles.FormatFloat(styleIdx, math.Float64frombits(binary.LittleEndian.Uint64(value)))
	case 0x0003, 0x000B: // BrtCellError / BrtFmlaError
		cell.Text = ExcelErrorText(value[0])
	case 0x0004, 0x000A: // BrtCellBool / BrtFmlaBool
		cell.Text = "FALSE"
		if value[0] != 0 {
			cell.Text = "TRUE"
		}
	case 0x0006, 0x0008: // BrtCellSt / BrtFmlaString
		cell.Text, _ = ReadXLWideString(value)
	case 0x0007: // BrtCellIsst
		if len(value) < 4 {
			return XLSBCell{}, false
		}
		idx := binary.LittleEndian.Uint32(value)
		if uint64(idx) >= uint64(len(shared)) {
			return XLSBCell{}, false
		}
		cell.Text = shared[idx]
	}
	return cell, true
}

// ExcelErrorText 把二进制工作簿里的错误码写成 Excel 显示的样子，如 #DIV/0!。
func ExcelErrorText(code byte) string {
	switch code {
	case 0x00:
		return "#NULL!"
	case 0x07:
		return "#DIV/0!"
	case 0x0F:
		return "#VALUE!"
	case 0x17:
		return "#REF!"
	case 0x1D:
		return "#NAME?"
	case 0x24:
		return "#NUM!"
	case 0x2A:
		return "#N/A"
	}
	return fmt.Sprintf("#ERR(%d)", code)
}

// FormatFloat 按单元格样式索引格式化浮点数，返回展示文本与是否保持数值右对齐语义。
func (b *ExcelStyleBook) FormatFloat(styleIdx int, val float64) (string, bool) {
	return b.FormatNumber(styleIdx, strconv.FormatFloat(val, 'f', -1, 64))
}
