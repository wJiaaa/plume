// view.go 定义 composer 包的内部视图上下文与入口解包构造。
package composer

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/ui/tokens/theme"
)

func (a *view) handlePopoutComposerShortcut(pc paneComposer, key ui.Key, mods ui.Modifiers) bool {
	if pc.cp == nil || !pc.cp.IsPopout() || mods != ui.Cmd {
		return false
	}
	if key == ui.KeyBracketLeft || key == ui.KeyBracketRight {
		// 独立会话窗无主窗历史栈，阻止 Cmd+[/] 越权切换主窗历史或落入缩进。
		return true
	}
	if key == ui.KeyF && !a.app.HasPopoutModalOpen(pc.cp.ID) {
		return a.app.OpenPaneFind(pc.cp)
	}
	return false
}

type view struct {
	app  *state.App
	host *Host
}

func newView(a *state.App, h *Host) *view {
	return &view{app: a, host: h.orEmpty()}
}

func (a *view) reducedReader(r ui.Reader[theme.Palette]) func() bool {
	pr := theme.ReducedOf(r)
	return func() bool { return (a != nil && a.app.ReduceMotion()) || pr() }
}

type auxSessKey struct {
	sv  *state.SessionView
	sid string
}

func (a *view) buildComposerAuxCards(
	pc paneComposer,
	viewKeyMemo *ui.Memo[auxSessKey],
	isChild bool,
	suppressTodo func() bool,
	colWFn func() float32,
	readRed func() bool,
) {
	ui.DynamicOn(viewKeyMemo.Get, func(k auxSessKey) {
		if k.sv == nil {
			return
		}
		if !isChild {
			anim.InlineRelayFade(
				pc.scoped("plan-dock-relay"),
				suppressTodo,
				func() bool { return a.hasDockedPlanForPane(pc.cp, k.sv) },
				readRed,
				func() {
					// 因为 InlineRelayFade 异步挂载子槽时外层 RenderPane 已还原，所以须显式绑定当前窗格。
					win := a.app.CurrentWindow()
					prev := win.RenderPane
					win.RenderPane = pc.cp
					cards.BuildDockedComposerPlanLive(a.app, a.host.Cards, k.sv, suppressTodo)
					win.RenderPane = prev
				},
			)
		}
		anim.InlineRelayFade(
			pc.scoped("todo-inline-relay"),
			suppressTodo,
			func() bool { return cards.HasOpenSessionTodos(a.app, k.sv) },
			readRed,
			func() {
				win := a.app.CurrentWindow()
				prev := win.RenderPane
				win.RenderPane = pc.cp
				cards.BuildInlineTodoCardLive(a.app, a.host.Cards, k.sv, colWFn, suppressTodo)
				win.RenderPane = prev
			},
		)
	})
}
