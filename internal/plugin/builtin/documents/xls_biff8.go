// xls_biff8.go 实现纯 Go 旧版 Excel（.xls / BIFF8）精简只读工作簿解析，不支持的加密或旧版变体返回清晰错误。
package documents

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"

	"plume/internal/infra/doctext"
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
)

type biffBoundSheet struct {
	offset uint32
	name   string
	kind   byte
}

func parseXLS(ctx context.Context, raw []byte) (*Preview, error) {
	if err := checkCtx(ctx); err != nil {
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

	sheets, sst, err := parseBIFF8Globals(ctx, stream)
	if err != nil {
		return nil, err
	}
	if len(sheets) == 0 {
		return nil, errors.New("未在 .xls 工作簿中找到有效工作表")
	}

	totalTables := len(sheets)
	truncatedTables := false
	if len(sheets) > MaxSheets {
		sheets = sheets[:MaxSheets]
		truncatedTables = true
	}

	tables := make([]GridTable, 0, len(sheets))
	seenOffsets := make(map[uint32]bool, len(sheets))
	outBytes := 0
	for _, sh := range sheets {
		if err := checkCtx(ctx); err != nil {
			return nil, err
		}
		if int(sh.offset) >= len(stream) || seenOffsets[sh.offset] {
			continue
		}
		seenOffsets[sh.offset] = true
		tbl, used, err := parseBIFF8Sheet(ctx, sh.name, stream[sh.offset:], sst, MaxOutputBytes-outBytes)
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
		return nil, errors.New("未能读取任何 .xls 工作表内容")
	}
	return &Preview{
		Kind:            KindGrid,
		Tables:          tables,
		TotalTables:     totalTables,
		TruncatedTables: truncatedTables,
	}, nil
}

func parseBIFF8Globals(ctx context.Context, stream []byte) ([]biffBoundSheet, []string, error) {
	var (
		sheets []biffBoundSheet
		sst    []string
		pos    int
		sawBOF bool
	)
	for pos+4 <= len(stream) {
		if err := checkCtx(ctx); err != nil {
			return nil, nil, err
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
					return nil, nil, errors.New("仅支持 Excel 97-2003 (BIFF8) 格式，不支持该旧版变体")
				}
			}
		case biffRecFilePass:
			return nil, nil, errors.New("该 .xls 文件受密码保护，不支持直接预览")
		case biffRecBoundSheet:
			if len(payload) >= 8 && payload[5] == 0x00 {
				name := readBIFF8String(payload[6:], 1)
				if name == "" {
					name = fmt.Sprintf("Sheet%d", len(sheets)+1)
				}
				sheets = append(sheets, biffBoundSheet{
					offset: binary.LittleEndian.Uint32(payload[0:4]),
					name:   name,
					kind:   payload[5],
				})
			}
		case biffRecSST:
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
			var sstErr error
			sst, sstErr = parseBIFF8SST(ctx, chunks)
			if sstErr != nil {
				return nil, nil, sstErr
			}
		case biffRecEOF:
			return sheets, sst, nil
		}
	}
	return sheets, sst, nil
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
			if err := checkCtx(ctx); err != nil {
				return nil, err
			}
		}
		cch, ok := cur.readUint16()
		if !ok {
			break
		}
		flags, ok := cur.readByte()
		if !ok {
			break
		}
		var rtRuns uint16
		var extBytes uint32
		if flags&0x08 != 0 {
			if rtRuns, ok = cur.readUint16(); !ok {
				break
			}
		}
		if flags&0x04 != 0 {
			if extBytes, ok = cur.readUint32(); !ok {
				break
			}
		}
		s, ok := cur.readChars(int(cch), flags&0x01 != 0)
		if !ok {
			break
		}
		if (rtRuns > 0 && !cur.skip(int(rtRuns)*4)) || (extBytes > 0 && !cur.skip(int(extBytes))) {
			break
		}
		out = append(out, s)
	}
	return out, nil
}

