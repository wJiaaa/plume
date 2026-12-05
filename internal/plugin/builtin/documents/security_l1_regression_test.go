// security_l1_regression_test.go 回归验证 [L1-05] [L1-06] [L1-14] 办公文档与 SQLite 防 OOM、防死循环、防软链拷贝与预算共享。
package documents

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
)

func TestL105_CFBFMaliciousDIFATAndFATCapacityBlockedFast(t *testing.T) {
	// 构造 2KB 恶意 CFBF：numFATSect=131072、numDIFATSect=0x7FFFFFFF、DIFAT 自循环。
	raw := make([]byte, 2048)
	copy(raw[0:8], cfbfMagic)
	binary.LittleEndian.PutUint16(raw[26:28], 3)
	binary.LittleEndian.PutUint16(raw[30:32], 9) // 512B sector
	binary.LittleEndian.PutUint16(raw[32:34], 6)
	binary.LittleEndian.PutUint32(raw[44:48], 131072) // 恶意大 numFATSect
	binary.LittleEndian.PutUint32(raw[48:52], 0)
	binary.LittleEndian.PutUint32(raw[56:60], 4096)
	binary.LittleEndian.PutUint32(raw[68:72], 0)          // firstDIFATSect = 0
	binary.LittleEndian.PutUint32(raw[72:76], 0x7FFFFFFF) // 恶意大 numDIFATSect
	for i := 0; i < 109; i++ {
		binary.LittleEndian.PutUint32(raw[76+i*4:80+i*4], 0)
	}
	// Sector 0 DIFAT 自指向 0 形成环。
	binary.LittleEndian.PutUint32(raw[512+127*4:512+128*4], 0)

	start := time.Now()
	if _, err := openCFBF(context.Background(), raw); err == nil {
		t.Fatal("恶意超容 numFATSect/numDIFATSect 的 CFBF 必须被拒绝")
	}
	if time.Since(start) > time.Second {
		t.Fatalf("恶意 CFBF 拦截耗时过长：%v", time.Since(start))
	}

	// 构造合法 numFATSect=2 但 DIFAT 形成自环的 4KB CFBF。
	rawLoop := make([]byte, 4096)
	copy(rawLoop[0:8], cfbfMagic)
	binary.LittleEndian.PutUint16(rawLoop[26:28], 3)
	binary.LittleEndian.PutUint16(rawLoop[30:32], 9)
	binary.LittleEndian.PutUint16(rawLoop[32:34], 6)
	binary.LittleEndian.PutUint32(rawLoop[44:48], 2)
	binary.LittleEndian.PutUint32(rawLoop[68:72], 1) // DIFAT sector 1
	binary.LittleEndian.PutUint32(rawLoop[72:76], 3)
	for i := 0; i < 109; i++ {
		binary.LittleEndian.PutUint32(rawLoop[76+i*4:80+i*4], cfbfFreeSect)
	}
	// DIFAT sector 1 (offset 512*2): 所有项 free，末尾 next 指回自己 1 构成循环。
	for i := 0; i < 127; i++ {
		binary.LittleEndian.PutUint32(rawLoop[1024+i*4:1024+i*4+4], cfbfFreeSect)
	}
	binary.LittleEndian.PutUint32(rawLoop[1024+127*4:1024+128*4], 1)
	if _, err := openCFBF(context.Background(), rawLoop); err == nil || !strings.Contains(err.Error(), "循环") {
		t.Fatalf("DIFAT 循环引用必须报错，got=%v", err)
	}
}

