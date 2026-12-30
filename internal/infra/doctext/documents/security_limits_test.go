// security_limits_test.go 验证办公文档门面与 SQLite 只读解析的防 OOM、防软链拷贝与预算共享边界。
package documents

import (
	"context"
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

func TestODSRepeatRowsArithmeticAndOutputBudget(t *testing.T) {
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
	bigCell := strings.Repeat("A", 12*1024)
	odsBomb := buildTestZip(t, map[string][]byte{
		"content.xml": []byte(`<?xml version="1.0"?><office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0"><office:body><office:spreadsheet><table:table table:name="Bomb"><table:table-row table:number-rows-repeated="2000"><table:table-cell office:value-type="string"><text:p>` + bigCell + `</text:p></table:table-cell></table:table-row></table:table></office:spreadsheet></office:body></office:document-content>`),
	})
	if _, err := ParseBytes(context.Background(), "bomb.ods", odsBomb); !errors.Is(err, ErrOutputTooLarge) {
		t.Fatalf("ODS 行复制超输出预算必须返回 ErrOutputTooLarge，got=%v", err)
	}
}

func TestSQLiteZeroBlobHugeTextWideColsAndWALSymlinkBlocked(t *testing.T) {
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

func TestSQLiteViewOverMaxRowsMarksTruncated(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "view_trunc.sqlite")
	db, err := sqlite.Open(ctx, dbPath, sqlite.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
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

func TestWordMultiHeaderSharedImageBudget(t *testing.T) {
	// 多个页眉共享全局 imgBytes（总上限 6 MiB）：每个页眉引用同一张 300KB PNG，20 个页眉累计最多内嵌 15 次，绝不超过 6 MiB。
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
}
