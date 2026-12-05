// comments_bar.go 提供 Diff 评论底部聚合发送条、行内评论展示卡与行内评论编辑框分子组件。
package diffstream

import (
	"strings"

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
func CommentsBar(c *ui.Context, p theme.Palette, spec CommentsBarSpec) {
	if spec.Count <= 0 {
		return
	}
	ui.Row(c.Key(spec.Key)).Shrink(0).FillWidth().Height(40).
		Padding(0, 10, 0, 12).Gap(8).AlignItems(ui.Center).
		Background(p.Shell).BorderWidth(1, 0, 0, 0).BorderColor(p.Line).Children(func() {
		ui.Icon(c, icons.MessageSquare).Size(13.5, 13.5).TextColor(p.Accent).Shrink(0)
		ui.Text(c, spec.CountLabel).FontSize(12.5).FontWeight(500).FontFeatures("tnum").
			TextColor(p.Ink).SingleLine().Shrink(1).MinWidth(0)
		ui.Spacer(c).MinWidth(4)
		action.Button(c, p, action.ButtonSpec{
			Key:      spec.Key + "-clear",
			Label:    spec.ClearLabel,
			Tone:     action.ToneGhost,
			Size:     action.SizeXS,
			Disabled: spec.Disabled,
			OnClick:  spec.OnClear,
		})
		action.Button(c, p, action.ButtonSpec{
			Key:      spec.Key + "-send",
			Label:    spec.SendLabel,
			Icon:     icons.Send,
			IconSize: 12,
			Tone:     action.TonePrimary,
			Size:     action.SizeXS,
			Disabled: spec.Disabled,
			OnClick:  spec.OnSend,
		})
	})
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
func CommentCard(c *ui.Context, p theme.Palette, spec CommentCardSpec) {
	ui.Box(c.Key(spec.Key)).FillWidth().Padding(4, 10).Children(func() {
		ui.Column(c.Key(spec.Key+"-card")).FillWidth().Padding(8, 10).Gap(4).
			Radius(p.RBtn).Background(p.Card).Border(1, p.Line).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Icon(c, icons.MessageSquare).Size(12, 12).TextColor(p.Accent).Shrink(0)
				if spec.RangeLabel != "" {
					ui.Text(c, spec.RangeLabel).Font("monospace").FontSize(11).FontWeight(500).
						FontFeatures("tnum").TextColor(p.InkMuted).SingleLine().Shrink(0)
				}
				if spec.Stale && spec.StaleLabel != "" {
					ui.Text(c, spec.StaleLabel).FontSize(11).TextColor(p.Warning).SingleLine().Shrink(0)
				}
				ui.Spacer(c).MinWidth(4)
				if spec.OnEdit != nil {
					action.IconButton(c, p, action.IconSpec{
						Key:        spec.Key + "-edit",
						Icon:       icons.Pencil,
						Label:      spec.EditTip,
						Tooltip:    spec.EditTip,
						Size:       20,
						IconSize:   11.5,
						Radius:     p.RSM,
						ShrinkZero: true,
						OnClick:    spec.OnEdit,
					})
				}
				if spec.OnDelete != nil {
					action.IconButton(c, p, action.IconSpec{
						Key:        spec.Key + "-del",
						Icon:       icons.Trash2,
						Label:      spec.DeleteTip,
						Tooltip:    spec.DeleteTip,
						Size:       20,
						IconSize:   11.5,
						Radius:     p.RSM,
						Tone:       action.IconToneDangerHover,
						ShrinkZero: true,
						OnClick:    spec.OnDelete,
					})
				}
			})
			ui.Text(c, spec.Body).FontSize(12.5).LineHeight(1.45).TextColor(p.Ink)
		})
	})
}

// CommentComposerSpec 描述嵌入 DiffView 注解槽中的行内评论输入/编辑框。
type CommentComposerSpec struct {
	Key         string
	RangeLabel  string
	Draft       *string
	InputHandle *ui.Handle
	Placeholder string
	CancelLabel string
	SaveLabel   string
	OnCancel    func()
	OnSave      func()
}

// CommentComposer 渲染内嵌在 Diff 行下的评论编写卡（支持 Cmd/Ctrl+Enter 保存与 Escape 取消）。
func CommentComposer(c *ui.Context, p theme.Palette, spec CommentComposerSpec) {
	if spec.Draft == nil {
		return
	}
	canSave := strings.TrimSpace(*spec.Draft) != ""
	ui.Box(c.Key(spec.Key)).FillWidth().Padding(4, 10).Children(func() {
		ui.Column(c.Key(spec.Key+"-box")).FillWidth().Padding(8, 10).Gap(6).
			Radius(p.RBtn).Background(p.Float).Border(1, p.Accent.Alpha(0.45)).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Icon(c, icons.MessageSquare).Size(12, 12).TextColor(p.Accent).Shrink(0)
				if spec.RangeLabel != "" {
					ui.Text(c, spec.RangeLabel).Font("monospace").FontSize(11).FontWeight(500).
						FontFeatures("tnum").TextColor(p.InkMuted).SingleLine()
				}
			})
			ui.Box(c).FillWidth().MinHeight(44).Padding(6, 8).Radius(p.RSM).
				Background(p.Input).Border(1, p.LineSoft).Children(func() {
				in := ui.TextInputBase(c.Key(spec.Key+"-in"), spec.Draft).
					Multiline(true).FillWidth().MinHeight(32).
					Label(spec.Placeholder).Placeholder(spec.Placeholder).
					PlaceholderColor(p.InkFaint).FontSize(12.5).LineHeight(1.45).TextColor(p.Ink)
				if spec.InputHandle != nil {
					in.Bind(spec.InputHandle)
				}
				in.OnTextKey(func(k ui.TextKey) bool {
					if k.Key == ui.KeyEscape && k.Mods == 0 {
						if spec.OnCancel != nil {
							spec.OnCancel()
						}
						return true
					}
					if k.Key == ui.KeyEnter && (k.Mods == ui.Cmd || k.Mods == ui.Ctrl) {
						*spec.Draft = k.Text()
						if strings.TrimSpace(*spec.Draft) != "" && spec.OnSave != nil {
							spec.OnSave()
						}
						return true
					}
					return false
				})
			})
			ui.Row(c).FillWidth().Justify(ui.End).AlignItems(ui.Center).Gap(6).Children(func() {
				action.Button(c, p, action.ButtonSpec{
					Key:     spec.Key + "-cancel",
					Label:   spec.CancelLabel,
					Tone:    action.ToneGhost,
					Size:    action.SizeXS,
					OnClick: spec.OnCancel,
				})
				action.Button(c, p, action.ButtonSpec{
					Key:      spec.Key + "-save",
					Label:    spec.SaveLabel,
					Tone:     action.TonePrimary,
					Size:     action.SizeXS,
					Disabled: !canSave,
					OnClick:  spec.OnSave,
				})
			})
		})
	})
}
