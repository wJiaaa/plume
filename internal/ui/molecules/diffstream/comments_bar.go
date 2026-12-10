// comments_bar.go 提供 Diff 评论底部聚合发送条、行内评论展示卡与行内评论编辑框分子组件。
package diffstream

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// CommentsBarSpec 描述改动视图底部「N 条评论」聚合操作条的参数与回调。
type CommentsBarSpec struct {
	Key        string
	Count      int
	CountLabel string
	ClearLabel string
	SendLabel  string
	Disabled   bool
	OnClear    func()
	OnSend     func()
}

// CommentsBar 渲染贴底的 Diff 评论聚合条：展示「N 条评论」、清除按钮与「发给 Agent」主按钮。
func CommentsBar(spec CommentsBarSpec) {
	if spec.Count <= 0 {
		return
	}
	r := theme.Reader()
	ui.Row().Key(spec.Key).Style(
		s.NoShrink(true), s.Width(s.Fill), s.Height(40),
		s.Padding(0, 10, 0, 12), s.Gap(8), s.Align(s.Center), s.BorderWidth(1, 0, 0, 0),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr { return s.Of(s.Background(cur.Shell), s.BorderColor(cur.Line)) }),
	).Children(func() {
		ui.Icon(icons.MessageSquare).Style(s.Width(13.5), s.Height(13.5), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })), s.NoShrink(true))
		ui.Text(spec.CountLabel).Style(
			s.FontSize(12.5),
			s.FontWeight(500),
			s.FontFeatures("tnum"),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
			s.SingleLine(true),
			s.Shrink(1),
			s.MinWidth(0),
		)
		ui.Spacer().Style(s.MinWidth(4))
		action.Button(action.ButtonSpec{
			Key:      spec.Key + "-clear",
			Label:    func() string { return spec.ClearLabel },
			Tone:     action.ToneGhost,
			Size:     action.SizeXS,
			Disabled: func() bool { return spec.Disabled },
			OnClick:  spec.OnClear,
		})
		action.Button(action.ButtonSpec{
			Key:      spec.Key + "-send",
			Label:    func() string { return spec.SendLabel },
			Icon:     icons.Send,
			IconSize: 12,
			Tone:     action.TonePrimary,
			Size:     action.SizeXS,
			Disabled: func() bool { return spec.Disabled },
			OnClick:  spec.OnSend,
		})
	})
}

func renderCommentRangeLabel(r ui.Reader[theme.Palette], label string, noShrink bool) {
	attrs := []s.Attr{
		s.Font("monospace"),
		s.FontSize(11),
		s.FontWeight(500),
		s.FontFeatures("tnum"),
		s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
		s.SingleLine(true),
	}
	if noShrink {
		attrs = append(attrs, s.NoShrink(true))
	}
	ui.Text(label).Style(attrs...)
}

// CommentCardSpec 描述嵌入 DiffView 注解槽中的单条已保存评论卡片。
type CommentCardSpec struct {
	Key        string
	RangeLabel string
	Body       string
	Stale      bool
	StaleLabel string
	EditTip    string
	DeleteTip  string
	OnEdit     func()
	OnDelete   func()
}

// CommentCard 渲染内嵌在 Diff 行下的已保存评论卡片（含行号标签、正文与编辑/删除按钮）。
func CommentCard(spec CommentCardSpec) {
	r := theme.Reader()
	initP := r.Peek()
	ui.Box().Key(spec.Key).Style(s.Width(s.Fill), s.Padding(4, 10)).Children(func() {
		ui.Column().Key(spec.Key+"-card").Style(
			s.Width(s.Fill), s.Padding(8, 10), s.Gap(4), s.BorderWidth(1),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RBtn), s.Background(cur.Card), s.BorderColor(cur.Line))
			}),
		).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Icon(icons.MessageSquare).Style(s.Width(12), s.Height(12), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })), s.NoShrink(true))
				if spec.RangeLabel != "" {
					renderCommentRangeLabel(r, spec.RangeLabel, true)
				}
				if spec.Stale && spec.StaleLabel != "" {
					ui.Text(spec.StaleLabel).Style(s.FontSize(11), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Warning })), s.SingleLine(true), s.NoShrink(true))
				}
				ui.Spacer().Style(s.MinWidth(4))
				if spec.OnEdit != nil {
					action.IconButton(action.IconSpec{
						Key:        spec.Key + "-edit",
						Icon:       icons.Pencil,
						Label:      func() string { return spec.EditTip },
						Tooltip:    func() string { return spec.EditTip },
						Size:       20,
						IconSize:   11.5,
						Radius:     initP.RSM,
						ShrinkZero: true,
						OnClick:    spec.OnEdit,
					})
				}
				if spec.OnDelete != nil {
					action.IconButton(action.IconSpec{
						Key:        spec.Key + "-del",
						Icon:       icons.Trash2,
						Label:      func() string { return spec.DeleteTip },
						Tooltip:    func() string { return spec.DeleteTip },
						Size:       20,
						IconSize:   11.5,
						Radius:     initP.RSM,
						Tone:       action.IconToneDangerHover,
						ShrinkZero: true,
						OnClick:    spec.OnDelete,
					})
				}
			})
			ui.Text(spec.Body).Style(s.FontSize(12.5), s.LineHeight(1.45), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })))
		})
	})
}

