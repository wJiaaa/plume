// xlsb.go 实现纯 Go Excel 二进制工作簿（XLSB / BIFF12）共享串、工作表名与单元格值 CSV 抽取。
package doctext

import (
	"archive/zip"
	"encoding/binary"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
)

func extractXLSB(raw []byte) (*Result, error) {
	zr, byName, err := openZipBytes(raw)
	if err != nil {
		return nil, err
	}
	budget := newZipBudget()
	shared := parseXLSBSharedStrings(byName["xl/sharedStrings.bin"], budget)
	sheetNames := parseXLSBWorkbookSheetNames(byName["xl/workbook.bin"], budget)
	var sheetFiles []string
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, "xl/worksheets/sheet") && strings.HasSuffix(f.Name, ".bin") {
			sheetFiles = append(sheetFiles, f.Name)
		}
	}
	sortNaturalNames(sheetFiles)
	var sections []string
	totalChars := 0
	for idx, sf := range sheetFiles {
		if totalChars >= MaxChars+4096 {
			break
		}
		data, err := budget.readEntry(byName[sf], 16*1024*1024)
		if err != nil {
			continue
		}
		name := fmt.Sprintf("Sheet%d", idx+1)
		if idx < len(sheetNames) && sheetNames[idx] != "" {
			name = sheetNames[idx]
		}
		if csvBody := parseXLSBSheetCSV(data, shared); csvBody != "" {
			sec := fmt.Sprintf("## %s\n%s", name, csvBody)
			sections = append(sections, sec)
			totalChars += len([]rune(sec))
		}
	}
	return finalizeResult(strings.Join(sections, "\n\n"), len(sheetFiles)), nil
}

func readBIFF12Records(data []byte, fn func(recID uint32, payload []byte) bool) {
	for i := 0; i < len(data); {
		recID, n1 := readBIFF12VarInt(data[i:], 2)
		if n1 == 0 {
			return
		}
		i += n1
		recLen, n2 := readBIFF12VarInt(data[i:], 4)
		if n2 == 0 || i+n2+int(recLen) > len(data) {
			return
		}
		i += n2
		if !fn(recID, data[i:i+int(recLen)]) {
			return
		}
		i += int(recLen)
	}
}

func readBIFF12VarInt(b []byte, maxBytes int) (uint32, int) {
	var val uint32
	for i := 0; i < maxBytes && i < len(b); i++ {
		val |= uint32(b[i]&0x7F) << (7 * i)
		if b[i]&0x80 == 0 {
			return val, i + 1
		}
	}
	return 0, 0
}

func readXLWideString(b []byte) (string, int) {
	if len(b) < 4 {
		return "", 0
	}
	cch := uint64(binary.LittleEndian.Uint32(b[:4]))
	avail := uint64(len(b) - 4)
	if cch > avail/2 {
		return "", 0
	}
	byteLen := int(cch * 2)
	u16 := make([]uint16, int(cch))
	for i := 0; i < len(u16); i++ {
		u16[i] = binary.LittleEndian.Uint16(b[4+2*i : 6+2*i])
	}
	return string(utf16.Decode(u16)), 4 + byteLen
}

func parseXLSBSharedStrings(f *zip.File, budget *zipBudget) []string {
	if f == nil {
		return nil
	}
	data, err := budget.readEntry(f, 16*1024*1024)
	if err != nil {
		return nil
	}
	var out []string
	readBIFF12Records(data, func(recID uint32, payload []byte) bool {
		if recID == 0x0013 && len(payload) >= 5 {
			s, _ := readXLWideString(payload[1:])
			out = append(out, s)
		}
		return len(out) < 200_000
	})
	return out
}

func parseXLSBWorkbookSheetNames(f *zip.File, budget *zipBudget) []string {
	if f == nil {
		return nil
	}
	data, err := budget.readEntry(f, 4*1024*1024)
	if err != nil {
		return nil
	}
	var names []string
	readBIFF12Records(data, func(recID uint32, payload []byte) bool {
		if recID == 0x009C && len(payload) > 12 {
			_, n1 := readXLWideString(payload[8:])
			if n1 > 0 && 8+n1 < len(payload) {
				name, _ := readXLWideString(payload[8+n1:])
				names = append(names, name)
			}
		}
		return len(names) < 256
	})
	return names
}

func parseXLSBSheetCSV(data []byte, shared []string) string {
	var sc sheetCollector
	var curCells []sparseCell
	flushRow := func() bool {
		ok := sc.AddRow(curCells)
		curCells = curCells[:0]
		return ok
	}
	setCell := func(col int, val string) {
		if col < 0 || col > 16384 || val == "" || len(curCells) >= 2048 {
			return
		}
		curCells = append(curCells, sparseCell{col: col, val: val})
	}
	readBIFF12Records(data, func(recID uint32, p []byte) bool {
		switch recID {
		case 0x0000:
			if !flushRow() {
				return false
			}
		case 0x0007:
			if len(p) >= 12 {
				col := int(binary.LittleEndian.Uint32(p[0:4]))
				isst := int(binary.LittleEndian.Uint32(p[8:12]))
				if isst >= 0 && isst < len(shared) {
					setCell(col, shared[isst])
				}
			}
		case 0x0006, 0x0008:
			if len(p) >= 12 {
				col := int(binary.LittleEndian.Uint32(p[0:4]))
				s, _ := readXLWideString(p[8:])
				setCell(col, s)
			}
		case 0x0005, 0x0009:
			if len(p) >= 16 {
				col := int(binary.LittleEndian.Uint32(p[0:4]))
				val := math.Float64frombits(binary.LittleEndian.Uint64(p[8:16]))
				setCell(col, strconv.FormatFloat(val, 'f', -1, 64))
			}
		case 0x0002:
			if len(p) >= 12 {
				col := int(binary.LittleEndian.Uint32(p[0:4]))
				rk := binary.LittleEndian.Uint32(p[8:12])
				setCell(col, strconv.FormatFloat(decodeRKNumber(rk), 'f', -1, 64))
			}
		case 0x0004:
			if len(p) >= 9 {
				col := int(binary.LittleEndian.Uint32(p[0:4]))
				if p[8] != 0 {
					setCell(col, "TRUE")
				} else {
					setCell(col, "FALSE")
				}
			}
		}
		return !sc.stopped
	})
	flushRow()
	return sc.CSV()
}

func decodeRKNumber(rk uint32) float64 {
	var val float64
	if rk&0x02 != 0 {
		val = float64(int32(rk) >> 2)
	} else {
		bits := uint64(rk&0xFFFFFFFC) << 32
		val = math.Float64frombits(bits)
	}
	if rk&0x01 != 0 {
		val /= 100.0
	}
	return val
}
