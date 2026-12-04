// Package symbols 实现 Plume Phase 6（P6-06）多语言正则代码符号索引器、
// `.gitignore` 分层扫描、10 分钟工作区内存缓存、UI 试搜（≥ 2 字符）与 `symbol` 工具查询引擎。
//
// 规格要点：
//   - 内置 19 种语言正则规则（Go、TypeScript/TSX、JavaScript/JSX、Python、Rust、Java、Kotlin、
//     C、C++、C#、Swift、Ruby、PHP、Scala、Dart、Lua、Shell/Bash、SQL、Vue/Svelte）；
//   - 遵守 `.gitignore` 与默认忽略目录，跳过 > 800KB 文件与二进制文件，总符号硬上限 ≤ 40000；
//   - 按工作区路径缓存 10 分钟（可注入 Clock 确定性测试），支持手动强制重建与完整统计信息；
//   - 纯 Go 标准库实现：零 GUI 依赖、零 cgo、零第三方依赖。
package symbols

import (
	"errors"
	"time"
)

const (
	// MaxFileBytes 单文件最大索引字节数（800KB），超出直接跳过。
	MaxFileBytes int64 = 800 * 1024
	// MaxSymbols 单个工作区符号索引硬上限（40000），到达后停止追加并标记 Truncated。
	MaxSymbols = 40_000
	// DefaultCacheTTL 工作区索引默认内存缓存有效期（10 分钟）。
	DefaultCacheTTL = 10 * time.Minute
	// MinInteractiveQueryRunes UI「试搜」要求的最小查询字符数（2 个 rune）。
	MinInteractiveQueryRunes = 2
	// DefaultSearchLimit 未指定 Limit 时的默认最大返回条数。
	DefaultSearchLimit = 50
	// MaxSearchLimit 单次查询最多返回的符号条数。
	MaxSearchLimit = 200
	// ToolName 暴露给 Agent 的符号查询工具名称。
	ToolName = "symbol"
)

var (
	// ErrWorkspaceRequired 表示未提供有效的工作区根目录路径。
	ErrWorkspaceRequired = errors.New("symbols: workspace root directory is required")
	// ErrQueryTooShort 表示 UI 试搜查询长度不足 2 个字符。
	ErrQueryTooShort = errors.New("symbols: interactive search query must be at least 2 characters")
	// ErrEmptyQuery 表示未提供查询词且未指定任何过滤条件。
	ErrEmptyQuery = errors.New("symbols: query or filter is required")
)
