// types.go 定义 @ 提及聚合器的查询上下文、原生角色/文件与外部插件提供者契约、分节结果及纯值匹配工具。
package mentions

import (
	"context"
	"path/filepath"
	"strings"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
)

// SectionKind 标识 @ 提及补全列表中的分区来源类型。
type SectionKind string

const (
	// SectionSubagents 表示原生子智能体角色分区（始终排在最前）。
	SectionSubagents SectionKind = "subagents"
	// SectionFiles 表示本体工作区文件与目录分区（紧随原生角色之后）。
	SectionFiles SectionKind = "files"
	// SectionExternal 表示外部插件 UISlotMentions 贡献的分区（排在原生项之后，按目录序分节）。
	SectionExternal SectionKind = "external"
)

// Query 描述一次 @ 提及聚合查询的纯值上下文。
type Query struct {
	PaneID    string
	SessionID string
	CWD       string
	Query     string
	Locale    string
	Limit     int
}

// FileCandidate 描述本体工作区扫描得到的单个文件或目录候选条目。
type FileCandidate struct {
	Rel     string
	Abs     string
	IsDir   bool
	Touched bool
}

// ExternalProvider 描述单个外部插件 UISlotMentions 提及提供者及其目录排序权重。
// 多个外部插件严格按 (Order, PluginID) 升序分节展示，不互相混排。
type ExternalProvider struct {
	PluginID string
	Title    string
	Order    int
	Query    func(ctx context.Context, q Query) ([]stateplugins.MentionItem, error)
}

// Section 描述聚合结果中归属同一来源分区的一组 @ 提及候选项。
type Section struct {
	Key      string
	Title    string
	Kind     SectionKind
	PluginID string
	Order    int
	Items    []pane.AcItem
}

// Result 汇总一次 @ 提及聚合查询的分节视图、统一展平条目切片与外部异步加载标记。
type Result struct {
	Sections        []Section
	Items           []pane.AcItem
	ExternalPending bool
}

// ExternalSnapshotFunc 描述可选的同步外部提及快照读取回调（兼容宿主已有缓存门面）。
type ExternalSnapshotFunc func(req stateplugins.MentionQuery, m locales.Messages) []stateplugins.MentionItem

// MatchScore 计算查询词对目标路径/标题的相关性得分（精确 > 基名前缀 > 全串前缀 > 基名包含 > 全串包含 > 子序列）。
func MatchScore(query, target string) (int, bool) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return 1, true
	}
	t := strings.ToLower(target)
	base := filepath.Base(t)
	switch {
	case base == q || t == q:
		return 100, true
	case strings.HasPrefix(base, q):
		return 80, true
	case strings.HasPrefix(t, q):
		return 70, true
	case strings.Contains(base, q):
		return 50, true
	case strings.Contains(t, q):
		return 30, true
	default:
		qRunes := []rune(q)
		qi := 0
		for _, r := range t {
			if r == qRunes[qi] {
				qi++
				if qi == len(qRunes) {
					return 15, true
				}
			}
		}
		return 0, false
	}
}
