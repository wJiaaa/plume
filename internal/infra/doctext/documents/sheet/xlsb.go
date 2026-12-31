// xlsb.go 实现纯 Go BIFF12 二进制工作簿（.xlsb）解析：支持共享串、日期与数字格式、合并单元格、32 表 × 2000×64 与数字右对齐标记。
package sheet

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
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
	listed, date1904 := doctext.ParseXLSBWorkbook(readOptionalEntry(za, "xl/workbook.bin", 4*1024*1024))
	styles := doctext.ParseXLSBStyleBook(readOptionalEntry(za, "xl/styles.bin", 8*1024*1024), date1904)
	sheets := resolveXLSBSheets(za, listed)
	if len(sheets) == 0 {
		return nil, errors.New("未在 XLSB 工作簿中找到有效工作表")
	}

	totalTables := len(sheets)
	truncatedTables := false
	if len(sheets) > ooxml.MaxSheets {
		sheets = sheets[:ooxml.MaxSheets]
		truncatedTables = true
	}

	tables := make([]ooxml.GridTable, 0, len(sheets))
	outBytes := 0
	for _, sh := range sheets {
		if err := ooxml.CheckCtx(ctx); err != nil {
			return nil, err
		}
		data, err := za.ReadEntry(sh.path, 24*1024*1024)
		if err != nil {
			continue
		}
		tbl, used, err := parseXLSBSheet(ctx, sh.name, data, shared, styles, ooxml.MaxOutputBytes-outBytes)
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

func readOptionalEntry(za *ooxml.ZipArchive, name string, limit int64) []byte {
	data, err := za.ReadEntry(name, limit)
	if err != nil {
		return nil // 缺样式或清单时照样读内容，只是少了格式和表名
	}
	return data
}

// resolveXLSBSheets 按工作簿的关系表把表名对到文件；用户调过表的顺序之后，文件序号和标签顺序不同。
// 关系表读不到时退回按文件序号逐个配对。
func resolveXLSBSheets(za *ooxml.ZipArchive, listed []doctext.XLSBSheet) []xlsxSheetRef {
	sheetName := func(name string, idx int) string {
		if name == "" {
			return fmt.Sprintf("Sheet%d", idx+1)
		}
		return name
	}
	rels := ooxml.ParseRels(za, "xl/_rels/workbook.bin.rels")
	var sheets []xlsxSheetRef
	for idx, sh := range listed {
		path := ooxml.ResolveOOXMLTarget("xl", rels[sh.RelID].Target)
		if !strings.HasPrefix(path, "xl/worksheets/") || !za.HasEntry(path) {
			continue // 图表页没有单元格
		}
		sheets = append(sheets, xlsxSheetRef{name: sheetName(sh.Name, idx), path: path})
	}
	if len(sheets) > 0 {
		return sheets
	}
	for idx, file := range ooxml.CollectMatchingEntries(za, "xl/worksheets/sheet", ".bin") {
		name := ""
		if idx < len(listed) {
			name = listed[idx].Name
		}
		sheets = append(sheets, xlsxSheetRef{name: sheetName(name, idx), path: file})
	}
	return sheets
}

type xlsbSheetBuilder struct {
	shared      []string
	styles      *doctext.ExcelStyleBook
	budgetBytes int
	merges      []mergeRange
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
	case 0x00B0: // BrtMergeCell
		if len(p) >= 16 && len(b.merges) < maxMergeRanges {
			at := func(off int) int { return int(binary.LittleEndian.Uint32(p[off : off+4])) }
			if m, ok := newMergeRange(at(8), at(0)+1, at(12), at(4)+1); ok {
				b.merges = append(b.merges, m)
			}
		}
	default:
		if cell, ok := doctext.DecodeXLSBCell(recID, p, b.shared, b.styles); ok {
			return b.setCell(cell.Col, ooxml.Cell{Text: cell.Text, Numeric: cell.Numeric})
		}
	}
	return nil
}

func parseXLSBSheet(
	ctx context.Context,
	name string,
	data []byte,
	shared []string,
	styles *doctext.ExcelStyleBook,
	budgetBytes int,
) (ooxml.GridTable, int, error) {
	b := &xlsbSheetBuilder{shared: shared, styles: styles, budgetBytes: budgetBytes}
	err := readBIFF12Records(ctx, data, b.handleRecord)
	if err != nil && !errors.Is(err, errStopIter) {
		return ooxml.GridTable{}, b.bytesUsed, err
	}
	b.flushRow()
	tbl := ooxml.FinalizeGridTable(name, b.rows, b.rowNums, b.maxColSeen, b.totalRows)
	return tbl, b.bytesUsed, applyMergeRanges(ctx, tbl, b.merges)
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
