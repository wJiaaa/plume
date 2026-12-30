package documents

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
)

func buildTestZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create zip entry %s: %v", name, err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatalf("write zip entry %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func samplePNGBytes() []byte {
	// 最小有效 PNG 头部魔数样本（满足 MIME 白名单检测）
	return []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R', 0, 0, 0, 1, 0, 0, 0, 1, 8, 2, 0, 0, 0}
}

func TestGuardsSizeTimeoutAndPrefix(t *testing.T) {
	// 1. 超过 64 MiB 立即拒绝并带统一前缀
	dir := t.TempDir()
	bigPath := filepath.Join(dir, "huge.xlsx")
	f, err := os.Create(bigPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(MaxFileBytes + 1); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()

	_, err = ParseFile(context.Background(), bigPath)
	if !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("expected ErrFileTooLarge, got %v", err)
	}
	if !strings.HasPrefix(err.Error(), ErrPrefix) || !strings.Contains(err.Error(), MsgTooLarge) {
		t.Fatalf("unexpected error text: %q", err.Error())
	}

	// 2. 已超时 ctx 立即返回超时提示
	expiredCtx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	_, err = ParseBytes(expiredCtx, "demo.xlsx", []byte("not-zip"))
	if !errors.Is(err, ErrParseTimeout) {
		t.Fatalf("expected ErrParseTimeout, got %v", err)
	}
	if !strings.Contains(err.Error(), MsgTimeout) {
		t.Fatalf("expected timeout wording, got %q", err.Error())
	}

	// 3. 坏文件带统一前缀「打不开这个文件：」
	_, err = ParseBytes(context.Background(), "broken.xlsx", []byte("corrupted"))
	if err == nil || !strings.HasPrefix(err.Error(), ErrPrefix) {
		t.Fatalf("expected prefixed error, got %v", err)
	}
}

func TestParseXLSXLimitsAndNumeric(t *testing.T) {
	var sheetRows strings.Builder
	// 构造 2005 行 × 70 列验证 2000×64 截断、A..BL 表头、数字标记与总行数保留
	for r := 1; r <= 2005; r++ {
		fmt.Fprintf(&sheetRows, `<row r="%d">`, r)
		fmt.Fprintf(&sheetRows, `<c r="A%d" t="s"><v>0</v></c>`, r)
		fmt.Fprintf(&sheetRows, `<c r="B%d"><v>%d</v></c>`, r, r*10)
		if r == 1 {
			// 第 66 列 (BN) 超过 64 列 (BL) 上限
			fmt.Fprintf(&sheetRows, `<c r="BN1"><v>999</v></c>`)
		}
		sheetRows.WriteString(`</row>`)
	}

	raw := buildTestZip(t, map[string][]byte{
		"xl/workbook.xml":            []byte(`<?xml version="1.0"?><workbook xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="销售明细" sheetId="1" r:id="rId1"/></sheets></workbook>`),
		"xl/_rels/workbook.xml.rels": []byte(`<?xml version="1.0"?><Relationships><Relationship Id="rId1" Target="worksheets/sheet1.xml"/></Relationships>`),
		"xl/sharedStrings.xml":       []byte(`<?xml version="1.0"?><sst><si><t>标题不猜表头</t></si></sst>`),
		"xl/worksheets/sheet1.xml":   []byte(`<?xml version="1.0"?><worksheet><sheetData>` + sheetRows.String() + `</sheetData></worksheet>`),
	})

	prev, err := ParseBytes(context.Background(), "sales.xlsx", raw)
	if err != nil {
		t.Fatalf("ParseBytes xlsx failed: %v", err)
	}
	if prev.Kind != KindGrid || len(prev.Tables) != 1 {
		t.Fatalf("unexpected preview: %+v", prev)
	}
	tbl := prev.Tables[0]
	if tbl.Name != "销售明细" {
		t.Fatalf("unexpected sheet name: %q", tbl.Name)
	}
	if len(tbl.Headers) != MaxCols || tbl.Headers[0] != "A" || tbl.Headers[MaxCols-1] != "BL" {
		t.Fatalf("unexpected headers: len=%d first=%q last=%q", len(tbl.Headers), tbl.Headers[0], tbl.Headers[len(tbl.Headers)-1])
	}
	if !tbl.TruncatedCols || tbl.TotalCols < 66 {
		t.Fatalf("expected col truncation, got truncated=%v total=%d", tbl.TruncatedCols, tbl.TotalCols)
	}
	if len(tbl.Rows) != MaxRows || tbl.TotalRows != 2005 || !tbl.TruncatedRows {
		t.Fatalf("expected 2000/2005 rows, got len=%d total=%d trunc=%v", len(tbl.Rows), tbl.TotalRows, tbl.TruncatedRows)
	}
	if tbl.Rows[0][0].Text != "标题不猜表头" || tbl.Rows[0][0].Numeric {
		t.Fatalf("unexpected A1 cell: %+v", tbl.Rows[0][0])
	}
	if tbl.Rows[0][1].Text != "10" || !tbl.Rows[0][1].Numeric {
		t.Fatalf("expected B1 numeric 10, got %+v", tbl.Rows[0][1])
	}
}

