// reading.go 提供弹窗与设置页里阅读整篇 Markdown 的统一排版与可滚动阅读区，入口为 ReadingOptions 与 ReadingPane。
package markdown

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/theme"
)

// ReadingOptions 返回跟随主题的阅读排版：正文字号、宽松行距，单个换行也换行。
func ReadingOptions(r ui.Reader[theme.Palette]) *Options {
	return &Options{
		HardBreaks: true,
		Theme: func() *Theme {
			cur := r.Get()
			return &Theme{
				FontSize: theme.FontBody, LineHeight: 1.75, CodeFont: "monospace", CodeLineHeight: 1.5,
				Text: cur.Ink, Muted: cur.InkMuted, Link: cur.Accent, Strong: cur.Ink,
				StrongWeight: int(theme.WeightSemibold), Deleted: cur.InkMuted,
				Code: cur.Ink, CodeBackground: cur.Ink.Alpha(theme.Lerp(0.05, 0.075, cur.DarkMix)), CodeSize: 0.9,
				CodePaddingX: 5, CodeRadius: 5.5, InlineCodeMargin: 0.22,
				BlockSpacing: 0.8, ItemSpacing: 0.3, QuoteBar: cur.Line, QuoteText: cur.InkMuted, QuoteBarWidth: 2,
				Rule: cur.LineSoft, CodeBlockBackground: cur.Card, CodeBlockBorder: s.Transparent,
				CodeBlockRadius: cur.RBtn, CodeBlockPadding: 0.9, TableBorder: cur.LineSoft, TableHeader: cur.Card,
			}
		},
	}
}

// ReadingPaneSpec 描述与编辑框原地互换的阅读区。
type ReadingPaneSpec struct {
	Key      string
	Source   func() string
	Padding  float32 // 与编辑框的内边距一致，切换时文字起点不动
	Progress float32 // 打开时滚到全文的哪个位置，0 为开头、1 为结尾
	Height   float32 // 大于 0 时内容不足也不超过这个高度；为 0 时填满父容器
	Surface  func(theme.Palette) s.Color
}

// ReadingPane 渲染可滚动的整篇 Markdown；内容变化时原位更新，不丢滚动位置。
func ReadingPane(spec ReadingPaneSpec) ui.Element {
	r := theme.Reader()
	scroll := ui.NewScrollState()
	pane := layout.NativeScroll(spec.Key, scroll, layout.NativeScrollOptions{
		MaxHeight: spec.Height, ShowBarOnHover: true, TopInset: 4, BottomInset: func() float32 { return 4 },
		EdgeFadeColor: theme.ColorOf(r, spec.Surface),
	}, func() {
		opts := ReadingOptions(r)
		reading := opts.Theme
		opts.Theme = func() *Theme {
			// 阅读区自己就是卡片底色，代码块和表头改用更深一层的底，才看得出边界。
			th := reading()
			th.CodeBlockBackground, th.TableHeader = th.CodeBackground, th.CodeBackground
			return th
		}
		ui.Box().Style(s.Width(s.Fill), s.Padding(spec.Padding)).Children(func() { View(spec.Source, opts) })
	})
	if spec.Progress > 0 {
		pending := ui.NewSignal(true)
		ui.Show(pending.Get, func() {
			ui.AfterFrame(func() {
				// 总高度要等第一次排版后才知道，所以晚一帧再定位；无论是否溢出都只执行一次并立刻卸载钩子，
				// 避免文档未溢出（scroll.MaxY() == 0）时每帧空跑 AfterFrame。
				if room := ui.Untrack(scroll.MaxY); room > 0 {
					scroll.ScrollTo(0, spec.Progress*room)
				}
				pending.Set(false)
			})
		})
	}
	return pane
}
