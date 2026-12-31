// xls_biff8.go 实现纯 Go 旧版 Excel（.xls / BIFF8）精简只读工作簿解析，不支持的加密或旧版变体返回清晰错误。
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

const (
	biffRecBOF        uint16 = 0x0809
	biffRecEOF        uint16 = 0x000A
	biffRecFilePass   uint16 = 0x002F
	biffRecBoundSheet uint16 = 0x0085
	biffRecSST        uint16 = 0x00FC
	biffRecContinue   uint16 = 0x003C
	biffRecLabelSST   uint16 = 0x00FD
	biffRecLabel      uint16 = 0x0204
	biffRecNumber     uint16 = 0x0203
	biffRecRK         uint16 = 0x027E
	biffRecMulRK      uint16 = 0x00BD
	biffRecBoolErr    uint16 = 0x0205
	biffRecFormula    uint16 = 0x0006
	biffRecString     uint16 = 0x0207
	biffRecDateMode   uint16 = 0x0022
	biffRecFormat     uint16 = 0x041E
	biffRecXF         uint16 = 0x00E0
	biffRecMergeCells uint16 = 0x00E5
)

type biffBoundSheet struct {
	offset uint32
	name   string
	kind   byte
}

// biffGlobals 是工作簿级的共享内容：表清单、共享字符串，以及决定数值怎么显示的格式。
type biffGlobals struct {
	sheets      []biffBoundSheet
	sst         []string
	date1904    bool
	formats     map[int]string
	cellFormats []int
}

func (g *biffGlobals) styles() *doctext.ExcelStyleBook {
	return doctext.NewExcelStyleBook(g.date1904, g.formats, g.cellFormats)
}

func (g *biffGlobals) addStyleRecord(recID uint16, p []byte) {
	switch recID {
	case biffRecDateMode:
		g.date1904 = len(p) >= 2 && p[0] == 1
	case biffRecFormat:
		if len(p) >= 5 && len(g.formats) < 4096 {
			g.formats[int(binary.LittleEndian.Uint16(p[0:2]))] = readBIFF8String(p[2:], 2)
		}
	case biffRecXF:
		if len(p) >= 4 && len(g.cellFormats) < 65536 {
			g.cellFormats = append(g.cellFormats, int(binary.LittleEndian.Uint16(p[2:4])))
		}
	}
}

// ParseXLS 解析旧版 Excel 97-2003（.xls / BIFF8）工作簿为只读虚拟化网格预览。
func ParseXLS(ctx context.Context, raw []byte) (*ooxml.Preview, error) {
	if err := ooxml.CheckCtx(ctx); err != nil {
		return nil, err
	}
	cf, err := openCFBF(ctx, raw)
	if err != nil {
		return nil, err
	}
	stream, streamName, err := cf.readStreamByName("Workbook", "Book")
	if err != nil {
		return nil, err
	}
	if strings.EqualFold(streamName, "Book") {
		return nil, errors.New("暂不支持 Excel 95 (BIFF5) 旧版格式，请使用默认应用打开或另存为 .xlsx")
	}
	if len(stream) < 8 {
		return nil, errors.New("Excel (.xls) 工作簿流不完整")
	}

	globals, err := parseBIFF8Globals(ctx, stream)
	if err != nil {
		return nil, err
	}
	sheets, styles := globals.sheets, globals.styles()
	if len(sheets) == 0 {
		return nil, errors.New("未在 .xls 工作簿中找到有效工作表")
	}

	totalTables := len(sheets)
	truncatedTables := false
	if len(sheets) > ooxml.MaxSheets {
		sheets = sheets[:ooxml.MaxSheets]
		truncatedTables = true
	}

	tables := make([]ooxml.GridTable, 0, len(sheets))
	seenOffsets := make(map[uint32]bool, len(sheets))
	outBytes := 0
	for _, sh := range sheets {
		if err := ooxml.CheckCtx(ctx); err != nil {
			return nil, err
		}
		if int(sh.offset) >= len(stream) || seenOffsets[sh.offset] {
			continue
		}
		seenOffsets[sh.offset] = true
		tbl, used, err := parseBIFF8Sheet(ctx, sh.name, stream[sh.offset:], globals.sst, styles, ooxml.MaxOutputBytes-outBytes)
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
		return nil, errors.New("未能读取任何 .xls 工作表内容")
	}
	return &ooxml.Preview{
		Kind:            ooxml.KindGrid,
		Tables:          tables,
		TotalTables:     totalTables,
		TruncatedTables: truncatedTables,
	}, nil
}

