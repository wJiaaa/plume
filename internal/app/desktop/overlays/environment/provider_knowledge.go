// provider_knowledge.go 实现环境卡片页头「规范」与「记忆」两行入口（knowledge 分节），点击分别打开对应弹窗。
package registry

import (
	"plume/internal/app/state/environment"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/icons"
)

type knowledgeProvider struct{}

// NewKnowledgeProvider 返回环境卡片页头「规范与记忆」分节提供器（PlaceHead, Order 20）。
func NewKnowledgeProvider() SectionProvider { return knowledgeProvider{} }

func (knowledgeProvider) ID() environment.SectionID { return SectionKnowledge }
func (knowledgeProvider) Place() environment.Place  { return environment.PlaceHead }
func (knowledgeProvider) Order() int                { return 20 }
func (knowledgeProvider) Title(ctx ProviderContext) string {
	return ctx.Messages.EnvRegSectionKnowledge()
}

// Attention 始终返回空字符串：规范与记忆只是入口，不点亮顶栏提醒。
func (knowledgeProvider) Attention(ProviderContext) string { return "" }

func (knowledgeProvider) Build(ctx ProviderContext) environment.SectionSnapshot {
	snap := environment.SectionSnapshot{
		ID:    SectionKnowledge,
		Place: environment.PlaceHead,
		Order: 20,
		Label: ctx.Messages.EnvRegSectionKnowledge(),
	}
	if ctx.OnOpenRules == nil && ctx.OnOpenMemory == nil {
		return snap
	}
	snap.HasContent = true
	snap.Render = func() {
		if ctx.OnOpenRules != nil {
			table.EnvironmentRow(table.EnvironmentRowSpec{
				Key: "env-knowledge-rules", Icon: icons.FileText, Title: locales.EnvRegRowRules(), OnClick: ctx.OnOpenRules,
			})
		}
		if ctx.OnOpenMemory != nil {
			table.EnvironmentRow(table.EnvironmentRowSpec{
				Key: "env-knowledge-memory", Icon: icons.Brain, Title: locales.EnvRegRowMemory(), OnClick: ctx.OnOpenMemory,
			})
		}
	}
	return snap
}
