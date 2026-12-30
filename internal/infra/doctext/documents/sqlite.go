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
	"plume/internal/infra/doctext/documents/ooxml"
)

const (
	sqlitePageSize     = 200
	sqliteMaxTextRunes = 4096
)

var sqliteMagic = []byte("SQLite format 3\x00")

func parseSQLiteFile(ctx context.Context, srcPath string) (*Preview, error) {
	if err := ooxml.CheckCtx(ctx); err != nil {
		return nil, err
	}
	tmpDir, err := os.MkdirTemp("", "plume-doc-sqlite-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)

	dstPath := filepath.Join(tmpDir, "preview.sqlite")
	if err := copyFileLimited(srcPath, dstPath, MaxFileBytes, false); err != nil {
		return nil, err
	}
	// 如原库处于 WAL 模式且存在伴随 -wal / -shm 普通非软链文件，一并只读复制到临时目录以便读取未 checkpoint 数据，绝不触碰原库。
	for _, suffix := range []string{"-wal", "-shm"} {
		sideSrc := srcPath + suffix
		if info, statErr := os.Lstat(sideSrc); statErr == nil && info.Mode()&os.ModeSymlink == 0 && info.Mode().IsRegular() && info.Size() <= MaxFileBytes {
			_ = copyFileLimited(sideSrc, dstPath+suffix, MaxFileBytes, true)
		}
	}
	return inspectSQLiteCopy(ctx, dstPath)
}

func parseSQLiteBytes(ctx context.Context, _ string, raw []byte) (*Preview, error) {
	if err := ooxml.CheckCtx(ctx); err != nil {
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

func copyFileLimited(src, dst string, limit int64, rejectSymlink bool) error {
	if rejectSymlink {
		linfo, err := os.Lstat(src)
		if err != nil || linfo.Mode()&os.ModeSymlink != 0 || !linfo.Mode().IsRegular() {
			return errors.New("拒绝拷贝符号链接或非常规伴随文件")
		}
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if fInfo, serr := in.Stat(); serr != nil || !fInfo.Mode().IsRegular() {
		return errors.New("仅允许拷贝常规本地文件")
	}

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
	if err := ooxml.CheckCtx(ctx); err != nil {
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

	// 强制叠加只读与安全校验 PRAGMA，禁止不可信 schema 函数并校验畸形 B-tree cell 尺寸。
	for _, pragma := range []string{
		"PRAGMA query_only = ON",
		"PRAGMA trusted_schema = OFF",
		"PRAGMA cell_size_check = ON",
	} {
		if _, err := db.Execute(ctx, pragma); err != nil {
			return nil, err
		}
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
		if err := ooxml.CheckCtx(ctx); err != nil {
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
	allCols, err := listSQLiteRelationColumns(ctx, db, quoted)
	if err != nil {
		return GridTable{}, 0, err
	}

	totalCols := len(allCols)
	shownCols := totalCols
	truncatedCols := false
	if shownCols > MaxCols {
		shownCols = MaxCols
		truncatedCols = true
	}
	headers := make([]string, shownCols)
	copy(headers, allCols[:shownCols])

	bytesUsed := len(name) + 64
	for _, h := range headers {
		bytesUsed += len(h) + 8
	}
	if bytesUsed > budgetBytes {
		return GridTable{}, bytesUsed, ErrOutputTooLarge
	}

	var (
		rows          [][]Cell
		rowNums       []int
		truncatedRows bool
	)
	if shownCols > 0 {
		selectList := buildSafeSQLiteSelectList(headers)
		for offset := 0; len(rows) < MaxRows; offset += sqlitePageSize {
			if err := ooxml.CheckCtx(ctx); err != nil {
				return GridTable{}, bytesUsed, err
			}
			remain := MaxRows - len(rows)
			pageLimit := sqlitePageSize
			if remain <= sqlitePageSize {
				pageLimit = remain + 1
			}
			sqlText := fmt.Sprintf("SELECT %s FROM %s LIMIT %d OFFSET %d", selectList, quoted, pageLimit, offset)
			res, qerr := db.Query(ctx, sqlText)
			if qerr != nil {
				return GridTable{}, bytesUsed, qerr
			}
			if len(res.Values) == 0 {
				break
			}
			for _, src := range res.Values {
				if len(rows) >= MaxRows {
					truncatedRows = true
					break
				}
				row := make([]Cell, shownCols)
				for cIdx := 0; cIdx < shownCols && cIdx < len(src); cIdx++ {
					cell := formatSQLiteValue(src[cIdx])
					row[cIdx] = cell
					bytesUsed += len(cell.Text) + 4
				}
				if bytesUsed > budgetBytes {
					return GridTable{}, bytesUsed, ErrOutputTooLarge
				}
				rows = append(rows, row)
				rowNums = append(rowNums, len(rows))
			}
			if truncatedRows || len(res.Values) < pageLimit {
				break
			}
		}
	}

	shownRows := len(rows)
	totalRows := shownRows
	if kind == "table" {
		if cntRes, cerr := db.Query(ctx, fmt.Sprintf("SELECT COUNT(*) FROM %s", quoted)); cerr == nil && len(cntRes.Values) > 0 && len(cntRes.Values[0]) > 0 {
			if n, ok := asInt64(cntRes.Values[0][0]); ok && int(n) >= shownRows {
				totalRows = int(n)
			}
		} else if errors.Is(cerr, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return GridTable{}, bytesUsed, ErrParseTimeout
		}
	} else if truncatedRows {
		// 视图不额外执行全表 COUNT(*) 避免代价高昂或递归视图再次展开，至少标明大于 MaxRows。
		totalRows = shownRows + 1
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

func listSQLiteRelationColumns(ctx context.Context, db *sqlite.DB, quoted string) ([]string, error) {
	infoRes, err := db.Query(ctx, fmt.Sprintf("PRAGMA table_info(%s)", quoted))
	if err == nil && len(infoRes.Values) > 0 {
		cols := make([]string, 0, len(infoRes.Values))
		for _, r := range infoRes.Values {
			if len(r) >= 2 {
				if colName, ok := r[1].(string); ok && colName != "" {
					cols = append(cols, colName)
				}
			}
		}
		if len(cols) > 0 {
			return cols, nil
		}
	}
	// 兜底查询 0 行元数据（不拉取任何大字段/zeroblob）。
	emptyRes, err := db.Query(ctx, fmt.Sprintf("SELECT * FROM %s WHERE 0", quoted))
	if err != nil {
		return nil, err
	}
	return emptyRes.Columns, nil
}

func buildSafeSQLiteSelectList(cols []string) string {
	exprs := make([]string, len(cols))
	for i, c := range cols {
		q := quoteSQLiteIdent(c)
		// 在 SQL 层直接把 BLOB/zeroblob 转为字节数摘要并截断超长 TEXT，杜绝超大列值进入结果集触发 OOM。
		exprs[i] = fmt.Sprintf(
			"CASE WHEN typeof(%s)='blob' THEN '[' || length(%s) || ' 字节]' WHEN typeof(%s)='text' AND length(%s)>%d THEN substr(%s,1,%d) || '…' ELSE %s END AS %s",
			q, q, q, q, sqliteMaxTextRunes, q, sqliteMaxTextRunes, q, q,
		)
	}
	return strings.Join(exprs, ", ")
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
		return Cell{Text: ooxml.FormatFloatClean(x), Numeric: true}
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
