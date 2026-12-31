// controller.go 定义规范与记忆弹窗的开关控制器、宿主契约与统一渲染入口 Build。
package knowledge

import (
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	corememory "plume/internal/core/commands/memory"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// Kind 标识当前打开的弹窗类型。
type Kind uint8

const (
	// KindNone 表示没有打开任何弹窗。
	KindNone Kind = iota
	// KindRules 表示项目规范弹窗。
	KindRules
	// KindMemory 表示本地记忆弹窗。
	KindMemory
)

// Target 描述一次弹窗打开请求：类型、归属窗口与项目上下文。
type Target struct {
	Kind        Kind
	WindowID    string
	CWD         string // 空串表示对话没有绑定项目：规范弹窗只编辑所有项目通用的规范，记忆弹窗只展示个人记忆
	ProjectName string
}

// Host 注入弹窗所需的数据来源与跨业务域跳转。
type Host struct {
	DataDir            string
	Store              *corememory.Store
	GlobalRules        func() string     // 读取对所有项目和对话生效的个人规范
	SaveGlobalRules    func(text string) // 保存对所有项目和对话生效的个人规范
	OpenGlobalRules    func()            // 打开设置的个性化页
	OpenMemorySettings func()            // 打开设置的记忆页并高亮「自动记忆」
	// Spawn 在后台执行磁盘读写；nil 时直接起协程，无头测试可注入同步实现。
	Spawn func(work func())
}

type windowTarget struct {
	target Target
	sig    *ui.Signal[Target]
}

// Controller 按窗口 ID 独立持有规范与记忆弹窗打开状态，只允许在主线程读写。
type Controller struct {
	windows map[string]*windowTarget
}

func (c *Controller) slot(windowID string) *windowTarget {
	if c.windows == nil {
		c.windows = make(map[string]*windowTarget)
	}
	slot := c.windows[windowID]
	if slot == nil {
		slot = &windowTarget{}
		c.windows[windowID] = slot
	}
	return slot
}

// Open 在目标窗口打开指定弹窗；仅替换同一窗口已打开的弹窗，不影响其他窗口。
func (c *Controller) Open(t Target) {
	if c == nil {
		return
	}
	slot := c.slot(t.WindowID)
	if t.Kind == KindNone {
		t = Target{}
	}
	kit.SetLazySignal(&slot.target, &slot.sig, t)
}

// Close 关闭指定窗口内打开的弹窗，不影响其他窗口。
func (c *Controller) Close(windowID string) {
	if c == nil || c.windows == nil {
		return
	}
	if slot := c.windows[windowID]; slot != nil {
		kit.SetLazySignal(&slot.target, &slot.sig, Target{})
	}
}

// Watch 响应式返回指定窗口内打开的弹窗；没有时返回零值。
func (c *Controller) Watch(windowID string) Target {
	if c == nil {
		return Target{}
	}
	slot := c.slot(windowID)
	if t := kit.WatchLazySignal(&slot.sig, slot.target); t.Kind != KindNone {
		return t
	}
	return Target{}
}

// dialogTargetKey 按窗口、弹窗类型与项目目录生成稳定隔离键，避免同窗切换项目或双窗并行挂载时复层键冲突。
func dialogTargetKey(t Target) string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(t.CWD))
	return fmt.Sprintf("%s-%d-%x", t.WindowID, t.Kind, h.Sum64())
}

// Build 在指定窗口的浮层区挂载规范与记忆弹窗。
func Build(ctl *Controller, windowID string, hostFn func() Host) {
	if ctl == nil || hostFn == nil {
		return
	}
	ui.DynamicOn(func() Target { return ctl.Watch(windowID) }, func(t Target) {
		switch t.Kind {
		case KindRules:
			buildRulesDialog(ctl, hostFn(), t)
		case KindMemory:
			buildMemoryDialog(ctl, hostFn(), t)
		}
	})
}

// session 是单次弹窗挂载的公共底座：把磁盘读写放到后台，并丢弃关闭之后才回来的结果。
type session struct {
	ctx      *ui.Context
	host     Host
	disposed bool
}

func newSession(host Host) *session {
	ss := &session{ctx: ui.Current(), host: host}
	ui.OnCleanup(func() { ss.disposed = true })
	return ss
}

// run 在后台执行 work，再回主线程执行 done。work 只能使用值拷贝与线程安全的存储，不得触碰界面状态。
func (ss *session) run(work, done func()) {
	c := ss.ctx
	task := func() {
		work()
		c.Post(done)
	}
	if ss.host.Spawn != nil {
		ss.host.Spawn(task)
		return
	}
	go task()
}

