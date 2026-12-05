// xlsb.go 实现纯 Go BIFF12 二进制工作簿（.xlsb）解析：支持共享串、RK/浮点/布尔/文本、32 表 × 2000×64 与数字右对齐标记。
package documents

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode/utf16"
)

func parseXLSB(ctx context.Context, raw []byte) (*Preview, error) {
	za, err := openZipSafe(ctx, raw)
	if err != nil {
		return nil, err
	}
	if err := checkCtx(ctx); err != nil {
		return nil, err
	}
	shared := parseXLSBSharedStrings(ctx, za)
	sheetNames := parseXLSBSheetNames(za)

	var sheetFiles []string
	for name := range za.byName {
		if strings.HasPrefix(name, "xl/worksheets/sheet") && strings.HasSuffix(name, ".bin") {
			sheetFiles = append(sheetFiles, name)
		}
	}
	sortNatural(sheetFiles)
	if len(sheetFiles) == 0 {
		return nil, errors.New("未在 XLSB 工作簿中找到有效工作表")
	}

	totalTables := len(sheetFiles)
	truncatedTables := false
	if len(sheetFiles) > MaxSheets {
		sheetFiles = sheetFiles[:MaxSheets]
		truncatedTables = true
	}

	tables := make([]GridTable, 0, len(sheetFiles))
	outBytes := 0
	for idx, sf := range sheetFiles {
		if err := checkCtx(ctx); err != nil {
			return nil, err
		}
		data, err := za.readEntry(sf, 24*1024*1024)
		if err != nil {
			continue
		}
		name := fmt.Sprintf("Sheet%d", idx+1)
		if idx < len(sheetNames) && sheetNames[idx] != "" {
			name = sheetNames[idx]
		}
		tbl, used, err := parseXLSBSheet(ctx, name, data, shared, MaxOutputBytes-outBytes)
		if err != nil {
			return nil, err
		}
		outBytes += used
		if outBytes > MaxOutputBytes {
			return nil, ErrOutputTooLarge
		}
		tables = append(tables, tbl)
	}
	if len(tables) == 0 {
		return nil, errors.New("未能读取任何 XLSB 工作表内容")
	}
	return &Preview{
		Kind:            KindGrid,
		Tables:          tables,
		TotalTables:     totalTables,
		TruncatedTables: truncatedTables,
	}, nil
}

func readBIFF12Records(ctx context.Context, data []byte, fn func(recID uint32, payload []byte) error) error {
	count := 0
	for i := 0; i < len(data); {
		count++
		if count&4095 == 0 {
			if err := checkCtx(ctx); err != nil {
				return err
			}
		}
		recID, n1 := readBIFF12VarInt(data[i:], 2)
		if n1 == 0 {
			return nil
		}
		i += n1
		recLen, n2 := readBIFF12VarInt(data[i:], 4)
		if n2 == 0 || i+n2+int(recLen) > len(data) {
			return nil
		}
		i += n2
		if err := fn(recID, data[i:i+int(recLen)]); err != nil {
			return err
		}
		i += int(recLen)
	}
	return nil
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
	for i := range u16 {
		u16[i] = binary.LittleEndian.Uint16(b[4+2*i : 6+2*i])
	}
	return string(utf16.Decode(u16)), 4 + byteLen
}

func parseXLSBSharedStrings(ctx context.Context, za *zipArchive) []string {
	data, err := za.readEntry("xl/sharedStrings.bin", 16*1024*1024)
	if err != nil {
		return nil
	}
	var out []string
	_ = readBIFF12Records(ctx, data, func(recID uint32, payload []byte) error {
		if recID == 0x0013 && len(payload) >= 5 {
			s, _ := readXLWideString(payload[1:])
			out = append(out, s)
			if len(out) >= 300_000 {
				return errStopIter
			}
		}
		return nil
	})
	return out
}

func parseXLSBSheetNames(za *zipArchive) []string {
	data, err := za.readEntry("xl/workbook.bin", 4*1024*1024)
	if err != nil {
		return nil
	}
	var names []string
	_ = readBIFF12Records(context.Background(), data, func(recID uint32, payload []byte) error {
		if recID == 0x009C && len(payload) > 12 {
			_, n1 := readXLWideString(payload[8:])
			if n1 > 0 && 8+n1 < len(payload) {
				name, _ := readXLWideString(payload[8+n1:])
				names = append(names, name)
				if len(names) >= 256 {
					return errStopIter
				}
			}
		}
		return nil
	})
	return names
}

var errStopIter = errors.New("stop")

