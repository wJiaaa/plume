// 对话区主框架（buildChatPane）：欢迎页/消息流切换、常驻错误条与文件拖放蒙版。
package main

import (
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"
)

// freshWindow 内发生的变化才播入场：消息流是 List，行滚出再滚回来会重新构建，不能每次都重播。
const freshWindow = 400 * time.Millisecond

const (
	// backToLatestThreshold 对齐旧 Plume follow.ts 的 AWAY_THRESHOLD：距底超过 160px 才显按钮，避免贴底轻滚闪烁。
	backToLatestThreshold float32 = 160
	// transcriptBottomInset 对齐旧 Plume scroll.css 的 --plume-bottom-inset（32px 按钮 + 12px 底距），不压最后一行消息。
	transcriptBottomInset float32 = 44
	// timeSeparatorPause 对齐旧 Plume question-navigation.ts 的 PAUSE_MS（30 分钟）。
	timeSeparatorPause = 30 * time.Minute
	// questionNavLimit 对齐旧 Plume question-navigation.ts 的 QUESTION_LIMIT（最多同时排 15 道刻痕）。
	questionNavLimit = 15
	// bubbleFoldAt / bubbleFoldTo 对齐旧 Plume BubbleText.tsx：超过 14 行自动折成 10 行并化开最后 3 行。
	bubbleFoldAt = 14
	bubbleFoldTo = 10
	// selectionDoubleClickWait 对齐旧 Plume QuoteMenu.tsx 的 DOUBLE_CLICK_WAIT：双击松开后等第三下，避免三击先闪再弹。
	selectionDoubleClickWait = 320 * time.Millisecond
	// selectionQuoteGap 是划词「引用到输入框」浮条与选区上/下沿之间的呼吸缝。
	selectionQuoteGap float32 = 6
)

// 对话区：消息流（含时间分隔线、回合归并、顶部/底部渐隐、左侧放大镜问题导航、划词引用、
// 用户气泡 Markdown+折叠+原地编辑、无框思考流水行、工具组、连接重试/继续行、底部统一运行行）
// 和输入框（含无套娃排队条、多引文签、56px 图片/32px 文件附件条、拖放蒙版、上下文圆环、思考档位）。
// 欢迎页在 welcome.go，工具组与审批/权限在 chat_tools.go。

// buildChatPane 画右边的对话卡片：没有消息时是欢迎页，有了是消息流加底部输入框，整区支持文件拖放蒙版。
func (a *app) buildChatPane(c *ui.Context, p palette) {
	view := a.currentView()
	pane := ui.Column(c.Key("chat-pane")).Grow(1).MinWidth(0).FillHeight().Background(p.shell).Bind(&a.chatPaneHandle)
	if files := pane.DroppedFiles(); len(files) > 0 {
		a.attachFilePaths(files)
	}
	dragOver := pane.FileDragOver()

	pane.Children(func() {
		if a.errorText != "" {
			p.motion(
				ui.Row(c.Key("error-banner")).FillWidth().Padding(8, 16).Gap(8).AlignItems(ui.Center).Background(p.danger.Alpha(0.10)),
				motion.Collapse(),
			).Children(func() {
				ui.Text(c, a.errorText).FontSize(12.5).TextColor(p.danger).Selectable().Grow(1).MinWidth(0)
				dismiss := ui.ButtonBase(c.Key("error-dismiss")).Size(22, 22).Radius(p.rSM).Center().Cursor(ui.CursorPointer).Label("关闭提示")
				dismiss.Children(func() {
					ui.Icon(c, iconClose).Size(12, 12).TextColor(p.danger)
				})
				dismiss.OnClick(func() { a.errorText = "" })
			})
		}
		switch {
		case view != nil && view.loading:
			// 冷会话加载记录期间保留消息区占位与底部输入框，避免从欢迎页切入时整页空白闪一下。
			ui.Box(c.Key("transcript-wrap")).Grow(1).MinHeight(0).FillWidth()
			a.buildComposer(c, p, false)
		case view == nil || len(view.messages) == 0:
			a.buildWelcome(c, p)
		default:
			a.buildTranscript(c, view, p)
			a.buildComposer(c, p, false)
		}

		// 拖放文件悬停在整个对话区上时的柔和蒙版（对齐旧 Plume .plume-drop-overlay）。
		if dragOver {
			overlayBg := ui.RGBA(0, 0, 0, 0.36).Mix(p.accent.Alpha(0.28), 0.22)
			pillBg := p.accent.Mix(ui.RGB(0, 0, 0), 0.28)
			p.motion(
				ui.Box(c.Key("chat-drop-overlay")).Absolute().Fill().ZIndex(50).Center().
					Background(overlayBg).IgnoreInput(true),
				motion.BackdropFade(),
			).Children(func() {
				ui.Box(c).Padding(7, 16).Radius(p.rBtn).Background(pillBg).
					Border(1, p.accent.Alpha(0.60)).Shadow(0, 8, 32, 0, ui.RGBA(0, 0, 0, 0.35)).Children(func() {
					ui.Text(c, "松开即可添加").FontSize(14).FontWeight(500).TextColor(ui.RGB(255, 255, 255))
				})
			})
		}
	})
}
