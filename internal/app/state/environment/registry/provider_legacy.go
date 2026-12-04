// provider_legacy.go 将 environment 既有 5 个内建分节（系统打开、Git 分支、Git 操作、计划、引用）适配为标准 SectionProvider。
package registry

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/environment"
	"plume/internal/ui/tokens/theme"
)

type legacyProvider struct {
	id      environment.SectionID
	place   environment.Place
	order   int
	titleFn func(ctx ProviderContext) string
	buildFn func(c *ui.Context, p theme.Palette, ctx ProviderContext) environment.SectionSnapshot
}

func (l legacyProvider) ID() environment.SectionID { return l.id }
func (l legacyProvider) Place() environment.Place  { return l.place }
func (l legacyProvider) Order() int                { return l.order }
func (l legacyProvider) Title(ctx ProviderContext) string {
	if l.titleFn != nil {
		return l.titleFn(ctx)
	}
	return string(l.id)
}
func (l legacyProvider) Build(c *ui.Context, p theme.Palette, ctx ProviderContext) environment.SectionSnapshot {
	return l.buildFn(c, p, ctx)
}
func (l legacyProvider) Attention(ProviderContext) string { return "" }

// RegisterLegacyProviders 向注册表登记既有系统打开、基础 Git、计划与引用 5 个分节，保持向后兼容。
func RegisterLegacyProviders(r *Registry) {
	if r == nil {
		return
	}
	r.Register(legacyProvider{
		id:      environment.SectionOpenIn,
		place:   environment.PlaceHead,
		order:   0,
		titleFn: func(ctx ProviderContext) string { return ctx.Messages.EnvSectionOpenIn() },
		buildFn: func(c *ui.Context, p theme.Palette, ctx ProviderContext) environment.SectionSnapshot {
			return environment.BuildOpenInSection(c, p, ctx.Messages, ctx.EnvState, ctx.Host)
		},
	})
	r.Register(legacyProvider{
		id:      environment.SectionGitBranch,
		place:   environment.PlaceVCS,
		order:   10,
		titleFn: func(ctx ProviderContext) string { return ctx.Messages.EnvSectionBranch() },
		buildFn: func(c *ui.Context, p theme.Palette, ctx ProviderContext) environment.SectionSnapshot {
			return environment.BuildGitBranchSection(c, p, ctx.Messages, ctx.EnvState, ctx.Host)
		},
	})
	r.Register(legacyProvider{
		id:      environment.SectionGitActions,
		place:   environment.PlaceVCS,
		order:   20,
		titleFn: func(ctx ProviderContext) string { return ctx.Messages.EnvSectionGitActions() },
		buildFn: func(c *ui.Context, p theme.Palette, ctx ProviderContext) environment.SectionSnapshot {
			return environment.BuildGitActionsSection(c, p, ctx.Messages, ctx.EnvState, ctx.Host)
		},
	})
	r.Register(legacyProvider{
		id:      environment.SectionPlans,
		place:   environment.PlaceOutput,
		order:   80,
		titleFn: func(ctx ProviderContext) string { return ctx.Messages.EnvSectionPlans() },
		buildFn: func(c *ui.Context, p theme.Palette, ctx ProviderContext) environment.SectionSnapshot {
			return environment.BuildPlansSection(c, p, ctx.Messages, ctx.EnvState, ctx.Host)
		},
	})
	r.Register(legacyProvider{
		id:      environment.SectionReferences,
		place:   environment.PlaceOutput,
		order:   90,
		titleFn: func(ctx ProviderContext) string { return ctx.Messages.EnvSectionReferences() },
		buildFn: func(c *ui.Context, p theme.Palette, ctx ProviderContext) environment.SectionSnapshot {
			return environment.BuildReferencesSection(c, p, ctx.Messages, ctx.EnvState, ctx.Host)
		},
	})
}