func parseXLSBSheet(ctx context.Context, name string, data []byte, shared []string, budgetBytes int) (GridTable, int, error) {
	var (
		rows       [][]Cell
		rowNums    []int
		curRow     []Cell
		hasCurRow  bool
		curRowNum  int
		maxColSeen int
		totalRows  int
		bytesUsed  int
	)
	flushRow := func() {
		if !hasCurRow {
			return
		}
		totalRows++
		if len(rows) < MaxRows {
			rows = append(rows, curRow)
			rowNums = append(rowNums, curRowNum)
		}
		curRow = nil
		hasCurRow = false
	}
	setCell := func(col int, cell Cell) error {
		if col < 0 || col > 16384 {
			return nil
		}
		if col+1 > maxColSeen {
			maxColSeen = col + 1
		}
		if len(rows) >= MaxRows || col >= MaxCols || cell.Text == "" {
			return nil
		}
		if col >= len(curRow) {
			next := make([]Cell, col+1)
			copy(next, curRow)
			curRow = next
		}
		curRow[col] = cell
		bytesUsed += len(cell.Text) + 4
		if bytesUsed > budgetBytes {
			return ErrOutputTooLarge
		}
		return nil
	}

	err := readBIFF12Records(ctx, data, func(recID uint32, p []byte) error {
		switch recID {
		case 0x0000: // BrtRowHdr
			flushRow()
			hasCurRow = true
			if len(p) >= 4 {
				curRowNum = int(binary.LittleEndian.Uint32(p[0:4])) + 1
			} else {
				curRowNum = totalRows + 1
			}
		case 0x0007: // BrtCellIsst
			if len(p) >= 12 {
				col := int(binary.LittleEndian.Uint32(p[0:4]))
				isst := int(binary.LittleEndian.Uint32(p[8:12]))
				if isst >= 0 && isst < len(shared) {
					return setCell(col, Cell{Text: shared[isst]})
				}
			}
		case 0x0006, 0x0008: // BrtCellSt / BrtFmlaString
			if len(p) >= 12 {
				col := int(binary.LittleEndian.Uint32(p[0:4]))
				s, _ := readXLWideString(p[8:])
				return setCell(col, Cell{Text: s})
			}
		case 0x0005, 0x0009: // BrtCellReal / BrtFmlaNum
			if len(p) >= 16 {
				col := int(binary.LittleEndian.Uint32(p[0:4]))
				val := math.Float64frombits(binary.LittleEndian.Uint64(p[8:16]))
				return setCell(col, Cell{Text: formatFloatClean(val), Numeric: true})
			}
		case 0x0002: // BrtCellRk
			if len(p) >= 12 {
				col := int(binary.LittleEndian.Uint32(p[0:4]))
				rk := binary.LittleEndian.Uint32(p[8:12])
				return setCell(col, Cell{Text: formatFloatClean(decodeRK(rk)), Numeric: true})
			}
		case 0x0004: // BrtCellBool
			if len(p) >= 9 {
				col := int(binary.LittleEndian.Uint32(p[0:4]))
				txt := "FALSE"
				if p[8] != 0 {
					txt = "TRUE"
				}
				return setCell(col, Cell{Text: txt})
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, errStopIter) {
		return GridTable{}, bytesUsed, err
	}
	flushRow()
	return finalizeGridTable(name, rows, rowNums, maxColSeen, totalRows), bytesUsed, nil
}

func decodeRK(rk uint32) float64 {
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

type sstCursor struct {
	chunks [][]byte
	ci     int
	off    int
}

func (c *sstCursor) nextChunk() bool {
	for c.ci < len(c.chunks) && c.off >= len(c.chunks[c.ci]) {
		c.ci++
		c.off = 0
	}
	return c.ci < len(c.chunks)
}

func (c *sstCursor) readByte() (byte, bool) {
	if !c.nextChunk() {
		return 0, false
	}
	b := c.chunks[c.ci][c.off]
	c.off++
	return b, true
}

func (c *sstCursor) readUint16() (uint16, bool) {
	b0, ok0 := c.readByte()
	b1, ok1 := c.readByte()
	return uint16(b0) | uint16(b1)<<8, ok0 && ok1
}

func (c *sstCursor) readUint32() (uint32, bool) {
	lo, ok0 := c.readUint16()
	hi, ok1 := c.readUint16()
	return uint32(lo) | uint32(hi)<<16, ok0 && ok1
}

func (c *sstCursor) skip(n int) bool {
	for n > 0 {
		if !c.nextChunk() {
			return false
		}
		step := min(n, len(c.chunks[c.ci])-c.off)
		c.off += step
		n -= step
	}
	return true
}

func (c *sstCursor) readChars(n int, highByte bool) (string, bool) {
	var sb strings.Builder
	sb.Grow(n)
	for rem := n; rem > 0; {
		if c.ci < len(c.chunks) && c.off >= len(c.chunks[c.ci]) {
			c.ci++
			c.off = 0
			if c.ci >= len(c.chunks) || len(c.chunks[c.ci]) == 0 {
				return sb.String(), false
			}
			highByte = c.chunks[c.ci][0]&0x01 != 0
			c.off = 1
		}
		if c.ci >= len(c.chunks) {
			return sb.String(), false
		}
		avail := len(c.chunks[c.ci]) - c.off
		if highByte {
			chars := min(rem, avail/2)
			if chars == 0 {
				return sb.String(), false
			}
			sb.WriteString(decodeUTF16LE(c.chunks[c.ci][c.off : c.off+chars*2]))
			c.off += chars * 2
			rem -= chars
		} else {
			chars := min(rem, avail)
			sb.WriteString(decodeLatin1(c.chunks[c.ci][c.off : c.off+chars]))
			c.off += chars
			rem -= chars
		}
	}
	return sb.String(), true
}
