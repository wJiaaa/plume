// provider_core.go 将 environment 5 个核心内建分节（系统打开、Git 分支、Git 操作、计划、引用）适配为标准 SectionProvider。
package registry

import (
	"plume/internal/app/state/environment"
)

type coreSectionProvider struct {
	id      environment.SectionID
	place   environment.Place
	order   int
	titleFn func(ctx ProviderContext) string
	buildFn func(ctx ProviderContext) environment.SectionSnapshot
}

func (c coreSectionProvider) ID() environment.SectionID { return c.id }
func (c coreSectionProvider) Place() environment.Place  { return c.place }
func (c coreSectionProvider) Order() int                { return c.order }
func (c coreSectionProvider) Title(ctx ProviderContext) string {
	if c.titleFn != nil {
		return c.titleFn(ctx)
	}
	return string(c.id)
}
func (c coreSectionProvider) Build(ctx ProviderContext) environment.SectionSnapshot {
	return c.buildFn(ctx)
}
func (c coreSectionProvider) Attention(ProviderContext) string { return "" }

// RegisterCoreProviders 向注册表登记核心内建系统打开、基础 Git、计划与引用 5 个分节。
func RegisterCoreProviders(r *Registry) {
	if r == nil {
		return
	}
	r.Register(coreSectionProvider{
		id:      environment.SectionOpenIn,
		place:   environment.PlaceHead,
		order:   0,
		titleFn: func(ctx ProviderContext) string { return ctx.Messages.EnvSectionOpenIn() },
		buildFn: func(ctx ProviderContext) environment.SectionSnapshot {
			return environment.BuildOpenInSection(ctx.Messages, ctx.EnvState, ctx.Host)
		},
	})
	r.Register(coreSectionProvider{
		id:      environment.SectionGitBranch,
		place:   environment.PlaceVCS,
		order:   10,
		titleFn: func(ctx ProviderContext) string { return ctx.Messages.EnvSectionBranch() },
		buildFn: func(ctx ProviderContext) environment.SectionSnapshot {
			return environment.BuildGitBranchSection(ctx.Messages, ctx.EnvState, ctx.Host)
		},
	})
	r.Register(coreSectionProvider{
		id:      environment.SectionGitActions,
		place:   environment.PlaceVCS,
		order:   20,
		titleFn: func(ctx ProviderContext) string { return ctx.Messages.EnvSectionGitActions() },
		buildFn: func(ctx ProviderContext) environment.SectionSnapshot {
			return environment.BuildGitActionsSection(ctx.Messages, ctx.EnvState, ctx.Host)
		},
	})
	r.Register(coreSectionProvider{
		id:      environment.SectionPlans,
		place:   environment.PlaceOutput,
		order:   80,
		titleFn: func(ctx ProviderContext) string { return ctx.Messages.EnvSectionPlans() },
		buildFn: func(ctx ProviderContext) environment.SectionSnapshot {
			return environment.BuildPlansSection(ctx.Messages, ctx.EnvState, ctx.Host)
		},
	})
	r.Register(coreSectionProvider{
		id:      environment.SectionReferences,
		place:   environment.PlaceOutput,
		order:   90,
		titleFn: func(ctx ProviderContext) string { return ctx.Messages.EnvSectionReferences() },
		buildFn: func(ctx ProviderContext) environment.SectionSnapshot {
			return environment.BuildReferencesSection(ctx.Messages, ctx.EnvState, ctx.Host)
		},
	})
}
