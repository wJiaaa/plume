// router.go 实现支持后缀判定与 ParseFile / ParseBytes 统一入口，强制施加 64 MiB、5s 超时与输出预算门卫。
package documents

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var (
	spreadsheetExts = map[string]bool{
		".xlsx": true, ".xlsm": true, ".xltx": true, ".xltm": true,
		".xlsb": true, ".xls": true, ".ods": true,
	}
	sqliteExts = map[string]bool{
		".sqlite": true, ".sqlite3": true, ".db": true,
	}
	wordExts = map[string]bool{
		".docx": true, ".docm": true, ".dotx": true, ".dotm": true,
	}
	presentationExts = map[string]bool{
		".pptx": true, ".pptm": true, ".ppsx": true, ".ppsm": true,
		".potx": true, ".potm": true,
	}
)

func normalizeExt(ext string) string {
	e := strings.ToLower(strings.TrimSpace(ext))
	if e != "" && !strings.HasPrefix(e, ".") {
		e = "." + e
	}
	return e
}

// IsSpreadsheetExt 判断扩展名是否属于支持的电子表格格式。
func IsSpreadsheetExt(ext string) bool { return spreadsheetExts[normalizeExt(ext)] }

// IsSQLiteExt 判断扩展名是否属于支持的 SQLite 数据库格式。
func IsSQLiteExt(ext string) bool { return sqliteExts[normalizeExt(ext)] }

// IsWordExt 判断扩展名是否属于支持的 Word OOXML 格式。
func IsWordExt(ext string) bool { return wordExts[normalizeExt(ext)] }

// IsPresentationExt 判断扩展名是否属于支持的 PowerPoint OOXML 格式。
func IsPresentationExt(ext string) bool { return presentationExts[normalizeExt(ext)] }

// IsSupportedExt 判断扩展名是否应路由至办公文档 / SQLite 只读预览器。
func IsSupportedExt(ext string) bool {
	e := normalizeExt(ext)
	return spreadsheetExts[e] || sqliteExts[e] || wordExts[e] || presentationExts[e]
}

// KindForExt 返回扩展名对应的预览渲染模式；不支持时返回 0。
func KindForExt(ext string) Kind {
	e := normalizeExt(ext)
	switch {
	case spreadsheetExts[e] || sqliteExts[e]:
		return KindGrid
	case wordExts[e] || presentationExts[e]:
		return KindHTML
	default:
		return 0
	}
}

func withParseTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	if dl, ok := ctx.Deadline(); ok && dl.Sub(nowFunc()) < ParseTimeout {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, ParseTimeout)
}

// ParseFile 从本地只读路径解析办公文档或 SQLite 数据库，强制执行 64 MiB 与 5s 超时门卫。
func ParseFile(ctx context.Context, path string) (*Preview, error) {
	pctx, cancel := withParseTimeout(ctx)
	defer cancel()

	clean := filepath.Clean(strings.TrimSpace(path))
	ext := normalizeExt(filepath.Ext(clean))
	if !IsSupportedExt(ext) {
		return nil, ErrUnsupportedFormat
	}

	f, err := os.Open(clean)
	if err != nil {
		return nil, WrapError(err)
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, WrapError(err)
	}
	if info.IsDir() {
		return nil, WrapError(errors.New("目标是目录，无法作为文档预览"))
	}
	if !info.Mode().IsRegular() {
		return nil, WrapError(errors.New("仅支持预览常规本地文件"))
	}
	if info.Size() > MaxFileBytes {
		return nil, ErrFileTooLarge
	}

	if IsSQLiteExt(ext) {
		prev, err := parseSQLiteFile(pctx, clean)
		return finalizePreview(pctx, prev, ext, filepath.Base(clean), err)
	}

	raw, err := io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
	if err != nil {
		return nil, WrapError(err)
	}
	if len(raw) > MaxFileBytes {
		return nil, ErrFileTooLarge
	}
	return parseBytesLocked(pctx, filepath.Base(clean), ext, raw)
}

// ParseBytes 从内存字节切片（如 MCP 内存只读文档源）解析文档，强制执行 64 MiB 与 5s 超时门卫。
func ParseBytes(ctx context.Context, name string, raw []byte) (*Preview, error) {
	pctx, cancel := withParseTimeout(ctx)
	defer cancel()

	base := filepath.Base(strings.TrimSpace(name))
	ext := normalizeExt(filepath.Ext(base))
	if !IsSupportedExt(ext) {
		return nil, ErrUnsupportedFormat
	}
	if len(raw) > MaxFileBytes {
		return nil, ErrFileTooLarge
	}
	if IsSQLiteExt(ext) {
		prev, err := parseSQLiteBytes(pctx, base, raw)
		return finalizePreview(pctx, prev, ext, base, err)
	}
	return parseBytesLocked(pctx, base, ext, raw)
}

func parseBytesLocked(ctx context.Context, name, ext string, raw []byte) (*Preview, error) {
	if err := checkCtx(ctx); err != nil {
		return nil, err
	}
	var (
		prev *Preview
		err  error
	)
	switch ext {
	case ".xlsx", ".xlsm", ".xltx", ".xltm":
		prev, err = parseXLSX(ctx, raw)
	case ".xlsb":
		prev, err = parseXLSB(ctx, raw)
	case ".ods":
		prev, err = parseODS(ctx, raw)
	case ".xls":
		prev, err = parseXLS(ctx, raw)
	case ".docx", ".docm", ".dotx", ".dotm":
		prev, err = parseWordHTML(ctx, name, raw)
	case ".pptx", ".pptm", ".ppsx", ".ppsm", ".potx", ".potm":
		prev, err = parsePPTHTML(ctx, name, raw)
	default:
		return nil, ErrUnsupportedFormat
	}
	return finalizePreview(ctx, prev, ext, name, err)
}

