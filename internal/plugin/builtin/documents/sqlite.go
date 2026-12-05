// sqlite.go 实现纯 Go 零 cgo 的 SQLite 只读副本预览（自动清理临时副本、64 表/视图 × 2000×64、BLOB 字节数、ctx 超时防挂死）。
package documents

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
)

var sqliteMagic = []byte("SQLite format 3\x00")

func parseSQLiteFile(ctx context.Context, srcPath string) (*Preview, error) {
	if err := checkCtx(ctx); err != nil {
		return nil, err
	}
	tmpDir, err := os.MkdirTemp("", "plume-doc-sqlite-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)

	dstPath := filepath.Join(tmpDir, "preview.sqlite")
	if err := copyFileLimited(srcPath, dstPath, MaxFileBytes); err != nil {
		return nil, err
	}
	// 如原库处于 WAL 模式且存在伴随 -wal / -shm 文件，一并只读复制到临时目录以便读取未 checkpoint 数据，绝不触碰原库。
	for _, suffix := range []string{"-wal", "-shm"} {
		sideSrc := srcPath + suffix
		if info, statErr := os.Stat(sideSrc); statErr == nil && info.Mode().IsRegular() && info.Size() <= MaxFileBytes {
			_ = copyFileLimited(sideSrc, dstPath+suffix, MaxFileBytes)
		}
	}
	return inspectSQLiteCopy(ctx, dstPath)
}

func parseSQLiteBytes(ctx context.Context, _ string, raw []byte) (*Preview, error) {
	if err := checkCtx(ctx); err != nil {
		return nil, err
	}
	if len(raw) < len(sqliteMagic) || !bytes.Equal(raw[:len(sqliteMagic)], sqliteMagic) {
		return nil, errors.New("不是有效的 SQLite 数据库文件")
	}
	tmpDir, err := os.MkdirTemp("", "plume-doc-sqlite-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)

	dstPath := filepath.Join(tmpDir, "preview.sqlite")
	if err := os.WriteFile(dstPath, raw, 0o600); err != nil {
		return nil, err
	}
	return inspectSQLiteCopy(ctx, dstPath)
}

func copyFileLimited(src, dst string, limit int64) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	// 先核对主库魔数（仅对主数据库文件，跳过 -wal/-shm）。
	if !strings.HasSuffix(dst, "-wal") && !strings.HasSuffix(dst, "-shm") {
		hdr := make([]byte, len(sqliteMagic))
		n, rerr := io.ReadFull(in, hdr)
		if rerr != nil || n < len(sqliteMagic) || !bytes.Equal(hdr, sqliteMagic) {
			return errors.New("不是有效的 SQLite 数据库文件")
		}
		if _, err := in.Seek(0, io.SeekStart); err != nil {
			return err
		}
	}

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(in, limit+1))
	cerr := out.Close()
	if err != nil {
		return err
	}
	if cerr != nil {
		return cerr
	}
	if n > limit {
		return ErrFileTooLarge
	}
	return nil
}

