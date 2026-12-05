// Package documents 提供纯 Go 零 cgo 的办公文档（Word / Excel / PPT / ODF）与 SQLite 只读预览解析内核。
// 本包属于 L1 纯领域层，零 GUI 依赖，兼容 CGO_ENABLED=0 与 Windows 交叉编译，并实施 64 MiB、5s 超时与输出预算硬门卫。
//
// doc.go 定义插件标识、硬性限流常量、统一错误语义及结构化预览输出模型。
package documents

import (
	"context"
	"errors"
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