func parseBIFF8Globals(ctx context.Context, stream []byte) (*biffGlobals, error) {
	g := &biffGlobals{formats: map[int]string{}}
	pos, sawBOF := 0, false
	for pos+4 <= len(stream) {
		if err := ooxml.CheckCtx(ctx); err != nil {
			return nil, err
		}
		recID := binary.LittleEndian.Uint16(stream[pos : pos+2])
		recLen := int(binary.LittleEndian.Uint16(stream[pos+2 : pos+4]))
		pos += 4
		if pos+recLen > len(stream) {
			break
		}
		payload := stream[pos : pos+recLen]
		pos += recLen

		switch recID {
		case biffRecBOF:
			if !sawBOF {
				sawBOF = true
				if len(payload) >= 2 && binary.LittleEndian.Uint16(payload[0:2]) != 0x0600 {
					return nil, errors.New("仅支持 Excel 97-2003 (BIFF8) 格式，不支持该旧版变体")
				}
			}
		case biffRecFilePass:
			return nil, errors.New("该 .xls 文件受密码保护，不支持直接预览")
		case biffRecBoundSheet:
			if sh, ok := parseBIFF8BoundSheet(payload, len(g.sheets)+1); ok {
				g.sheets = append(g.sheets, sh)
			}
		case biffRecSST:
			var sstErr error
			g.sst, pos, sstErr = readBIFF8SSTBlock(ctx, stream, payload, pos)
			if sstErr != nil {
				return nil, sstErr
			}
		case biffRecDateMode, biffRecFormat, biffRecXF:
			g.addStyleRecord(recID, payload)
		case biffRecEOF:
			return g, nil
		}
	}
	return g, nil
}

func parseBIFF8BoundSheet(payload []byte, fallbackIdx int) (biffBoundSheet, bool) {
	if len(payload) < 8 || payload[5] != 0x00 {
		return biffBoundSheet{}, false
	}
	name := readBIFF8String(payload[6:], 1)
	if name == "" {
		name = fmt.Sprintf("Sheet%d", fallbackIdx)
	}
	return biffBoundSheet{
		offset: binary.LittleEndian.Uint32(payload[0:4]),
		name:   name,
		kind:   payload[5],
	}, true
}

func readBIFF8SSTBlock(ctx context.Context, stream, payload []byte, pos int) ([]string, int, error) {
	chunks := [][]byte{payload}
	for pos+4 <= len(stream) && binary.LittleEndian.Uint16(stream[pos:pos+2]) == biffRecContinue {
		cLen := int(binary.LittleEndian.Uint16(stream[pos+2 : pos+4]))
		pos += 4
		if pos+cLen > len(stream) {
			break
		}
		chunks = append(chunks, stream[pos:pos+cLen])
		pos += cLen
	}
	sst, err := parseBIFF8SST(ctx, chunks)
	return sst, pos, err
}

func parseBIFF8SST(ctx context.Context, chunks [][]byte) ([]string, error) {
	cur := &sstCursor{chunks: chunks}
	if _, ok := cur.readUint32(); !ok {
		return nil, nil
	}
	unique, ok := cur.readUint32()
	if !ok {
		return nil, nil
	}
	if unique > 300_000 {
		unique = 300_000
	}
	out := make([]string, 0, min(unique, 4096))
	for i := uint32(0); i < unique; i++ {
		if i&1023 == 0 {
			if err := ooxml.CheckCtx(ctx); err != nil {
				return nil, err
			}
		}
		s, ok := readNextBIFF8SSTItem(cur)
		if !ok {
			break
		}
		out = append(out, s)
	}
	return out, nil
}

func readNextBIFF8SSTItem(cur *sstCursor) (string, bool) {
	cch, ok := cur.readUint16()
	if !ok {
		return "", false
	}
	flags, ok := cur.readByte()
	if !ok {
		return "", false
	}
	var rtRuns uint16
	var extBytes uint32
	if flags&0x08 != 0 {
		if rtRuns, ok = cur.readUint16(); !ok {
			return "", false
		}
	}
	if flags&0x04 != 0 {
		if extBytes, ok = cur.readUint32(); !ok {
			return "", false
		}
	}
	s, ok := cur.readChars(int(cch), flags&0x01 != 0)
	if !ok {
		return "", false
	}
	if (rtRuns > 0 && !cur.skip(int(rtRuns)*4)) || (extBytes > 0 && !cur.skip(int(extBytes))) {
		return "", false
	}
	return s, true
}

