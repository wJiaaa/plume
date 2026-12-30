// xlsb.go 实现纯 Go BIFF12 二进制工作簿（.xlsb）解析：支持共享串、RK/浮点/布尔/文本、32 表 × 2000×64 与数字右对齐标记。
package sheet

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"

	"plume/internal/infra/doctext"
	"plume/internal/infra/doctext/documents/ooxml"
)

var errStopIter = errors.New("stop")

// ParseXLSB 解析 BIFF12 二进制工作簿（.xlsb）为只读虚拟化网格预览。
func ParseXLSB(ctx context.Context, raw []byte) (*ooxml.Preview, error) {
	za, err := ooxml.OpenZipSafe(ctx, raw)
	if err != nil {
		return nil, err
	}
	if err := ooxml.CheckCtx(ctx); err != nil {
		return nil, err
	}
	shared := parseXLSBSharedStrings(ctx, za)
	sheetNames := parseXLSBSheetNames(za)

	sheetFiles := ooxml.CollectMatchingEntries(za, "xl/worksheets/sheet", ".bin")
	if len(sheetFiles) == 0 {
		return nil, errors.New("未在 XLSB 工作簿中找到有效工作表")
	}

	totalTables := len(sheetFiles)
	truncatedTables := false
	if len(sheetFiles) > ooxml.MaxSheets {
		sheetFiles = sheetFiles[:ooxml.MaxSheets]
		truncatedTables = true
	}

	tables := make([]ooxml.GridTable, 0, len(sheetFiles))
	outBytes := 0
	for idx, sf := range sheetFiles {
		if err := ooxml.CheckCtx(ctx); err != nil {
			return nil, err
		}
		data, err := za.ReadEntry(sf, 24*1024*1024)
		if err != nil {
			continue
		}
		name := fmt.Sprintf("Sheet%d", idx+1)
		if idx < len(sheetNames) && sheetNames[idx] != "" {
			name = sheetNames[idx]
		}
		tbl, used, err := parseXLSBSheet(ctx, name, data, shared, ooxml.MaxOutputBytes-outBytes)
		if err != nil {
			return nil, err
		}
		outBytes += used
		if outBytes > ooxml.MaxOutputBytes {
			return nil, ooxml.ErrOutputTooLarge
		}
		tables = append(tables, tbl)
	}
	if len(tables) == 0 {
		return nil, errors.New("未能读取任何 XLSB 工作表内容")
	}
	return &ooxml.Preview{
		Kind:            ooxml.KindGrid,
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
			if err := ooxml.CheckCtx(ctx); err != nil {
				return err
			}
		}
		recID, n1 := doctext.ReadBIFF12VarInt(data[i:], 2)
		if n1 == 0 {
			return nil
		}
		i += n1
		recLen, n2 := doctext.ReadBIFF12VarInt(data[i:], 4)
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

func parseXLSBSharedStrings(ctx context.Context, za *ooxml.ZipArchive) []string {
	data, err := za.ReadEntry("xl/sharedStrings.bin", 16*1024*1024)
	if err != nil {
		return nil
	}
	var out []string
	_ = readBIFF12Records(ctx, data, func(recID uint32, payload []byte) error {
		if recID == 0x0013 && len(payload) >= 5 {
			s, _ := doctext.ReadXLWideString(payload[1:])
			out = append(out, s)
			if len(out) >= 300_000 {
				return errStopIter
			}
		}
		return nil
	})
	return out
}

func parseXLSBSheetNames(za *ooxml.ZipArchive) []string {
	data, err := za.ReadEntry("xl/workbook.bin", 4*1024*1024)
	if err != nil {
		return nil
	}
	var names []string
	_ = readBIFF12Records(context.Background(), data, func(recID uint32, payload []byte) error {
		if recID == 0x009C && len(payload) > 12 {
			_, n1 := doctext.ReadXLWideString(payload[8:])
			if n1 > 0 && 8+n1 < len(payload) {
				name, _ := doctext.ReadXLWideString(payload[8+n1:])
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

type xlsbSheetBuilder struct {
	shared      []string
	budgetBytes int
	rows        [][]ooxml.Cell
	rowNums     []int
	curRow      []ooxml.Cell
	hasCurRow   bool
	curRowNum   int
	maxColSeen  int
	totalRows   int
	bytesUsed   int
}

func (b *xlsbSheetBuilder) flushRow() {
	if !b.hasCurRow {
		return
	}
	b.totalRows++
	if len(b.rows) < ooxml.MaxRows {
		b.rows = append(b.rows, b.curRow)
		b.rowNums = append(b.rowNums, b.curRowNum)
	}
	b.curRow = nil
	b.hasCurRow = false
}

func (b *xlsbSheetBuilder) setCell(col int, cell ooxml.Cell) error {
	if col < 0 || col > 16384 {
		return nil
	}
	if col+1 > b.maxColSeen {
		b.maxColSeen = col + 1
	}
	if len(b.rows) >= ooxml.MaxRows || col >= ooxml.MaxCols || cell.Text == "" {
		return nil
	}
	if col >= len(b.curRow) {
		next := make([]ooxml.Cell, col+1)
		copy(next, b.curRow)
		b.curRow = next
	}
	b.curRow[col] = cell
	b.bytesUsed += len(cell.Text) + 4
	if b.bytesUsed > b.budgetBytes {
		return ooxml.ErrOutputTooLarge
	}
	return nil
}

func (b *xlsbSheetBuilder) handleRecord(recID uint32, p []byte) error {
	switch recID {
	case 0x0000: // BrtRowHdr
		b.flushRow()
		b.hasCurRow = true
		if len(p) >= 4 {
			b.curRowNum = int(binary.LittleEndian.Uint32(p[0:4])) + 1
		} else {
			b.curRowNum = b.totalRows + 1
		}
	case 0x0007: // BrtCellIsst
		if len(p) >= 12 {
			col := int(binary.LittleEndian.Uint32(p[0:4]))
			isst := int(binary.LittleEndian.Uint32(p[8:12]))
			if isst >= 0 && isst < len(b.shared) {
				return b.setCell(col, ooxml.Cell{Text: b.shared[isst]})
			}
		}
	case 0x0006, 0x0008: // BrtCellSt / BrtFmlaString
		if len(p) >= 12 {
			col := int(binary.LittleEndian.Uint32(p[0:4]))
			s, _ := doctext.ReadXLWideString(p[8:])
			return b.setCell(col, ooxml.Cell{Text: s})
		}
	case 0x0005, 0x0009: // BrtCellReal / BrtFmlaNum
		if len(p) >= 16 {
			col := int(binary.LittleEndian.Uint32(p[0:4]))
			val := math.Float64frombits(binary.LittleEndian.Uint64(p[8:16]))
			return b.setCell(col, ooxml.Cell{Text: ooxml.FormatFloatClean(val), Numeric: true})
		}
	case 0x0002: // BrtCellRk
		if len(p) >= 12 {
			col := int(binary.LittleEndian.Uint32(p[0:4]))
			rk := binary.LittleEndian.Uint32(p[8:12])
			return b.setCell(col, ooxml.Cell{Text: ooxml.FormatFloatClean(doctext.DecodeRKNumber(rk)), Numeric: true})
		}
	case 0x0004: // BrtCellBool
		if len(p) >= 9 {
			col := int(binary.LittleEndian.Uint32(p[0:4]))
			txt := "FALSE"
			if p[8] != 0 {
				txt = "TRUE"
			}
			return b.setCell(col, ooxml.Cell{Text: txt})
		}
	}
	return nil
}

func parseXLSBSheet(ctx context.Context, name string, data []byte, shared []string, budgetBytes int) (ooxml.GridTable, int, error) {
	b := &xlsbSheetBuilder{shared: shared, budgetBytes: budgetBytes}
	err := readBIFF12Records(ctx, data, b.handleRecord)
	if err != nil && !errors.Is(err, errStopIter) {
		return ooxml.GridTable{}, b.bytesUsed, err
	}
	b.flushRow()
	return ooxml.FinalizeGridTable(name, b.rows, b.rowNums, b.maxColSeen, b.totalRows), b.bytesUsed, nil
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