// CommentComposerSpec 描述嵌入 DiffView 注解槽中的行内评论输入/编辑框。
type CommentComposerSpec struct {
	Key         string
	RangeLabel  string
	Draft       *ui.Signal[string]
	InputRef    *ui.Element // 可选输入框元素引用捕获（替代 0.x 的 InputHandle *ui.Handle）
	Placeholder string
	CancelLabel string
	SaveLabel   string
	OnCancel    func()
	OnSave      func()
}

// CommentComposer 渲染内嵌在 Diff 行下的评论编写卡（支持 Cmd/Ctrl+Enter 保存与 Escape 取消）。
func CommentComposer(spec CommentComposerSpec) {
	if spec.Draft == nil {
		return
	}
	r := theme.Reader()
	draft := spec.Draft
	ui.Box().Key(spec.Key).Style(s.Width(s.Fill), s.Padding(4, 10)).Children(func() {
		ui.Column().Key(spec.Key+"-box").Style(
			s.Width(s.Fill), s.Padding(8, 10), s.Gap(6), s.BorderWidth(1),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RBtn), s.Background(cur.Float), s.BorderColor(cur.Accent.Alpha(0.45)))
			}),
		).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Icon(icons.MessageSquare).Style(s.Width(12), s.Height(12), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })), s.NoShrink(true))
				if spec.RangeLabel != "" {
					renderCommentRangeLabel(r, spec.RangeLabel, false)
				}
			})
			ui.Box().Style(
				s.Width(s.Fill), s.MinHeight(44), s.Padding(6, 8), s.BorderWidth(1),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					return s.Of(s.Radius(cur.RSM), s.Background(cur.Input), s.BorderColor(cur.LineSoft))
				}),
			).Children(func() {
				ta := ui.TextAreaBase(draft).Placeholder(spec.Placeholder).Lines(2, 6)
				ta.OnTextKey(func(k ui.TextKey) bool {
					if k.Key == ui.KeyEscape && k.Mods == 0 {
						if spec.OnCancel != nil {
							spec.OnCancel()
						}
						return true
					}
					if k.Key == ui.KeyEnter && (k.Mods == ui.Cmd || k.Mods == ui.Ctrl) {
						draft.Set(k.Text())
						if strings.TrimSpace(draft.Peek()) != "" && spec.OnSave != nil {
							spec.OnSave()
						}
						return true
					}
					return false
				})
				in := ta.Key(spec.Key+"-in").
					Style(
						s.Width(s.Fill), s.MinHeight(32), s.FontSize(12.5), s.LineHeight(1.45),
						theme.StyleOf(r, func(cur theme.Palette) s.Attr {
							return s.Of(s.PlaceholderColor(cur.InkFaint), s.TextColor(cur.Ink))
						}),
					).
					Label(spec.Placeholder)
				if spec.InputRef != nil {
					in.Ref(spec.InputRef)
				}
			})
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Align(s.Center), s.Gap(6)).Children(func() {
				action.Button(action.ButtonSpec{
					Key:     spec.Key + "-cancel",
					Label:   func() string { return spec.CancelLabel },
					Tone:    action.ToneGhost,
					Size:    action.SizeXS,
					OnClick: spec.OnCancel,
				})
				action.Button(action.ButtonSpec{
					Key:      spec.Key + "-save",
					Label:    func() string { return spec.SaveLabel },
					Tone:     action.TonePrimary,
					Size:     action.SizeXS,
					Disabled: func() bool { return strings.TrimSpace(draft.Get()) == "" },
					OnClick:  spec.OnSave,
				})
			})
		})
	})
}
