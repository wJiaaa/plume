// symbols_types.go 定义符号种类枚举、符号条目、工作区索引统计、查询参数与返回结构。
package symbols

import (
	"strings"
	"time"
)

// Clock 抽象时间源，测试中可注入可控时钟以瞬时验证 10 分钟缓存过期。
type Clock func() time.Time

// SymbolKind 标识代码符号的语义类别。
type SymbolKind string

const (
	KindFunc      SymbolKind = "func"
	KindMethod    SymbolKind = "method"
	KindClass     SymbolKind = "class"
	KindStruct    SymbolKind = "struct"
	KindInterface SymbolKind = "interface"
	KindType      SymbolKind = "type"
	KindEnum      SymbolKind = "enum"
	KindConst     SymbolKind = "const"
	KindVar       SymbolKind = "var"
	KindTrait     SymbolKind = "trait"
	KindModule    SymbolKind = "module"
	KindTable     SymbolKind = "table"
)

// NormalizeKind 规范化用户或模型传入的符号类别别名（如 function -> func、constant -> const）。
func NormalizeKind(raw string) SymbolKind {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "all":
		return ""
	case "func", "function", "fn", "def", "fun", "procedure":
		return KindFunc
	case "method", "member":
		return KindMethod
	case "class", "record", "object", "actor":
		return KindClass
	case "struct", "union":
		return KindStruct
	case "interface", "protocol":
		return KindInterface
	case "type", "typealias", "typedef", "alias":
		return KindType
	case "enum":
		return KindEnum
	case "const", "constant", "macro", "define":
		return KindConst
	case "var", "variable", "let", "val":
		return KindVar
	case "trait", "mixin", "impl", "extension":
		return KindTrait
	case "module", "mod", "namespace", "package":
		return KindModule
	case "table", "view", "index", "trigger":
		return KindTable
	default:
		return SymbolKind(strings.ToLower(strings.TrimSpace(raw)))
	}
}

// Symbol 表示从源码文件中提取出的一条定义符号。
type Symbol struct {
	Name      string     `json:"name"`
	Kind      SymbolKind `json:"kind"`
	Language  string     `json:"language"`
	File      string     `json:"file"` // 相对工作区根目录的 POSIX 路径
	Line      int        `json:"line"` // 1-based 行号
	Container string     `json:"container,omitempty"`
	Signature string     `json:"signature,omitempty"`
}

// IndexStats 汇总单个工作区索引构建的统计指标与语言分布。
type IndexStats struct {
	WorkspaceRoot string         `json:"workspaceRoot"`
	FileCount     int            `json:"fileCount"`
	SkippedLarge  int            `json:"skippedLarge"`
	SkippedBinary int            `json:"skippedBinary"`
	SymbolCount   int            `json:"symbolCount"`
	IndexBytes    int64          `json:"indexBytes"`
	Truncated     bool           `json:"truncated"`
	BuiltAt       time.Time      `json:"builtAt"`
	BuildDuration time.Duration  `json:"buildDuration"`
	ByLanguage    map[string]int `json:"byLanguage"`
	CacheHit      bool           `json:"cacheHit"`
}

// Clone 深拷贝统计信息，避免调用方修改 ByLanguage map 引发并发竞态。
func (s IndexStats) Clone() IndexStats {
	out := s
	if s.ByLanguage != nil {
		out.ByLanguage = make(map[string]int, len(s.ByLanguage))
		for k, v := range s.ByLanguage {
			out.ByLanguage[k] = v
		}
	}
	return out
}

// WorkspaceIndex 保存单个工作区的完整符号快照与统计信息。
type WorkspaceIndex struct {
	Root    string
	Symbols []Symbol
	Stats   IndexStats
}

// QueryOptions 控制符号检索与过滤行为。
type QueryOptions struct {
	Query       string // 查询符号名（支持精确、前缀、驼峰缩写、子串与子序列模糊匹配）
	Exact       bool   // 仅匹配完全相等（忽略大小写）
	Language    string // 按语言过滤（如 "go"、"ts"、"python"）
	Kind        string // 按类型过滤（如 "func"、"class"、"type"、"method"、"const"）
	PathPrefix  string // 按相对文件路径前缀过滤
	Limit       int    // 返回上限，默认 DefaultSearchLimit，最大 MaxSearchLimit
	Interactive bool   // 为 true 表示设置页「试搜」，强制要求 Query ≥ 2 字符
}

// SearchHit 表示单条带相关性分值的命中符号。
type SearchHit struct {
	Symbol Symbol
	Rank   int // 越小越相关：0 精确相等 .. 5 模糊子序列
}

// SearchResult 汇总一次符号检索的命中列表与索引上下文。
type SearchResult struct {
	Query        string
	Hits         []SearchHit
	TotalMatches int
	Truncated    bool // 工作区索引本身是否触及 40000 符号上限
	Stats        IndexStats
}
