// provider_compactions.go 实现环境卡片页脚「压缩记录」（compactions）分节提供器，点击后跳转调用轨迹面板。
package registry

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/environment"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/theme"
)

type compactionsProvider struct{}

// NewCompactionsProvider 返回环境卡片页脚「压缩记录」分节提供器（PlaceFoot, Order 10）。
func NewCompactionsProvider() SectionProvider { return compactionsProvider{} }

func (compactionsProvider) ID() environment.SectionID { return SectionCompactions }
func (compactionsProvider) Place() environment.Place  { return environment.PlaceFoot }
func (compactionsProvider) Order() int                { return 10 }
func (compactionsProvider) Title(ctx ProviderContext) string {
	return ctx.labels().SectionCompactions
}

// Attention 始终返回空字符串：历史压缩记录不点亮顶栏 attention。
func (compactionsProvider) Attention(ProviderContext) string { return "" }

func (compactionsProvider) Build(c *ui.Context, p theme.Palette, ctx ProviderContext) environment.SectionSnapshot {
	lbl := ctx.labels()
	snap := environment.SectionSnapshot{
		ID:        SectionCompactions,
		Place:     environment.PlaceFoot,
		Order:     10,
		Label:     lbl.SectionCompactions,
		ItemCount: ctx.CompactionCount,
	}
	if ctx.CompactionCount <= 0 {
		return snap
	}
	snap.HasContent = true
	snap.Render = func(c *ui.Context, p theme.Palette) {
		var onClick func()
		if ctx.OnOpenTrace != nil {
			sid := ctx.Host.SessionID
			onClick = func() { ctx.OnOpenTrace(sid) }
		}
		table.EnvironmentRow(c, p, table.EnvironmentRowSpec{
			Key:     "env-compactions-row",
			Icon:    ctx.icons().Compactions,
			Title:   lbl.CompactionCount(ctx.CompactionCount),
			OnClick: onClick,
		})
	}
	return snap
}