func TestParseXLSXStylesDateCurrencyAndMergeCells(t *testing.T) {
	raw := buildTestZip(t, map[string][]byte{
		"xl/workbook.xml":            []byte(`<?xml version="1.0"?><workbook xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="季度汇总" sheetId="1" r:id="rId1"/></sheets></workbook>`),
		"xl/_rels/workbook.xml.rels": []byte(`<?xml version="1.0"?><Relationships><Relationship Id="rId1" Target="worksheets/sheet1.xml"/></Relationships>`),
		"xl/sharedStrings.xml":       []byte(`<?xml version="1.0"?><sst><si><t>2025 Q1 经营报表</t></si><si><t>日期</t></si><si><t>营收</t></si><si><t>同比</t></si></sst>`),
		"xl/styles.xml": []byte(`<?xml version="1.0"?><styleSheet>
			<numFmts count="2">
				<numFmt numFmtId="164" formatCode="[$¥-804]#,##0.00"/>
				<numFmt numFmtId="165" formatCode="0.0%"/>
			</numFmts>
			<cellXfs count="4">
				<xf numFmtId="0"/>
				<xf numFmtId="14"/>
				<xf numFmtId="164"/>
				<xf numFmtId="165"/>
			</cellXfs>
		</styleSheet>`),
		"xl/worksheets/sheet1.xml": []byte(`<?xml version="1.0"?><worksheet>
			<sheetData>
				<row r="1"><c r="A1" t="s"><v>0</v></c></row>
				<row r="2"><c r="A2" t="s"><v>1</v></c><c r="B2" t="s"><v>2</v></c><c r="C2" t="s"><v>3</v></c></row>
				<row r="3"><c r="A3" s="1"><v>45678</v></c><c r="B3" s="2"><v>88500.5</v></c><c r="C3" s="3"><v>0.185</v></c></row>
			</sheetData>
			<mergeCells count="1"><mergeCell ref="A1:C1"/></mergeCells>
		</worksheet>`),
	})

	prev, err := ParseBytes(context.Background(), "report.xlsx", raw)
	if err != nil {
		t.Fatalf("ParseBytes report.xlsx failed: %v", err)
	}
	tbl := prev.Tables[0]
	if tbl.Rows[0][0].MergeCols != 3 || tbl.Rows[0][0].MergeRange != "A1:C1" || !tbl.Rows[0][1].MergeCovered || !tbl.Rows[0][2].MergeCovered {
		t.Fatalf("A1:C1 合并单元格解析异常：row0=%+v", tbl.Rows[0])
	}
	if tbl.Rows[2][0].Text != "2025-01-21" || tbl.Rows[2][0].Numeric {
		t.Fatalf("A3 日期格式化异常：%+v", tbl.Rows[2][0])
	}
	if tbl.Rows[2][1].Text != "¥88,500.50" || !tbl.Rows[2][1].Numeric {
		t.Fatalf("B3 货币格式化异常：%+v", tbl.Rows[2][1])
	}
	if tbl.Rows[2][2].Text != "18.5%" || !tbl.Rows[2][2].Numeric {
		t.Fatalf("C3 百分比格式化异常：%+v", tbl.Rows[2][2])
	}
}