func finalizePreview(ctx context.Context, prev *Preview, ext, name string, err error) (*Preview, error) {
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, ErrParseTimeout
		}
		if errors.Is(err, context.Canceled) {
			return nil, err
		}
		return nil, WrapError(err)
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, ErrParseTimeout
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if prev == nil {
		return nil, WrapError(errors.New("未能读取到有效文档内容"))
	}
	prev.Format = ext
	prev.FileName = name
	if estimatePreviewBytes(prev) > MaxOutputBytes {
		return nil, ErrOutputTooLarge
	}
	return prev, nil
}

func checkCtx(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	select {
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return ErrParseTimeout
		}
		return ctx.Err()
	default:
		return nil
	}
}

func estimatePreviewBytes(p *Preview) int {
	if p == nil {
		return 0
	}
	total := len(p.HTML)
	for _, t := range p.Tables {
		total += len(t.Name) + 64
		for _, h := range t.Headers {
			total += len(h) + 8
		}
		for _, row := range t.Rows {
			for _, cell := range row {
				total += len(cell.Text) + 4
			}
		}
	}
	return total
}

const (
	// PluginID 为办公文档与 SQLite 只读预览内核的规范内置标识。
	PluginID = "plume.documents"

	// MaxFileBytes 限制单份允许进入解析管线的文档体积（64 MiB）。
	MaxFileBytes = 64 * 1024 * 1024
	// ParseTimeout 为单次文档或 SQLite 只读解析的硬超时上限（5 秒）。
	ParseTimeout = 5 * time.Second
	// MaxOutputBytes 限制渲染输出（HTML 或网格文本总量）的内存体积上限（12 MiB）。
	MaxOutputBytes = 12 * 1024 * 1024

	// MaxSheets 为电子表格类文档最多展示的工作表数量。
	MaxSheets = 32
	// MaxSQLiteTables 为 SQLite 数据库最多展示的表与视图数量。
	MaxSQLiteTables = 64
	// MaxRows 为单个工作表或数据库表最多载入的数据行数。
	MaxRows = 2000
	// MaxCols 为单个工作表或数据库表最多展示的列数（A..BL）。
	MaxCols = 64

	// ErrPrefix 为所有文档预览可读错误的统一前缀。
	ErrPrefix = "打不开这个文件："
	// MsgTooLarge 为单文件超过 64 MiB 时的固定错误文案。
	MsgTooLarge = "文档预览上限为 64 MiB"
	// MsgTimeout 为解析超过 5 秒被取消时的固定错误文案。
	MsgTimeout = "读取超过 5 秒，已停止"
	// MsgTooMuchOutput 为输出内容超过安全上限时的固定错误文案。
	MsgTooMuchOutput = "预览内容过多，请用默认应用打开"

	// StrictHTMLCSP 为 Word / PPT 静态只读预览 HTML 强制声明的内容安全策略。
	StrictHTMLCSP = "default-src 'none'; script-src 'none'; img-src data:; font-src data:; style-src 'unsafe-inline'"
)

var (
	// ErrFileTooLarge 表示输入文件超过 64 MiB 硬上限。
	ErrFileTooLarge = errors.New(ErrPrefix + MsgTooLarge)
	// ErrParseTimeout 表示解析超过 5 秒硬超时。
	ErrParseTimeout = errors.New(ErrPrefix + MsgTimeout)
	// ErrOutputTooLarge 表示解析产出的预览内容超过安全内存上限。
	ErrOutputTooLarge = errors.New(ErrPrefix + MsgTooMuchOutput)
	// ErrUnsupportedFormat 表示文件扩展名或二进制子变体不受只读预览支持。
	ErrUnsupportedFormat = errors.New(ErrPrefix + "不支持该文档格式")
)

// Kind 标识文档预览结果的载体类型：虚拟化数据网格或受限静态 HTML。
type Kind uint8

const (
	// KindGrid 表示使用 docgrid 渲染的电子表格或 SQLite 只读数据表。
	KindGrid Kind = iota + 1
	// KindHTML 表示使用无脚本受限 WebView 渲染的静态 Word / PPT 文档。
	KindHTML
)

// Cell 表示电子表格或 SQLite 结果集中的单个只读单元格。
type Cell struct {
	Text    string
	Numeric bool
	Null    bool
}

// GridTable 表示单个工作表、数据库表或数据库视图的结构化只读切片。
type GridTable struct {
	Name           string
	Kind           string // "sheet" | "table" | "view"
	Headers        []string
	ShowRowNumbers bool
	RowNumbers     []int // 1-based 原始行号（电子表格保留空行跳号；为空时按 1..N 递增）
	Rows           [][]Cell
	TotalRows      int
	TotalCols      int
	TruncatedRows  bool
	TruncatedCols  bool
}

// Preview 是统一只读文档解析器的不可变输出结果。
type Preview struct {
	Kind            Kind
	Format          string // 规范化小写后缀，如 ".xlsx" / ".sqlite" / ".docx"
	FileName        string
	Tables          []GridTable
	TotalTables     int
	TruncatedTables bool
	HTML            string
	SlideCount      int
	Warnings        []string
}

// WrapError 将任意底层错误归一化为带「打不开这个文件：」前缀的可读错误，避免重复拼接。
func WrapError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrFileTooLarge) || errors.Is(err, ErrParseTimeout) || errors.Is(err, ErrOutputTooLarge) {
		return err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return ErrParseTimeout
	}
	msg := strings.TrimSpace(err.Error())
	if msg == "" {
		return errors.New(ErrPrefix + "无法读取文件内容")
	}
	if strings.HasPrefix(msg, ErrPrefix) {
		return err
	}
	return errors.New(ErrPrefix + msg)
}