type biff8SheetBuilder struct {
	sst         []string
	styles      *doctext.ExcelStyleBook
	merges      []mergeRange
	budgetBytes int
	rowMap      map[int][]ooxml.Cell
	maxRowIdx   int
	maxColSeen  int
	bytesUsed   int
	pendingRow  int
	pendingCol  int
	started     bool
}

func (b *biff8SheetBuilder) setCell(row, col int, cell ooxml.Cell) error {
	if row < 0 || col < 0 || col > 16384 {
		return nil
	}
	if row > b.maxRowIdx {
		b.maxRowIdx = row
	}
	if col+1 > b.maxColSeen {
		b.maxColSeen = col + 1
	}
	if row >= ooxml.MaxRows || col >= ooxml.MaxCols || cell.Text == "" {
		return nil
	}
	r := b.rowMap[row]
	if col >= len(r) {
		next := make([]ooxml.Cell, col+1)
		copy(next, r)
		r = next
	}
	r[col] = cell
	b.rowMap[row] = r
	b.bytesUsed += len(cell.Text) + 4
	if b.bytesUsed > b.budgetBytes {
		return ooxml.ErrOutputTooLarge
	}
	return nil
}

// setNumber 按单元格的格式显示数值，日期显示成日期而不是天数。
func (b *biff8SheetBuilder) setNumber(row, col, styleIdx int, val float64) error {
	text, numeric := b.styles.FormatFloat(styleIdx, val)
	return b.setCell(row, col, ooxml.Cell{Text: text, Numeric: numeric})
}

func (b *biff8SheetBuilder) handleRecord(recID uint16, p []byte) (done bool, err error) {
	switch recID {
	case biffRecBOF:
		b.started = true
	case biffRecEOF:
		return b.started, nil
	case biffRecLabelSST:
		if len(p) >= 10 {
			r, c := int(binary.LittleEndian.Uint16(p[0:2])), int(binary.LittleEndian.Uint16(p[2:4]))
			idx := int(binary.LittleEndian.Uint32(p[6:10]))
			if idx >= 0 && idx < len(b.sst) {
				return false, b.setCell(r, c, ooxml.Cell{Text: b.sst[idx]})
			}
		}
	case biffRecLabel:
		if len(p) >= 9 {
			r, c := int(binary.LittleEndian.Uint16(p[0:2])), int(binary.LittleEndian.Uint16(p[2:4]))
			return false, b.setCell(r, c, ooxml.Cell{Text: readBIFF8String(p[6:], 2)})
		}
	case biffRecNumber:
		if len(p) >= 14 {
			r, c := int(binary.LittleEndian.Uint16(p[0:2])), int(binary.LittleEndian.Uint16(p[2:4]))
			v := math.Float64frombits(binary.LittleEndian.Uint64(p[6:14]))
			return false, b.setNumber(r, c, int(binary.LittleEndian.Uint16(p[4:6])), v)
		}
	case biffRecRK:
		if len(p) >= 10 {
			r, c := int(binary.LittleEndian.Uint16(p[0:2])), int(binary.LittleEndian.Uint16(p[2:4]))
			v := doctext.DecodeRKNumber(binary.LittleEndian.Uint32(p[6:10]))
			return false, b.setNumber(r, c, int(binary.LittleEndian.Uint16(p[4:6])), v)
		}
	case biffRecMulRK:
		return false, b.handleMulRK(p)
	case biffRecBoolErr:
		return false, b.handleBoolErr(p)
	case biffRecFormula:
		return false, b.handleFormula(p)
	case biffRecString:
		return false, b.handleFormulaString(p)
	case biffRecMergeCells:
		b.handleMergeCells(p)
	}
	return false, nil
}

func (b *biff8SheetBuilder) handleMulRK(p []byte) error {
	if len(p) < 12 {
		return nil
	}
	r := int(binary.LittleEndian.Uint16(p[0:2]))
	firstCol := int(binary.LittleEndian.Uint16(p[2:4]))
	lastCol := int(binary.LittleEndian.Uint16(p[len(p)-2:]))
	for c, off := firstCol, 4; c <= lastCol && off+6 <= len(p)-2; c, off = c+1, off+6 {
		v := doctext.DecodeRKNumber(binary.LittleEndian.Uint32(p[off+2 : off+6]))
		if err := b.setNumber(r, c, int(binary.LittleEndian.Uint16(p[off:off+2])), v); err != nil {
			return err
		}
	}
	return nil
}