func inspectSQLiteCopy(ctx context.Context, copyPath string) (*Preview, error) {
	if err := checkCtx(ctx); err != nil {
		return nil, err
	}
	db, err := sqlite.Open(ctx, copyPath, sqlite.OpenOptions{
		ReadOnly:    true,
		BusyTimeout: time.Second,
	})
	if err != nil {
		return nil, err
	}
	defer db.Close()

	// 强制叠加 PRAGMA query_only=ON，双重确保绝对只读。
	if _, err := db.Execute(ctx, "PRAGMA query_only = ON"); err != nil {
		return nil, err
	}

	// 查询所有用户表和视图（多查 1 条判断是否存在超过 64 张的截断）。
	const listSQL = `SELECT name, type FROM sqlite_master WHERE type IN ('table','view') AND name NOT LIKE 'sqlite_%' ORDER BY name LIMIT 65`
	listRows, err := db.Query(ctx, listSQL)
	if err != nil {
		return nil, err
	}

	type relMeta struct {
		name string
		kind string
	}
	rels := make([]relMeta, 0, len(listRows.Values))
	for _, r := range listRows.Values {
		if len(r) < 2 {
			continue
		}
		name, _ := r[0].(string)
		kind, _ := r[1].(string)
		if strings.TrimSpace(name) == "" {
			continue
		}
		rels = append(rels, relMeta{name: name, kind: kind})
	}

	truncatedTables := false
	totalTables := len(rels)
	if len(rels) > MaxSQLiteTables {
		truncatedTables = true
		rels = rels[:MaxSQLiteTables]
		// 轻量统计总表数以便提示精确数量。
		if cntRows, cerr := db.Query(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type IN ('table','view') AND name NOT LIKE 'sqlite_%'`); cerr == nil && len(cntRows.Values) > 0 && len(cntRows.Values[0]) > 0 {
			if n, ok := asInt64(cntRows.Values[0][0]); ok && int(n) > totalTables {
				totalTables = int(n)
			}
		}
	}

	tables := make([]GridTable, 0, len(rels))
	outBytes := 0
	for _, rel := range rels {
		if err := checkCtx(ctx); err != nil {
			return nil, err
		}
		tbl, used, err := querySQLiteRelation(ctx, db, rel.name, rel.kind, MaxOutputBytes-outBytes)
		if err != nil {
			return nil, err
		}
		outBytes += used
		if outBytes > MaxOutputBytes {
			return nil, ErrOutputTooLarge
		}
		tables = append(tables, tbl)
	}

	return &Preview{
		Kind:            KindGrid,
		Tables:          tables,
		TotalTables:     totalTables,
		TruncatedTables: truncatedTables,
	}, nil
}

func querySQLiteRelation(ctx context.Context, db *sqlite.DB, name, kind string, budgetBytes int) (GridTable, int, error) {
	quoted := quoteSQLiteIdent(name)
	sqlText := fmt.Sprintf("SELECT * FROM %s LIMIT %d", quoted, MaxRows+1)
	res, err := db.Query(ctx, sqlText)
	if err != nil {
		return GridTable{}, 0, err
	}

	totalCols := len(res.Columns)
	shownCols := totalCols
	truncatedCols := false
	if shownCols > MaxCols {
		shownCols = MaxCols
		truncatedCols = true
	}
	headers := make([]string, shownCols)
	copy(headers, res.Columns[:shownCols])

	rawCount := len(res.Values)
	truncatedRows := rawCount > MaxRows
	shownRows := rawCount
	if shownRows > MaxRows {
		shownRows = MaxRows
	}

	rows := make([][]Cell, shownRows)
	rowNums := make([]int, shownRows)
	bytesUsed := len(name) + 64
	for _, h := range headers {
		bytesUsed += len(h) + 8
	}

	for rIdx := 0; rIdx < shownRows; rIdx++ {
		if rIdx&255 == 0 {
			if err := checkCtx(ctx); err != nil {
				return GridTable{}, bytesUsed, err
			}
		}
		src := res.Values[rIdx]
		row := make([]Cell, shownCols)
		for cIdx := 0; cIdx < shownCols && cIdx < len(src); cIdx++ {
			cell := formatSQLiteValue(src[cIdx])
			row[cIdx] = cell
			bytesUsed += len(cell.Text) + 4
		}
		if bytesUsed > budgetBytes {
			return GridTable{}, bytesUsed, ErrOutputTooLarge
		}
		rows[rIdx] = row
		rowNums[rIdx] = rIdx + 1
	}

	totalRows := shownRows
	if kind == "table" {
		if cntRes, cerr := db.Query(ctx, fmt.Sprintf("SELECT COUNT(*) FROM %s", quoted)); cerr == nil && len(cntRes.Values) > 0 && len(cntRes.Values[0]) > 0 {
			if n, ok := asInt64(cntRes.Values[0][0]); ok && int(n) >= shownRows {
				totalRows = int(n)
			}
		} else if errors.Is(cerr, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return GridTable{}, bytesUsed, ErrParseTimeout
		}
	} else {
		// 视图直接取 len(rows)，不额外执行全表 COUNT(*) 避免代价高昂或递归视图再次展开。
		totalRows = shownRows
		if truncatedRows {
			totalRows = rawCount
		}
	}

	return GridTable{
		Name:           name,
		Kind:           kind,
		Headers:        headers,
		ShowRowNumbers: true,
		RowNumbers:     rowNums,
		Rows:           rows,
		TotalRows:      totalRows,
		TotalCols:      totalCols,
		TruncatedRows:  totalRows > shownRows || truncatedRows,
		TruncatedCols:  truncatedCols,
	}, bytesUsed, nil
}

func quoteSQLiteIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

func formatSQLiteValue(v any) Cell {
	switch x := v.(type) {
	case nil:
		return Cell{Text: "NULL", Null: true}
	case int64:
		return Cell{Text: strconv.FormatInt(x, 10), Numeric: true}
	case float64:
		return Cell{Text: formatFloatClean(x), Numeric: true}
	case string:
		return Cell{Text: x}
	case []byte:
		return Cell{Text: fmt.Sprintf("[%d 字节]", len(x))}
	default:
		return Cell{Text: fmt.Sprint(x)}
	}
}

func asInt64(v any) (int64, bool) {
	switch x := v.(type) {
	case int64:
		return x, true
	case float64:
		return int64(x), true
	case int:
		return int64(x), true
	default:
		return 0, false
	}
}