func parseBIFF8Sheet(ctx context.Context, name string, stream []byte, sst []string, budgetBytes int) (GridTable, int, error) {
	rowMap := make(map[int][]Cell)
	maxRowIdx, maxColSeen, bytesUsed := -1, 0, 0
	pendingFormulaRow, pendingFormulaCol := -1, -1

	setCell := func(row, col int, cell Cell) error {
		if row < 0 || col < 0 || col > 16384 {
			return nil
		}
		if row > maxRowIdx {
			maxRowIdx = row
		}
		if col+1 > maxColSeen {
			maxColSeen = col + 1
		}
		if row >= MaxRows || col >= MaxCols || cell.Text == "" {
			return nil
		}
		r := rowMap[row]
		if col >= len(r) {
			next := make([]Cell, col+1)
			copy(next, r)
			r = next
		}
		r[col] = cell
		rowMap[row] = r
		bytesUsed += len(cell.Text) + 4
		if bytesUsed > budgetBytes {
			return ErrOutputTooLarge
		}
		return nil
	}

	pos, started, recCount := 0, false, 0
	for pos+4 <= len(stream) {
		recCount++
		if recCount&4095 == 0 {
			if err := checkCtx(ctx); err != nil {
				return GridTable{}, bytesUsed, err
			}
		}
		recID := binary.LittleEndian.Uint16(stream[pos : pos+2])
		recLen := int(binary.LittleEndian.Uint16(stream[pos+2 : pos+4]))
		pos += 4
		if pos+recLen > len(stream) {
			break
		}
		p := stream[pos : pos+recLen]
		pos += recLen

		switch recID {
		case biffRecBOF:
			started = true
		case biffRecEOF:
			if started {
				return buildBIFF8Grid(name, rowMap, maxRowIdx, maxColSeen), bytesUsed, nil
			}
		case biffRecLabelSST:
			if len(p) >= 10 {
				r := int(binary.LittleEndian.Uint16(p[0:2]))
				c := int(binary.LittleEndian.Uint16(p[2:4]))
				idx := int(binary.LittleEndian.Uint32(p[6:10]))
				if idx >= 0 && idx < len(sst) {
					if err := setCell(r, c, Cell{Text: sst[idx]}); err != nil {
						return GridTable{}, bytesUsed, err
					}
				}
			}
		case biffRecLabel:
			if len(p) >= 9 {
				r, c := int(binary.LittleEndian.Uint16(p[0:2])), int(binary.LittleEndian.Uint16(p[2:4]))
				if err := setCell(r, c, Cell{Text: readBIFF8String(p[6:], 2)}); err != nil {
					return GridTable{}, bytesUsed, err
				}
			}
		case biffRecNumber:
			if len(p) >= 14 {
				r, c := int(binary.LittleEndian.Uint16(p[0:2])), int(binary.LittleEndian.Uint16(p[2:4]))
				v := math.Float64frombits(binary.LittleEndian.Uint64(p[6:14]))
				if err := setCell(r, c, Cell{Text: formatFloatClean(v), Numeric: true}); err != nil {
					return GridTable{}, bytesUsed, err
				}
			}
		case biffRecRK:
			if len(p) >= 10 {
				r, c := int(binary.LittleEndian.Uint16(p[0:2])), int(binary.LittleEndian.Uint16(p[2:4]))
				v := doctext.DecodeRKNumber(binary.LittleEndian.Uint32(p[6:10]))
				if err := setCell(r, c, Cell{Text: formatFloatClean(v), Numeric: true}); err != nil {
					return GridTable{}, bytesUsed, err
				}
			}
		case biffRecMulRK:
			if len(p) >= 12 {
				r := int(binary.LittleEndian.Uint16(p[0:2]))
				firstCol, lastCol := int(binary.LittleEndian.Uint16(p[2:4])), int(binary.LittleEndian.Uint16(p[len(p)-2:]))
				for c, off := firstCol, 4; c <= lastCol && off+6 <= len(p)-2; c, off = c+1, off+6 {
					v := doctext.DecodeRKNumber(binary.LittleEndian.Uint32(p[off+2 : off+6]))
					if err := setCell(r, c, Cell{Text: formatFloatClean(v), Numeric: true}); err != nil {
						return GridTable{}, bytesUsed, err
					}
				}
			}
		case biffRecBoolErr:
			if len(p) >= 8 {
				r, c := int(binary.LittleEndian.Uint16(p[0:2])), int(binary.LittleEndian.Uint16(p[2:4]))
				txt := "FALSE"
				if p[7] != 0 {
					txt = fmt.Sprintf("#ERR(%d)", p[6])
				} else if p[6] != 0 {
					txt = "TRUE"
				}
				if err := setCell(r, c, Cell{Text: txt}); err != nil {
					return GridTable{}, bytesUsed, err
				}
			}
		case biffRecFormula:
			pendingFormulaRow, pendingFormulaCol = -1, -1
			if len(p) >= 14 {
				r, c := int(binary.LittleEndian.Uint16(p[0:2])), int(binary.LittleEndian.Uint16(p[2:4]))
				if p[12] == 0xFF && p[13] == 0xFF {
					switch p[6] {
					case 0:
						pendingFormulaRow, pendingFormulaCol = r, c
					case 1:
						txt := "FALSE"
						if p[8] != 0 {
							txt = "TRUE"
						}
						if err := setCell(r, c, Cell{Text: txt}); err != nil {
							return GridTable{}, bytesUsed, err
						}
					}
				} else {
					v := math.Float64frombits(binary.LittleEndian.Uint64(p[6:14]))
					if err := setCell(r, c, Cell{Text: formatFloatClean(v), Numeric: true}); err != nil {
						return GridTable{}, bytesUsed, err
					}
				}
			}
		case biffRecString:
			if pendingFormulaRow >= 0 && len(p) >= 3 {
				if err := setCell(pendingFormulaRow, pendingFormulaCol, Cell{Text: readBIFF8String(p, 2)}); err != nil {
					return GridTable{}, bytesUsed, err
				}
			}
			pendingFormulaRow, pendingFormulaCol = -1, -1
		}
	}
	return buildBIFF8Grid(name, rowMap, maxRowIdx, maxColSeen), bytesUsed, nil
}

func buildBIFF8Grid(name string, rowMap map[int][]Cell, maxRowIdx, maxColSeen int) GridTable {
	if maxRowIdx < 0 {
		return finalizeGridTable(name, nil, nil, 0, 0)
	}
	totalRows := maxRowIdx + 1
	shownRows := min(totalRows, MaxRows)
	rows := make([][]Cell, shownRows)
	rowNums := make([]int, shownRows)
	for i := 0; i < shownRows; i++ {
		rows[i] = rowMap[i]
		rowNums[i] = i + 1
	}
	return finalizeGridTable(name, rows, rowNums, maxColSeen, totalRows)
}