func TestParseXLSBAndODS(t *testing.T) {
	// 1. 最小 XLSB（BIFF12）
	writeVarInt := func(buf *bytes.Buffer, v uint32) {
		for {
			b := byte(v & 0x7F)
			v >>= 7
			if v > 0 {
				b |= 0x80
			}
			buf.WriteByte(b)
			if v == 0 {
				break
			}
		}
	}
	writeRec := func(buf *bytes.Buffer, id uint32, payload []byte) {
		writeVarInt(buf, id)
		writeVarInt(buf, uint32(len(payload)))
		buf.Write(payload)
	}
	encodeWide := func(s string) []byte {
		var b bytes.Buffer
		_ = binary.Write(&b, binary.LittleEndian, uint32(len(s)))
		for _, r := range s {
			_ = binary.Write(&b, binary.LittleEndian, uint16(r))
		}
		return b.Bytes()
	}

	var sstBuf, sheetBuf bytes.Buffer
	sstPayload := append([]byte{0x00}, encodeWide("XLSB-Hello")...)
	writeRec(&sstBuf, 0x0013, sstPayload)

	rowHdr := make([]byte, 4)
	binary.LittleEndian.PutUint32(rowHdr, 0)
	writeRec(&sheetBuf, 0x0000, rowHdr)

	cellIsst := make([]byte, 12)
	binary.LittleEndian.PutUint32(cellIsst[0:4], 0)
	binary.LittleEndian.PutUint32(cellIsst[8:12], 0)
	writeRec(&sheetBuf, 0x0007, cellIsst)

	cellReal := make([]byte, 16)
	binary.LittleEndian.PutUint32(cellReal[0:4], 1)
	binary.LittleEndian.PutUint64(cellReal[8:16], math.Float64bits(42.5))
	writeRec(&sheetBuf, 0x0005, cellReal)

	// 覆盖 BIFF12 RK 四种标志位中的整数 ÷100（12345 -> 123.45）与 IEEE754 浮点 ÷100（250.0 -> 2.5）。
	cellRKInt := make([]byte, 12)
	binary.LittleEndian.PutUint32(cellRKInt[0:4], 2)
	binary.LittleEndian.PutUint32(cellRKInt[8:12], (uint32(12345)<<2)|0x03)
	writeRec(&sheetBuf, 0x0002, cellRKInt)

	cellRKFloat := make([]byte, 12)
	binary.LittleEndian.PutUint32(cellRKFloat[0:4], 3)
	binary.LittleEndian.PutUint32(cellRKFloat[8:12], (uint32(math.Float64bits(250.0)>>32)&0xFFFFFFFC)|0x01)
	writeRec(&sheetBuf, 0x0002, cellRKFloat)

	xlsbRaw := buildTestZip(t, map[string][]byte{
		"xl/sharedStrings.bin":     sstBuf.Bytes(),
		"xl/worksheets/sheet1.bin": sheetBuf.Bytes(),
	})
	prevXLSB, err := ParseBytes(context.Background(), "book.xlsb", xlsbRaw)
	if err != nil {
		t.Fatalf("ParseBytes xlsb failed: %v", err)
	}
	if len(prevXLSB.Tables) != 1 || prevXLSB.Tables[0].Rows[0][0].Text != "XLSB-Hello" ||
		prevXLSB.Tables[0].Rows[0][1].Text != "42.5" || !prevXLSB.Tables[0].Rows[0][1].Numeric ||
		prevXLSB.Tables[0].Rows[0][2].Text != "123.45" || !prevXLSB.Tables[0].Rows[0][2].Numeric ||
		prevXLSB.Tables[0].Rows[0][3].Text != "2.5" || !prevXLSB.Tables[0].Rows[0][3].Numeric {
		t.Fatalf("unexpected xlsb result: %+v", prevXLSB.Tables)
	}

	// 2. ODS（含超大尾空行防膨胀）
	odsRaw := buildTestZip(t, map[string][]byte{
		"content.xml": []byte(`<?xml version="1.0"?><office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0"><office:body><office:spreadsheet><table:table table:name="财务"><table:table-row><table:table-cell office:value-type="string"><text:p>项目</text:p></table:table-cell><table:table-cell office:value-type="float"><text:p>128.5</text:p></table:table-cell></table:table-row><table:table-row table:number-rows-repeated="1048570"><table:table-cell/></table:table-row></table:table></office:spreadsheet></office:body></office:document-content>`),
	})
	prevODS, err := ParseBytes(context.Background(), "fin.ods", odsRaw)
	if err != nil {
		t.Fatalf("ParseBytes ods failed: %v", err)
	}
	if len(prevODS.Tables) != 1 || prevODS.Tables[0].Name != "财务" || len(prevODS.Tables[0].Rows) != 1 || !prevODS.Tables[0].Rows[0][1].Numeric {
		t.Fatalf("unexpected ods result: %+v", prevODS.Tables)
	}
}

