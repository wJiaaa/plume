// model.go 定义办公文档与 SQLite 只读预览共享的数据模型、配额上限、安全错误与表格列标归整辅助。
package ooxml

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
)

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

	nowFunc = time.Now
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
	Text         string
	Numeric      bool
	Null         bool
	MergeCols    int // 跨几列；不跨列为 0
	MergeRows    int // 跨几行（只数显示出来的行）；不跨行为 0
	MergeCovered bool
	MergeRange   string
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

// WithParseTimeout 为单次只读解析施加不超过 ParseTimeout 的硬截止时间。
func WithParseTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	if dl, ok := ctx.Deadline(); ok && dl.Sub(nowFunc()) < ParseTimeout {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, ParseTimeout)
}

// CheckCtx 在流式解析检查点校验上下文是否超时或被取消。
func CheckCtx(ctx context.Context) error {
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

// EstimatePreviewBytes 估算单份 Preview 输出占用的近似内存字节数，用于 MaxOutputBytes 门卫校验。
func EstimatePreviewBytes(p *Preview) int {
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

// ColumnLabel 将 0-based 列号转换为 Excel 标准字母列标（0->A, 25->Z, 26->AA, 63->BL）。
func ColumnLabel(col int) string {
	if col < 0 {
		return ""
	}
	var buf [8]byte
	pos := len(buf)
	n := col + 1
	for n > 0 && pos > 0 {
		n--
		pos--
		buf[pos] = byte('A' + (n % 26))
		n /= 26
	}
	return string(buf[pos:])
}

// SheetHeaders 生成从 A 开始的 count 个电子表格列标切片。
func SheetHeaders(count int) []string {
	if count <= 0 {
		return nil
	}
	if count > MaxCols {
		count = MaxCols
	}
	headers := make([]string, count)
	for i := 0; i < count; i++ {
		headers[i] = ColumnLabel(i)
	}
	return headers
}

// ParseCellRef 解析 Excel 单元格坐标（如 "C12"），返回 0-based 列号和 1-based 行号。
func ParseCellRef(ref string) (col int, row int, ok bool) {
	colVal := 0
	seenCol := false
	i := 0
	for i < len(ref) {
		ch := ref[i]
		if ch >= 'A' && ch <= 'Z' {
			colVal = colVal*26 + int(ch-'A'+1)
			seenCol = true
			i++
		} else if ch >= 'a' && ch <= 'z' {
			colVal = colVal*26 + int(ch-'a'+1)
			seenCol = true
			i++
		} else {
			break
		}
		if colVal > 16384 {
			return -1, 0, false
		}
	}
	if !seenCol {
		return -1, 0, false
	}
	if i < len(ref) {
		if r, err := strconv.Atoi(ref[i:]); err == nil && r > 0 {
			row = r
		}
	}
	return colVal - 1, row, true
}

// FormatFloatClean 将电子表格浮点数格式化为紧凑可读字符串。
func FormatFloatClean(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// FinalizeGridTable 按实际出现的最大列数对齐每行长度并生成 A..BL 表头。
func FinalizeGridTable(name string, rows [][]Cell, rowNums []int, maxColSeen, totalRows int) GridTable {
	totalCols := maxColSeen
	if totalCols < 1 && len(rows) > 0 {
		totalCols = 1
	}
	shownCols := totalCols
	truncatedCols := false
	if shownCols > MaxCols {
		shownCols = MaxCols
		truncatedCols = true
	}
	for i := range rows {
		if len(rows[i]) < shownCols {
			padded := make([]Cell, shownCols)
			copy(padded, rows[i])
			rows[i] = padded
		} else if len(rows[i]) > shownCols {
			rows[i] = rows[i][:shownCols]
		}
	}
	if totalRows < len(rows) {
		totalRows = len(rows)
	}
	return GridTable{
		Name:           name,
		Kind:           "sheet",
		Headers:        SheetHeaders(shownCols),
		ShowRowNumbers: true,
		RowNumbers:     rowNums,
		Rows:           rows,
		TotalRows:      totalRows,
		TotalCols:      totalCols,
		TruncatedRows:  totalRows > len(rows),
		TruncatedCols:  truncatedCols,
	}
}