// alive 报告弹窗是否仍然挂载；done 回调写界面状态前必须先判断。
func (ss *session) alive() bool { return !ss.disposed }

// buildCloseButton 渲染弹窗右上角关闭按钮。
func buildCloseButton(onClose func()) {
	action.IconButton(action.IconSpec{
		Key: "know-close", Icon: icons.Close, Label: locales.KnowClose, NoTooltip: true,
		Tone: action.IconToneMuted, Size: theme.HeightMD, IconSize: 16, OnClick: onClose,
	})
}

// buildSoftEditor 渲染弹窗内的 Markdown 编辑区：静止时只有一层柔和底色、没有描边，聚焦后才出现强调色细边。
// previewing 非空时可以原地切到预览，预览沿用同一块底色与内边距，切换时版面不跳。
func buildSoftEditor(spec form.TextAreaSpec, previewing *ui.Signal[bool]) (box, input ui.Element) {
	r := theme.Reader()
	spec.CardBg, spec.FocusAccent = true, true
	spec.PadX, spec.PadY, spec.LineHeight = theme.Space16, theme.Space16, 1.7
	spec.Radius = theme.Peek().RCard
	box, input = form.MarkdownArea(form.MarkdownAreaSpec{
		TextAreaSpec: spec, Previewing: previewing,
		Preview: func(progress float32) {
			ui.Column().Key(spec.InputKey+"-preview").Style(
				s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Overflow(s.Clip),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr { return s.Of(s.Radius(cur.RCard), s.Background(cur.Card)) }),
			).Children(func() {
				markdown.ReadingPane(markdown.ReadingPaneSpec{
					Key: spec.InputKey + "-reading", Source: spec.Value.Get, Padding: theme.Space16, Progress: progress,
					Surface: func(cur theme.Palette) s.Color { return cur.Card },
				})
			})
		},
	})
	input.Style(s.BorderColor(s.Transparent))
	return box, input
}

// buildLink 渲染弹窗内的文字链接：零内边距，两侧能和相邻内容对齐；chevron 为真带右箭头，否则带下划线。
func buildLink(key string, labelFn func() string, chevron bool, onClick func()) {
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key: key, Label: labelFn, Tone: primitive.ToneBare, Radius: primitive.RadiusXS, ShrinkZero: true,
		Align: s.Center, Gap: theme.Space2, OnClick: onClick,
		Children: func(st primitive.InteractiveState) {
			color := func() s.Color {
				if st.Hovered() {
					return s.Palette.Text
				}
				return s.Palette.TextMuted
			}
			ui.Text(labelFn).Style(s.FontSize(theme.FontCaption), s.TextColor(color), s.Underline(!chevron))
			if chevron {
				ui.Icon(icons.Chevron).Style(s.Width(13), s.Height(13), s.TextColor(color))
			}
		},
	})
}

// buildUnsavedBar 渲染「还有没保存的修改」原地确认，不再往弹窗上叠弹窗。
func buildUnsavedBar(onDiscard, onKeep func()) {
	ui.Row().Key("know-unsaved").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
		ui.Text(locales.KnowUnsaved).Style(s.FontSize(theme.FontControl), s.TextColor(s.Palette.Text), s.Grow(1), s.MinWidth(0))
		action.Button(action.ButtonSpec{Key: "know-discard", Label: locales.KnowDiscard, Tone: action.ToneSecondary, Size: action.SizeXL, OnClick: onDiscard})
		action.Button(action.ButtonSpec{Key: "know-keep", Label: locales.KnowKeepEditing, Tone: action.TonePrimary, Size: action.SizeXL, OnClick: onKeep})
	})
}

func faint(cur theme.Palette) s.Color { return cur.InkFaint }

// pageColor 是弹窗阅读与编辑区的底色，深浅两色都与设置弹窗、主界面同层，编辑框的柔和底色才能浮出来。
func pageColor(cur theme.Palette) s.Color { return cur.Shell }

// homeRelative 把用户目录下的绝对路径缩写成 ~ 开头，仅用于展示。
func homeRelative(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if rel, ok := strings.CutPrefix(filepath.Clean(path), filepath.Clean(home)+string(filepath.Separator)); ok {
		return "~" + string(filepath.Separator) + rel
	}
	return path
}