func buildMinimalBIFF8XLS(t *testing.T, encrypted bool) []byte {
	t.Helper()
	const (
		recBOF        uint16 = 0x0809
		recEOF        uint16 = 0x000A
		recFilePass   uint16 = 0x002F
		recBoundSheet uint16 = 0x0085
		recSST        uint16 = 0x00FC
		recLabelSST   uint16 = 0x00FD
		recNumber     uint16 = 0x0203
		recRK         uint16 = 0x027E
		endOfChain    uint32 = 0xFFFFFFFE
		freeSect      uint32 = 0xFFFFFFFF
	)
	cfbfMagic := []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}
	rec := func(id uint16, payload []byte) []byte {
		out := make([]byte, 4+len(payload))
		binary.LittleEndian.PutUint16(out[0:2], id)
		binary.LittleEndian.PutUint16(out[2:4], uint16(len(payload)))
		copy(out[4:], payload)
		return out
	}

	var wb bytes.Buffer
	bofGlobal := make([]byte, 16)
	binary.LittleEndian.PutUint16(bofGlobal[0:2], 0x0600) // BIFF8
	binary.LittleEndian.PutUint16(bofGlobal[2:4], 0x0005) // Workbook globals
	wb.Write(rec(recBOF, bofGlobal))
	if encrypted {
		wb.Write(rec(recFilePass, []byte{0, 0, 0, 0}))
	}

	// SST: 1 条字符串 "LegacyXLS"
	var sst bytes.Buffer
	_ = binary.Write(&sst, binary.LittleEndian, uint32(1))
	_ = binary.Write(&sst, binary.LittleEndian, uint32(1))
	_ = binary.Write(&sst, binary.LittleEndian, uint16(len("LegacyXLS")))
	sst.WriteByte(0x00)
	sst.WriteString("LegacyXLS")
	sstRec := rec(recSST, sst.Bytes())

	// 占位 BoundSheet（稍后回填 sheetOffset）
	bsPayload := make([]byte, 8+len("Data"))
	bsPayload[5] = 0x00
	bsPayload[6] = byte(len("Data"))
	bsPayload[7] = 0x00
	copy(bsPayload[8:], "Data")
	bsPos := wb.Len() + 4
	wb.Write(rec(recBoundSheet, bsPayload))
	wb.Write(sstRec)
	wb.Write(rec(recEOF, nil))

	sheetOffset := uint32(wb.Len())
	wbBytes := wb.Bytes()
	binary.LittleEndian.PutUint32(wbBytes[bsPos:bsPos+4], sheetOffset)

	var sheet bytes.Buffer
	bofSheet := make([]byte, 16)
	binary.LittleEndian.PutUint16(bofSheet[0:2], 0x0600)
	binary.LittleEndian.PutUint16(bofSheet[2:4], 0x0010)
	sheet.Write(rec(recBOF, bofSheet))

	lbl := make([]byte, 10)
	binary.LittleEndian.PutUint16(lbl[0:2], 0)
	binary.LittleEndian.PutUint16(lbl[2:4], 0)
	binary.LittleEndian.PutUint32(lbl[6:10], 0)
	sheet.Write(rec(recLabelSST, lbl))

	num := make([]byte, 14)
	binary.LittleEndian.PutUint16(num[0:2], 0)
	binary.LittleEndian.PutUint16(num[2:4], 1)
	binary.LittleEndian.PutUint64(num[6:14], math.Float64bits(314.15))
	sheet.Write(rec(recNumber, num))

	rkRec := make([]byte, 10)
	binary.LittleEndian.PutUint16(rkRec[0:2], 0)
	binary.LittleEndian.PutUint16(rkRec[2:4], 2)
	binary.LittleEndian.PutUint32(rkRec[6:10], (uint32(78)<<2)|0x02)
	sheet.Write(rec(recRK, rkRec))
	sheet.Write(rec(recEOF, nil))

	stream := append(wbBytes, sheet.Bytes()...)

	// 打包为最小合法 512 字节扇区 CFBF 容器：
	// Header(512) + Sector 0(FAT) + Sector 1(Dir) + Sector 2..N(Workbook stream >= 4096 避免走 MiniStream)
	if len(stream) < 4096 {
		stream = append(stream, make([]byte, 4096-len(stream))...)
	}
	streamSects := (len(stream) + 511) / 512
	totalSects := 2 + streamSects
	out := make([]byte, 512*(1+totalSects))

	copy(out[0:8], cfbfMagic)
	binary.LittleEndian.PutUint16(out[24:26], 0x003E)
	binary.LittleEndian.PutUint16(out[26:28], 0x0003) // v3
	binary.LittleEndian.PutUint16(out[28:30], 0xFFFE)
	binary.LittleEndian.PutUint16(out[30:32], 9) // 512
	binary.LittleEndian.PutUint16(out[32:34], 6) // 64
	binary.LittleEndian.PutUint32(out[44:48], 1) // 1 FAT sector
	binary.LittleEndian.PutUint32(out[48:52], 1) // First Dir sector = 1
	binary.LittleEndian.PutUint32(out[56:60], 4096)
	binary.LittleEndian.PutUint32(out[60:64], endOfChain)
	binary.LittleEndian.PutUint32(out[68:72], endOfChain)
	for i := 0; i < 109; i++ {
		binary.LittleEndian.PutUint32(out[76+i*4:80+i*4], freeSect)
	}
	binary.LittleEndian.PutUint32(out[76:80], 0) // FAT at sector 0

	// Sector 0: FAT
	fatOff := 512
	for i := 0; i < 128; i++ {
		binary.LittleEndian.PutUint32(out[fatOff+i*4:fatOff+i*4+4], freeSect)
	}
	binary.LittleEndian.PutUint32(out[fatOff+0:fatOff+4], 0xFFFFFFFD) // FATSECT
	binary.LittleEndian.PutUint32(out[fatOff+4:fatOff+8], endOfChain)
	for i := 0; i < streamSects; i++ {
		next := uint32(2 + i + 1)
		if i == streamSects-1 {
			next = endOfChain
		}
		binary.LittleEndian.PutUint32(out[fatOff+(2+i)*4:fatOff+(2+i)*4+4], next)
	}

	// Sector 1: Directory (Entry 0 = Root Entry, Entry 1 = Workbook)
	dirOff := 512 * 2
	writeDirName := func(dst []byte, s string) {
		for i, r := range s {
			binary.LittleEndian.PutUint16(dst[i*2:i*2+2], uint16(r))
		}
		binary.LittleEndian.PutUint16(dst[64:66], uint16((len(s)+1)*2))
	}
	writeDirName(out[dirOff:dirOff+128], "Root Entry")
	out[dirOff+66] = 5
	binary.LittleEndian.PutUint32(out[dirOff+116:dirOff+120], endOfChain)

	wbDir := out[dirOff+128 : dirOff+256]
	writeDirName(wbDir, "Workbook")
	wbDir[66] = 2 // Stream
	binary.LittleEndian.PutUint32(wbDir[116:120], 2)
	binary.LittleEndian.PutUint32(wbDir[120:124], uint32(len(stream)))

	copy(out[512*3:], stream)
	return out
}

