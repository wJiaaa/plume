// provider_compactions.go 实现环境卡片页脚「压缩记录」（compactions）分节提供器，纯展示当前会话压缩次数统计。
package registry

import (
	"plume/internal/app/state/environment"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/table"
)

type compactionsProvider struct{}

// NewCompactionsProvider 返回环境卡片页脚「压缩记录」分节提供器（PlaceFoot, Order 10）。
func NewCompactionsProvider() SectionProvider { return compactionsProvider{} }

func (compactionsProvider) ID() environment.SectionID { return SectionCompactions }
func (compactionsProvider) Place() environment.Place  { return environment.PlaceFoot }
func (compactionsProvider) Order() int                { return 10 }
func (compactionsProvider) Title(ctx ProviderContext) string {
	return ctx.Messages.EnvRegSectionCompactions()
}

// Attention 始终返回空字符串：历史压缩记录不点亮顶栏 attention。
func (compactionsProvider) Attention(ProviderContext) string { return "" }

func (compactionsProvider) Build(ctx ProviderContext) environment.SectionSnapshot {
	snap := environment.SectionSnapshot{
		ID:        SectionCompactions,
		Place:     environment.PlaceFoot,
		Order:     10,
		Label:     ctx.Messages.EnvRegSectionCompactions(),
		ItemCount: ctx.CompactionCount,
	}
	if ctx.CompactionCount <= 0 {
		return snap
	}
	snap.Label = untrackedSay(locales.EnvRegSectionCompactions)
	snap.HasContent = true
	snap.Render = func() {
		table.EnvironmentRow(table.EnvironmentRowSpec{
			Key:   "env-compactions-row",
			Icon:  ctx.icons().Compactions,
			Title: locales.EnvRegCompactionCount(ctx.CompactionCount),
		})
	}
	return snap
}
