// Package dailyquote 实现 plume.daily-quote 内置插件的宿主适配，提供 WelcomeLineContributor 扩展槽。
package dailyquote

import (
	"context"
	"sync/atomic"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/dailyquote"
	"plume/internal/ui/tokens/icons"
)

const dailyQuotePriority = 60

var (
	_ stateplugins.BuiltinPlugin          = (*Plugin)(nil)
	_ stateplugins.Prioritized            = (*Plugin)(nil)
	_ stateplugins.WelcomeLineContributor = (*Plugin)(nil)
)

type quoteLifecycle struct {
	host    stateplugins.HostContext
	service *domain.Service
}

// Plugin 是 plume.daily-quote 内置插件的宿主适配器。
type Plugin struct {
	app     *state.App
	life    atomic.Pointer[quoteLifecycle]
	opts    atomic.Pointer[domain.Options]
	enabled atomic.Bool
}

// New 构造绑定指定应用状态的每日一句内置插件实例。
func New(a *state.App) *Plugin {
	return &Plugin{app: a}
}

// Manifest 声明 plume.daily-quote 的身份、双语名称简介、外观分类与热停用配置。
func (p *Plugin) Manifest() stateplugins.BuiltinManifest {
	return stateplugins.BuiltinManifest{
		ID:             domain.PluginID,
		Version:        "1.0.0",
		Name:           func(m locales.Messages) string { return m.DailyQuotePluginName() },
		Desc:           func(m locales.Messages) string { return m.DailyQuotePluginDesc() },
		Category:       stateplugins.CategoryAppearance,
		Icon:           icons.Sparkles,
		DefaultEnabled: true,
		CanDisable:     true,
		Capabilities:   []string{"welcome.line"},
	}
}

// Priority 返回插件贡献派发顺序。
func (p *Plugin) Priority() int { return dailyQuotePriority }

// Activate 激活每日一句插件并初始化语录服务。
func (p *Plugin) Activate(ctx stateplugins.HostContext) error {
	var opts domain.Options
	if cur := p.opts.Load(); cur != nil {
		opts = *cur
	}
	p.life.Store(&quoteLifecycle{
		host:    ctx,
		service: domain.NewService(opts),
	})
	p.enabled.Store(true)
	if ctx != nil {
		ctx.RequestRepaint()
	}
	return nil
}

// Deactivate 停用每日一句插件并释放缓存。
func (p *Plugin) Deactivate(context.Context) error {
	p.enabled.Store(false)
	old := p.life.Swap(nil)
	if old != nil {
		if old.service != nil {
			old.service.Reset()
		}
		if old.host != nil {
			old.host.RequestRepaint()
		}
	}
	return nil
}

// SetOptionsForTest 允许测试在 Activate 前注入自定义拉取器或超时参数。
func (p *Plugin) SetOptionsForTest(opts domain.Options) {
	cp := opts
	p.opts.Store(&cp)
	svc := domain.NewService(opts)
	for {
		cur := p.life.Load()
		var host stateplugins.HostContext
		if cur != nil {
			host = cur.host
		}
		if p.life.CompareAndSwap(cur, &quoteLifecycle{host: host, service: svc}) {
			return
		}
	}
}

// HasWelcomeLine 报告插件当前已启用并接管新对话欢迎页副标题。
func (p *Plugin) HasWelcomeLine() bool {
	return p != nil && p.enabled.Load()
}

// CurrentWelcomeLine 返回当前语言下已就绪的每日一句；未就绪时返回 ("", false) 以保留占位高度。
func (p *Plugin) CurrentWelcomeLine(locale string) (string, bool) {
	if !p.HasWelcomeLine() {
		return "", true
	}
	st := p.life.Load()
	if st == nil || st.service == nil {
		return "", true
	}
	return st.service.Current(locale)
}

// RefreshWelcomeLine 在后台异步刷新每日一句，完成后主动请求主窗口重绘。
func (p *Plugin) RefreshWelcomeLine(ctx context.Context, locale string) {
	if !p.HasWelcomeLine() {
		return
	}
	st := p.life.Load()
	if st == nil || st.service == nil {
		return
	}
	host := st.host
	var rt *state.Runtime
	if p.app != nil {
		rt = p.app.RT
	}
	st.service.Refresh(ctx, locale, func() {
		if host != nil {
			host.RequestRepaint()
		} else if rt != nil {
			rt.PostUI(func() {})
		}
	})
}