func TestParseXLSBIFF8AndEncryptedRejection(t *testing.T) {
	raw := buildMinimalBIFF8XLS(t, false)
	prev, err := ParseBytes(context.Background(), "old.xls", raw)
	if err != nil {
		t.Fatalf("ParseBytes xls failed: %v", err)
	}
	if len(prev.Tables) != 1 || prev.Tables[0].Name != "Data" {
		t.Fatalf("unexpected xls tables: %+v", prev.Tables)
	}
	if prev.Tables[0].Rows[0][0].Text != "LegacyXLS" || prev.Tables[0].Rows[0][1].Text != "314.15" || !prev.Tables[0].Rows[0][1].Numeric ||
		prev.Tables[0].Rows[0][2].Text != "78" || !prev.Tables[0].Rows[0][2].Numeric {
		t.Fatalf("unexpected xls row0: %+v", prev.Tables[0].Rows[0])
	}

	encRaw := buildMinimalBIFF8XLS(t, true)
	_, err = ParseBytes(context.Background(), "enc.xls", encRaw)
	if err == nil || !strings.HasPrefix(err.Error(), ErrPrefix) || !strings.Contains(err.Error(), "密码") {
		t.Fatalf("expected clear password error, got %v", err)
	}
}

func TestParseSQLiteReadOnlyLimitsBlobCleanupAndTimeout(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "sample.sqlite")
	ctx := context.Background()

	db, err := sqlite.Open(ctx, dbPath, sqlite.OpenOptions{})
	if err != nil {
		t.Fatalf("open test sqlite: %v", err)
	}
	// 创建 66 张表，验证最多显示 64 张并标记截断
	for i := 1; i <= 66; i++ {
		if _, err := db.Execute(ctx, fmt.Sprintf(`CREATE TABLE t_%02d (id INTEGER, name TEXT, payload BLOB)`, i)); err != nil {
			t.Fatalf("create table %d: %v", i, err)
		}
	}
	if _, err := db.Execute(ctx, `INSERT INTO t_01 (id, name, payload) VALUES (?, ?, ?)`, 7, "alice", []byte{1, 2, 3, 4, 5}); err != nil {
		t.Fatalf("insert t_01: %v", err)
	}
	// 在 t_02 插入 2005 行验证 2000 行上限与真实 COUNT(*) 总行数
	stmts := make([]sqlite.Statement, 0, 2005)
	for i := 1; i <= 2005; i++ {
		stmts = append(stmts, sqlite.Statement{
			SQL:  `INSERT INTO t_02 (id, name) VALUES (?, ?)`,
			Args: []any{i, fmt.Sprintf("u%d", i)},
		})
	}
	if _, err := db.Transaction(ctx, stmts); err != nil {
		t.Fatalf("insert 2005 rows: %v", err)
	}
	// 创建视图，验证视图统计与列读取
	if _, err := db.Execute(ctx, `CREATE VIEW v_01 AS SELECT id, name FROM t_01`); err != nil {
		t.Fatalf("create view: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}

	// 记录原库 mtime 以确保只读副本绝不修改原文件
	beforeInfo, err := os.Stat(dbPath)
	if err != nil {
		t.Fatal(err)
	}

	prev, err := ParseFile(ctx, dbPath)
	if err != nil {
		t.Fatalf("ParseFile sqlite failed: %v", err)
	}
	if prev.Kind != KindGrid || len(prev.Tables) != MaxSQLiteTables || !prev.TruncatedTables || prev.TotalTables != 67 {
		t.Fatalf("unexpected sqlite table counts: len=%d trunc=%v total=%d", len(prev.Tables), prev.TruncatedTables, prev.TotalTables)
	}
	t01 := prev.Tables[0]
	if t01.Name != "t_01" || len(t01.Rows) != 1 {
		t.Fatalf("unexpected t_01: %+v", t01)
	}
	if !t01.Rows[0][0].Numeric || t01.Rows[0][0].Text != "7" {
		t.Fatalf("expected numeric id 7, got %+v", t01.Rows[0][0])
	}
	if t01.Rows[0][2].Text != "[5 字节]" {
		t.Fatalf("expected blob '[5 字节]', got %+v", t01.Rows[0][2])
	}
	t02 := prev.Tables[1]
	if len(t02.Rows) != MaxRows || t02.TotalRows != 2005 || !t02.TruncatedRows {
		t.Fatalf("expected t_02 2000/2005, got len=%d total=%d trunc=%v", len(t02.Rows), t02.TotalRows, t02.TruncatedRows)
	}

	afterInfo, err := os.Stat(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if !beforeInfo.ModTime().Equal(afterInfo.ModTime()) || beforeInfo.Size() != afterInfo.Size() {
		t.Fatal("sqlite readonly preview must not touch source database")
	}

	// 验证临时目录已清理（无残留 plume-doc-sqlite-* 或通过内存路径再验证）
	rawDB, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	memPrev, err := ParseBytes(ctx, "mem.db", rawDB)
	if err != nil || len(memPrev.Tables) != MaxSQLiteTables {
		t.Fatalf("ParseBytes sqlite failed: err=%v tables=%d", err, len(memPrev.Tables))
	}

	// 验证恶意递归 CTE 视图会被短 deadline 及时取消，返回超时错误不挂死
	slowPath := filepath.Join(dir, "recursive.sqlite")
	sdb, err := sqlite.Open(ctx, slowPath, sqlite.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = sdb.Execute(ctx, `CREATE VIEW v_loop AS WITH RECURSIVE cnt(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM cnt WHERE x < 20000000) SELECT COUNT(*) AS total FROM cnt`)
	if err != nil {
		t.Fatal(err)
	}
	_ = sdb.Close()

	shortCtx, cancel := context.WithTimeout(ctx, 120*time.Millisecond)
	defer cancel()
	_, err = ParseFile(shortCtx, slowPath)
	if !errors.Is(err, ErrParseTimeout) {
		t.Fatalf("expected ErrParseTimeout on slow recursive view, got %v", err)
	}
}

func TestParseWordAndPPTXSafeHTMLAndEscaping(t *testing.T) {
	png := samplePNGBytes()

	// 1. DOCX：页眉/页脚/脚注/尾注/表格/内嵌图/安全外链/危险脚本与外链媒体阻断
	docxRaw := buildTestZip(t, map[string][]byte{
		"word/header1.xml":   []byte(`<?xml version="1.0"?><w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:r><w:t>机密页眉</w:t></w:r></w:p></w:hdr>`),
		"word/footer1.xml":   []byte(`<?xml version="1.0"?><w:ftr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:r><w:t>第 1 页</w:t></w:r></w:p></w:ftr>`),
		"word/footnotes.xml": []byte(`<?xml version="1.0"?><w:footnotes xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:footnote w:id="1"><w:p><w:r><w:t>注释内容</w:t></w:r></w:p></w:footnote></w:footnotes>`),
		"word/endnotes.xml":  []byte(`<?xml version="1.0"?><w:endnotes xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:endnote w:id="2"><w:p><w:r><w:t>尾注内容</w:t></w:r></w:p></w:endnote></w:endnotes>`),
		"word/_rels/document.xml.rels": []byte(`<?xml version="1.0"?><Relationships>
			<Relationship Id="rImgOk" Target="media/pic.png"/>
			<Relationship Id="rImgExt" Target="https://evil.example/track.png" TargetMode="External"/>
			<Relationship Id="rLinkOk" Target="https://example.com/docs" TargetMode="External"/>
			<Relationship Id="rLinkBad" Target="javascript:alert(1)" TargetMode="External"/>
		</Relationships>`),
		"word/media/pic.png": png,
		"word/document.xml": []byte(`<?xml version="1.0"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><w:body>
			<w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>&lt;script&gt;alert(1)&lt;/script&gt;</w:t></w:r></w:p>
			<w:p><w:hyperlink r:id="rLinkOk"><w:r><w:t>安全链接</w:t></w:r></w:hyperlink></w:p>
			<w:p><w:hyperlink r:id="rLinkBad"><w:r><w:t>恶意脚本链接</w:t></w:r></w:hyperlink></w:p>
			<w:p><a:blip r:embed="rImgOk"/><a:blip r:embed="rImgExt"/></w:p>
			<w:tbl><w:tr><w:tc><w:p><w:r><w:t>格1</w:t></w:r></w:p></w:tc></w:tr></w:tbl>
		</w:body></w:document>`),
	})

	prevDoc, err := ParseBytes(context.Background(), "spec.docx", docxRaw)
	if err != nil {
		t.Fatalf("ParseBytes docx failed: %v", err)
	}
	if prevDoc.Kind != KindHTML {
		t.Fatalf("expected KindHTML, got %v", prevDoc.Kind)
	}
	htmlStr := prevDoc.HTML
	for _, want := range []string{StrictHTMLCSP, "机密页眉", "第 1 页", "注释内容", "尾注内容", "&lt;script&gt;alert(1)&lt;/script&gt;", `href="https://example.com/docs"`, "data:image/png;base64,", "<td><p>格1</p></td>"} {
		if !strings.Contains(htmlStr, want) {
			t.Fatalf("docx html missing %q", want)
		}
	}
	for _, forbidden := range []string{"<script>", "javascript:alert", "evil.example"} {
		if strings.Contains(htmlStr, forbidden) {
			t.Fatalf("docx html must not contain %q", forbidden)
		}
	}

	// 2. PPTX：按 sldSz 等比分页 + 内嵌图 + 超链接 + 禁外链
	pptxRaw := buildTestZip(t, map[string][]byte{
		"ppt/presentation.xml":            []byte(`<?xml version="1.0"?><p:presentation xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><p:sldSz cx="9144000" cy="6858000"/><p:sldIdLst><p:sldId id="256" r:id="rSlide1"/></p:sldIdLst></p:presentation>`),
		"ppt/_rels/presentation.xml.rels": []byte(`<?xml version="1.0"?><Relationships><Relationship Id="rSlide1" Target="slides/slide1.xml"/></Relationships>`),
		"ppt/slides/_rels/slide1.xml.rels": []byte(`<?xml version="1.0"?><Relationships>
			<Relationship Id="rPic" Target="../media/chart.png"/>
			<Relationship Id="rExt" Target="https://evil.example/p.png" TargetMode="External"/>
			<Relationship Id="rUrl" Target="https://plume.dev" TargetMode="External"/>
		</Relationships>`),
		"ppt/media/chart.png": png,
		"ppt/slides/slide1.xml": []byte(`<?xml version="1.0"?><p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><p:cSld><p:spTree>
			<p:sp><p:txBody><a:p><a:r><a:t>季度汇报 &lt;b&gt;</a:t></a:r></a:p><a:p><a:r><a:rPr><a:hlinkClick r:id="rUrl"/></a:rPr><a:t>访问官网</a:t></a:r></a:p></p:txBody></p:sp>
			<p:pic><p:blipFill><a:blip r:embed="rPic"/><a:blip r:embed="rExt"/></p:blipFill></p:pic>
		</p:spTree></p:cSld></p:sld>`),
	})

	prevPPT, err := ParseBytes(context.Background(), "deck.pptx", pptxRaw)
	if err != nil {
		t.Fatalf("ParseBytes pptx failed: %v", err)
	}
	if prevPPT.Kind != KindHTML || prevPPT.SlideCount != 1 {
		t.Fatalf("unexpected pptx preview: kind=%v slides=%d", prevPPT.Kind, prevPPT.SlideCount)
	}
	for _, want := range []string{StrictHTMLCSP, "aspect-ratio:1.3333 / 1.0000", "季度汇报 &lt;b&gt;", `href="https://plume.dev"`, "data:image/png;base64,"} {
		if !strings.Contains(prevPPT.HTML, want) {
			t.Fatalf("pptx html missing %q", want)
		}
	}
	if strings.Contains(prevPPT.HTML, "evil.example") {
		t.Fatal("pptx html must drop external media")
	}
}