func (b *biff8SheetBuilder) handleMergeCells(p []byte) {
	for off := 2; off+8 <= len(p) && len(b.merges) < maxMergeRanges; off += 8 {
		at := func(i int) int { return int(binary.LittleEndian.Uint16(p[off+2*i:])) }
		if m, ok := newMergeRange(at(2), at(0)+1, at(3), at(1)+1); ok {
			b.merges = append(b.merges, m)
		}
	}
}

func (b *biff8SheetBuilder) handleBoolErr(p []byte) error {
	if len(p) < 8 {
		return nil
	}
	r, c := int(binary.LittleEndian.Uint16(p[0:2])), int(binary.LittleEndian.Uint16(p[2:4]))
	txt := "FALSE"
	if p[7] != 0 {
		txt = doctext.ExcelErrorText(p[6])
	} else if p[6] != 0 {
		txt = "TRUE"
	}
	return b.setCell(r, c, ooxml.Cell{Text: txt})
}

func (b *biff8SheetBuilder) handleFormula(p []byte) error {
	b.pendingRow, b.pendingCol = -1, -1
	if len(p) < 14 {
		return nil
	}
	r, c := int(binary.LittleEndian.Uint16(p[0:2])), int(binary.LittleEndian.Uint16(p[2:4]))
	if p[12] == 0xFF && p[13] == 0xFF {
		if p[6] == 0 {
			b.pendingRow, b.pendingCol = r, c
			return nil
		}
		if p[6] == 1 {
			txt := "FALSE"
			if p[8] != 0 {
				txt = "TRUE"
			}
			return b.setCell(r, c, ooxml.Cell{Text: txt})
		}
		if p[6] == 2 {
			return b.setCell(r, c, ooxml.Cell{Text: doctext.ExcelErrorText(p[8])})
		}
		return nil
	}
	v := math.Float64frombits(binary.LittleEndian.Uint64(p[6:14]))
	return b.setNumber(r, c, int(binary.LittleEndian.Uint16(p[4:6])), v)
}

func (b *biff8SheetBuilder) handleFormulaString(p []byte) error {
	if b.pendingRow >= 0 && len(p) >= 3 {
		err := b.setCell(b.pendingRow, b.pendingCol, ooxml.Cell{Text: readBIFF8String(p, 2)})
		b.pendingRow, b.pendingCol = -1, -1
		return err
	}
	b.pendingRow, b.pendingCol = -1, -1
	return nil
}

func parseBIFF8Sheet(
	ctx context.Context,
	name string,
	stream []byte,
	sst []string,
	styles *doctext.ExcelStyleBook,
	budgetBytes int,
) (ooxml.GridTable, int, error) {
	b := &biff8SheetBuilder{
		sst:         sst,
		styles:      styles,
		budgetBytes: budgetBytes,
		rowMap:      make(map[int][]ooxml.Cell),
		maxRowIdx:   -1,
		pendingRow:  -1,
		pendingCol:  -1,
	}
	pos, recCount := 0, 0
	for pos+4 <= len(stream) {
		recCount++
		if recCount&4095 == 0 {
			if err := ooxml.CheckCtx(ctx); err != nil {
				return ooxml.GridTable{}, b.bytesUsed, err
			}
		}
		recID := binary.LittleEndian.Uint16(stream[pos : pos+2])
		recLen := int(binary.LittleEndian.Uint16(stream[pos+2 : pos+4]))
		pos += 4
		if pos+recLen > len(stream) {
			break
		}
		done, err := b.handleRecord(recID, stream[pos:pos+recLen])
		pos += recLen
		if err != nil {
			return ooxml.GridTable{}, b.bytesUsed, err
		}
		if done {
			break
		}
	}
	tbl := buildBIFF8Grid(name, b.rowMap, b.maxRowIdx, b.maxColSeen)
	return tbl, b.bytesUsed, applyMergeRanges(ctx, tbl, b.merges)
}

func buildBIFF8Grid(name string, rowMap map[int][]ooxml.Cell, maxRowIdx, maxColSeen int) ooxml.GridTable {
	if maxRowIdx < 0 {
		return ooxml.FinalizeGridTable(name, nil, nil, 0, 0)
	}
	totalRows := maxRowIdx + 1
	shownRows := min(totalRows, ooxml.MaxRows)
	rows := make([][]ooxml.Cell, shownRows)
	rowNums := make([]int, shownRows)
	for i := 0; i < shownRows; i++ {
		rows[i] = rowMap[i]
		rowNums[i] = i + 1
	}
	return ooxml.FinalizeGridTable(name, rows, rowNums, maxColSeen, totalRows)
}