func TestL105_ODSRepeatRowsArithmeticAndOutputBudget(t *testing.T) {
	// 1. 20 亿重复非空行必须瞬间算术累加退出，绝不空转。
	odsHugeRepeat := buildTestZip(t, map[string][]byte{
		"content.xml": []byte(`<?xml version="1.0"?><office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0"><office:body><office:spreadsheet><table:table table:name="Huge"><table:table-row table:number-rows-repeated="2000000000"><table:table-cell office:value-type="string"><text:p>x</text:p></table:table-cell></table:table-row></table:table></office:spreadsheet></office:body></office:document-content>`),
	})
	start := time.Now()
	prev, err := ParseBytes(context.Background(), "huge.ods", odsHugeRepeat)
	if err != nil {
		t.Fatalf("ParseBytes huge repeat ods failed: %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("20 亿重复行未走算术累加，耗时 %v", time.Since(start))
	}
	if len(prev.Tables) != 1 || len(prev.Tables[0].Rows) != MaxRows || !prev.Tables[0].TruncatedRows || prev.Tables[0].TotalRows <= MaxRows {
		t.Fatalf("ODS 重复行截断结果异常：%+v", prev.Tables[0])
	}

	// 2. 单行大文本复制 2000 次必须计入 outBytes 并触发 ErrOutputTooLarge（防 OOM）。
	bigCell := strings.Repeat("A", 12*1024) // 12KB * 2000 = 24 MiB > MaxOutputBytes (16 MiB)
	odsBomb := buildTestZip(t, map[string][]byte{
		"content.xml": []byte(`<?xml version="1.0"?><office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0"><office:body><office:spreadsheet><table:table table:name="Bomb"><table:table-row table:number-rows-repeated="2000"><table:table-cell office:value-type="string"><text:p>` + bigCell + `</text:p></table:table-cell></table:table-row></table:table></office:spreadsheet></office:body></office:document-content>`),
	})
	if _, err := ParseBytes(context.Background(), "bomb.ods", odsBomb); !errors.Is(err, ErrOutputTooLarge) {
		t.Fatalf("ODS 行复制超输出预算必须返回 ErrOutputTooLarge，got=%v", err)
	}
}

func TestL106_SQLiteZeroBlobHugeTextWideColsAndWALSymlinkBlocked(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "audit.sqlite")
	db, err := sqlite.Open(ctx, dbPath, sqlite.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// 构造 70 列 + 50MB zeroblob + 10000 字符大 TEXT 的表，验证 SQL 层直接截断、裁剪 64 列且零 OOM。
	cols := make([]string, 70)
	for i := 0; i < 70; i++ {
		cols[i] = fmt.Sprintf("c%d TEXT", i+1)
	}
	cols[0] = "big_blob BLOB"
	cols[1] = "big_text TEXT"
	if _, err := db.Execute(ctx, "CREATE TABLE wide ("+strings.Join(cols, ", ")+")"); err != nil {
		t.Fatal(err)
	}
	longText := strings.Repeat("中", 6000)
	if _, err := db.Execute(ctx, `INSERT INTO wide (big_blob, big_text, c3) VALUES (zeroblob(50000000), ?, 'ok')`, longText); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// 放置指向外部文件的恶意 -wal 符号链接，验证绝不拷贝或破坏预览。
	if runtime.GOOS != "windows" {
		secretPath := filepath.Join(t.TempDir(), "host-secret.txt")
		if err := os.WriteFile(secretPath, []byte("DO-NOT-READ"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(secretPath, dbPath+"-wal"); err != nil {
			t.Fatal(err)
		}
		// 单独验证 copyFileLimited(rejectSymlink=true) 拒绝符号链接。
		if err := copyFileLimited(dbPath+"-wal", filepath.Join(t.TempDir(), "out-wal"), MaxFileBytes, true); err == nil {
			t.Fatal("copyFileLimited 必须拒绝 -wal 符号链接")
		}
	}

	prev, err := ParseFile(ctx, dbPath)
	if err != nil {
		t.Fatalf("ParseFile wide/zeroblob sqlite failed: %v", err)
	}
	if len(prev.Tables) != 1 {
		t.Fatalf("expected 1 table, got %d", len(prev.Tables))
	}
	tbl := prev.Tables[0]
	if len(tbl.Headers) != MaxCols || tbl.TotalCols != 70 || !tbl.TruncatedCols {
		t.Fatalf("应裁剪为 64/70 列：len=%d total=%d trunc=%v", len(tbl.Headers), tbl.TotalCols, tbl.TruncatedCols)
	}
	if got := tbl.Rows[0][0].Text; got != "[50000000 字节]" {
		t.Fatalf("zeroblob 应在 SQL 层转为摘要而非展开 OOM：got=%q", got)
	}
	if got := tbl.Rows[0][1].Text; !strings.HasSuffix(got, "…") || len([]rune(got)) != sqliteMaxTextRunes+1 {
		t.Fatalf("超长 TEXT 应在 SQL 层截断为 4096 字符 + …：lenRunes=%d", len([]rune(got)))
	}
}

func TestR2L104_SQLiteViewOverMaxRowsMarksTruncated(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "view_trunc.sqlite")
	db, err := sqlite.Open(ctx, dbPath, sqlite.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// 利用递归 CTE 视图分别构造 2005 行（> MaxRows）与恰好 2000 行（== MaxRows）两个视图，验证末页 +1 探测不丢截断标记也不误报。
	if _, err := db.Execute(ctx, `
		CREATE VIEW v_over AS
		WITH RECURSIVE cnt(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM cnt WHERE x < 2005)
		SELECT x AS id FROM cnt
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Execute(ctx, `
		CREATE VIEW v_exact AS
		WITH RECURSIVE cnt(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM cnt WHERE x < 2000)
		SELECT x AS id FROM cnt
	`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	prev, err := ParseFile(ctx, dbPath)
	if err != nil {
		t.Fatalf("ParseFile sqlite views failed: %v", err)
	}
	byName := map[string]GridTable{}
	for _, tbl := range prev.Tables {
		byName[tbl.Name] = tbl
	}

	over, ok := byName["v_over"]
	if !ok {
		t.Fatalf("缺少视图 v_over，tables=%+v", prev.Tables)
	}
	if len(over.Rows) != MaxRows || !over.TruncatedRows || over.TotalRows <= MaxRows {
		t.Fatalf("> 2000 行视图必须展示 2000 行并准确置位 TruncatedRows=true：len=%d total=%d trunc=%v",
			len(over.Rows), over.TotalRows, over.TruncatedRows)
	}

	exact, ok := byName["v_exact"]
	if !ok {
		t.Fatalf("缺少视图 v_exact，tables=%+v", prev.Tables)
	}
	if len(exact.Rows) != MaxRows || exact.TruncatedRows || exact.TotalRows != MaxRows {
		t.Fatalf("恰好 2000 行视图不应误报截断：len=%d total=%d trunc=%v",
			len(exact.Rows), exact.TotalRows, exact.TruncatedRows)
	}
}

func TestL114_ZipEntryCapWordHFBudgetAndBIFF8DedupAndFormulaErr(t *testing.T) {
	// 1. zip_safe.go: > 10000 条中央目录项必须立即拒绝。
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	for i := 0; i < maxZipCentralDirEntries+5; i++ {
		_, err := zw.CreateHeader(&zip.FileHeader{Name: fmt.Sprintf("f%d", i), Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := openZipSafe(context.Background(), zbuf.Bytes()); !errors.Is(err, ErrOutputTooLarge) {
		t.Fatalf("超过 10000 条目录项的 ZIP 必须返回 ErrOutputTooLarge，got=%v", err)
	}

	// 2. word_html.go: 多个页眉共享全局 imgBytes 与输出预算，且 notes 尊重取消 ctx。
	// (a) 多个页眉共享全局 imgBytes（总上限 6 MiB）：每个页眉引用同一张 300KB PNG（Base64 ~400KB < 512KB 单页眉限额），20 个页眉累计最多内嵌 15 次，绝不超过 6 MiB。
	bigPNG := append(samplePNGBytes(), make([]byte, 300*1024)...)
	imgFiles := map[string][]byte{
		"word/media/pic.png": bigPNG,
		"word/document.xml":  []byte(`<?xml version="1.0"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>body</w:t></w:r></w:p></w:body></w:document>`),
	}
	for i := 1; i <= 20; i++ {
		imgFiles[fmt.Sprintf("word/header%d.xml", i)] = []byte(`<?xml version="1.0"?><w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><w:p><a:blip r:embed="rImg"/></w:p></w:hdr>`)
		imgFiles[fmt.Sprintf("word/_rels/header%d.xml.rels", i)] = []byte(`<?xml version="1.0"?><Relationships><Relationship Id="rImg" Target="media/pic.png"/></Relationships>`)
	}
	prevImg, err := ParseBytes(context.Background(), "img-hf.docx", buildTestZip(t, imgFiles))
	if err != nil {
		t.Fatalf("ParseBytes img-hf.docx failed: %v", err)
	}
	if cnt := strings.Count(prevImg.HTML, "data:image/png;base64,"); cnt == 0 || cnt > 15 {
		t.Fatalf("页眉必须共享全局 imgBytes (6 MiB)，期望 1..15 次内嵌，实际=%d", cnt)
	}

	// (b) 多个页眉共享全局 outputLimit，总输出超限立即返回 ErrOutputTooLarge。
	hfFiles := map[string][]byte{
		"word/header1.xml":   []byte(`<?xml version="1.0"?><w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:r><w:t>` + strings.Repeat("A", 4000) + `</w:t></w:r></w:p></w:hdr>`),
		"word/header2.xml":   []byte(`<?xml version="1.0"?><w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:r><w:t>` + strings.Repeat("B", 4000) + `</w:t></w:r></w:p></w:hdr>`),
		"word/footnotes.xml": []byte(`<?xml version="1.0"?><w:footnotes xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:footnote w:id="1"><w:p><w:r><w:t>n1</w:t></w:r></w:p></w:footnote></w:footnotes>`),
	}
	zaHF, err := openZipSafe(context.Background(), buildTestZip(t, hfFiles))
	if err != nil {
		t.Fatal(err)
	}
	stHF := &htmlRenderState{ctx: context.Background(), za: zaHF, baseDir: "word", outputLimit: 5000}
	if err := appendWordHFSection(context.Background(), stHF, "word/header", "header"); !errors.Is(err, ErrOutputTooLarge) {
		t.Fatalf("多页眉共享全局输出预算超限必须返回 ErrOutputTooLarge，got=%v", err)
	}
	canceledNotesCtx, cancelNotes := context.WithCancel(context.Background())
	cancelNotes()
	stNotes := &htmlRenderState{ctx: canceledNotesCtx, za: zaHF, baseDir: "word", outputLimit: 65536}
	if err := appendWordNotesSection(stNotes, "word/footnotes.xml", "footnote", "脚注"); err == nil {
		t.Fatal("appendWordNotesSection 在已取消 ctx 下必须返回错误")
	}

	// 3. xls_biff8.go: parseBIFF8SST 响应已取消 ctx，且公式字符串记录不吞 ErrOutputTooLarge。
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	var sst bytes.Buffer
	_ = binary.Write(&sst, binary.LittleEndian, uint32(1))
	_ = binary.Write(&sst, binary.LittleEndian, uint32(1))
	_ = binary.Write(&sst, binary.LittleEndian, uint16(1))
	sst.WriteByte(0)
	sst.WriteByte('a')
	if _, err := parseBIFF8SST(canceledCtx, [][]byte{sst.Bytes()}); err == nil {
		t.Fatal("parseBIFF8SST 必须在已取消 ctx 下立即返回错误")
	}

	// 构造带公式缓存字符串 (biffRecFormula + biffRecString) 且预算极小的 sheet 流，验证不吞 ErrOutputTooLarge。
	rec := func(id uint16, payload []byte) []byte {
		out := make([]byte, 4+len(payload))
		binary.LittleEndian.PutUint16(out[0:2], id)
		binary.LittleEndian.PutUint16(out[2:4], uint16(len(payload)))
		copy(out[4:], payload)
		return out
	}
	var sh bytes.Buffer
	sh.Write(rec(biffRecBOF, make([]byte, 16)))
	form := make([]byte, 16)
	form[6] = 0 // cached string
	form[12], form[13] = 0xFF, 0xFF
	sh.Write(rec(biffRecFormula, form))
	strVal := strings.Repeat("Z", 128)
	strRec := make([]byte, 3+len(strVal))
	binary.LittleEndian.PutUint16(strRec[0:2], uint16(len(strVal)))
	copy(strRec[3:], strVal)
	sh.Write(rec(biffRecString, strRec))
	sh.Write(rec(biffRecEOF, nil))
	if _, _, err := parseBIFF8Sheet(context.Background(), "S1", sh.Bytes(), nil, 32); !errors.Is(err, ErrOutputTooLarge) {
		t.Fatalf("biffRecString 超预算必须返回 ErrOutputTooLarge，不可吞错，got=%v", err)
	}
}
