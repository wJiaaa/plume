// view.go 定义 composer 包的内部视图上下文与入口解包构造。
package composer

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/ui/tokens/theme"
)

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
				func() { cards.BuildDockedComposerPlanLive(a.app, a.host.Cards, k.sv, suppressTodo) },
			)
		}
		anim.InlineRelayFade(
			pc.scoped("todo-inline-relay"),
			suppressTodo,
			func() bool { return cards.HasOpenSessionTodos(a.app, k.sv) },
			readRed,
			func() {
				cards.BuildInlineTodoCardLive(a.app, a.host.Cards, k.sv, colWFn, suppressTodo)
			},
		)
	})
}
