// ext_chat_memory_modal.go 渲染上下文用量弹层中点击「记忆文件」打开的只读查看抽屉/弹窗：
// 展示记忆类型徽标、完整文件路径、最后进入提示词时间、字符数统计与只读 Markdown/文本正文。
package extensions

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

const (
	maxMemoryPreviewLines = 800
	maxMemoryPreviewBytes = 128 * 1024
)

// MemoryModalHost 向记忆文件只读预览弹窗注入外部打开与复制回调（零 *state.App 耦合）。
type MemoryModalHost struct {
	Labels     Labels
	Icons      Icons
	OnOpenPath func(path string) error
	OnCopyText func(text string)
}

// BuildMemoryFileModal 渲染只读记忆文件查看弹窗（零 PressedOutside 冲突）。
func BuildMemoryFileModal(c *ui.Context, p theme.Palette, st *stateext.MemoryPreviewState, host MemoryModalHost) {
	if st == nil || !st.Open {
		return
	}
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()

	promptedText := lbl.MemoryNeverPrompt
	if ts := st.LastPromptedTime(); !ts.IsZero() {
		promptedText = formatTimestamp(ts)
	}

	overlay.ModalDialog(c, p, overlay.ModalDialogSpec{
		BackdropKey: "ext-mem-modal-backdrop",
		DialogKey:   "ext-mem-modal-dialog",
		Label:       st.Title,
		Width:       stateext.MemoryModalWidth,
		OnClose:     st.Close,
		Body: func() {
			ui.Column(c.Key("ext-mem-modal-shell")).FillWidth().Grow(1).MinHeight(0).
				Padding(theme.Space20).Gap(theme.Space12).Children(func() {
				// 头部：记忆图标 + 标题 + 类型/只读徽标 + 快捷操作
				ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
					ui.Icon(c, ic.Brain).Size(16, 16).TextColor(p.Accent).Shrink(0)
					ui.Text(c, st.Title).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).
						TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
					display.Badge(c, p, display.BadgeSpec{Text: memoryKindLabel(st.Kind), Tone: display.BadgeInfo})
					display.Badge(c, p, display.BadgeSpec{Text: lbl.MemoryReadOnly, Tone: display.BadgeNeutral, Outlined: true})
					action.IconButton(c, p, action.IconSpec{
						Key:      "ext-mem-modal-x",
						Icon:     ic.Close,
						Label:    lbl.Close,
						Size:     theme.HeightMD,
						IconSize: 14,
						OnClick:  st.Close,
					})
				})

				// 元信息条：文件路径 + 最后进入提示词时间 + 字符数
				ui.Column(c.Key("ext-mem-meta")).FillWidth().Shrink(0).
					Padding(theme.Space8, theme.Space10).Gap(theme.Space4).
					Radius(p.RBtn).Background(p.Input).Border(1, p.LineSoft).Children(func() {
					if st.Path != "" {
						ui.Text(c, "文件路径："+st.Path).Font("monospace").FontSize(theme.FontLabel).TextColor(p.InkMuted)
					}
					ui.Row(c).FillWidth().Wrap().Gap(theme.Space12).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "最后进入提示词时间："+promptedText).FontSize(theme.FontCaption).
							FontFeatures("tnum").TextColor(p.Ink)
						if st.Chars > 0 {
							ui.Text(c, fmt.Sprintf("内容规模：%d 字符", st.Chars)).FontSize(theme.FontCaption).
								FontFeatures("tnum").TextColor(p.InkFaint)
						}
					})
				})

				if st.LoadError != "" {
					feedback.Banner(c, p, feedback.BannerSpec{
						Key:    "ext-mem-err",
						Tone:   feedback.BannerDanger,
						Icon:   ic.Alert,
						Detail: st.LoadError,
					})
				}

				// 只读内容区（大文件按最大行数与字节数有界截断，避免每帧创建成千上万个文本节点）
				layout.NativeScroll(c, p, "ext-mem-scroll", &st.Scroll, layout.NativeScrollOptions{
					MinHeight:   180,
					MaxHeight:   380,
					Grow:        true,
					TopInset:    4,
					BottomInset: 4,
				}, func() {
					ui.Column(c.Key("ext-mem-content")).FillWidth().Padding(theme.Space12).Gap(theme.Space6).Children(func() {
						if strings.TrimSpace(st.Content) == "" {
							ui.Text(c, "该记忆文件当前为空。").FontSize(theme.FontSmall).TextColor(p.InkFaint)
							return
						}
						lines, truncated := sliceMemoryPreviewLines(st.Content, maxMemoryPreviewLines, maxMemoryPreviewBytes)
						for i, line := range lines {
							buildMemoryReadOnlyLine(c, p, i, line)
						}
						if truncated {
							feedback.Banner(c, p, feedback.BannerSpec{
								Key:    "ext-mem-truncated",
								Tone:   feedback.BannerInfo,
								Icon:   ic.Alert,
								Detail: fmt.Sprintf("内容较长，仅预览前 %d 行（上限 %d KiB）；请点击下方「%s」查看完整文件。", len(lines), maxMemoryPreviewBytes/1024, lbl.OpenExternal),
							})
						}
					})
				}).Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft)

				// 底部快捷动作：复制 / 外部打开 / 关闭
				ui.Row(c.Key("ext-mem-footer")).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
					if host.OnCopyText != nil && st.Content != "" {
						action.Button(c, p, action.ButtonSpec{
							Key:   "ext-mem-copy",
							Label: lbl.Copy,
							Icon:  ic.Copy,
							Tone:  action.ToneOutline,
							Size:  action.SizeMD,
							OnClick: func() {
								host.OnCopyText(st.Content)
							},
						})
					}
					if host.OnOpenPath != nil && st.Path != "" {
						action.Button(c, p, action.ButtonSpec{
							Key:   "ext-mem-open-ext",
							Label: lbl.OpenExternal,
							Icon:  ic.ExternalLink,
							Tone:  action.ToneOutline,
							Size:  action.SizeMD,
							OnClick: func() {
								if err := host.OnOpenPath(st.Path); err != nil {
									st.LoadError = err.Error()
								}
							},
						})
					}
					ui.Spacer(c)
					overlay.DialogActionButton(c, p, "ext-mem-close", lbl.Close, overlay.DialogToneSecondary, false, st.Close)
				})
			})
		},
	})
}

// sliceMemoryPreviewLines 按最大行数与最大字节数安全截断记忆正文（不撕裂 UTF-8，且零全量扫描大文件）。
func sliceMemoryPreviewLines(content string, maxLines, maxBytes int) ([]string, bool) {
	if maxLines <= 0 {
		maxLines = maxMemoryPreviewLines
	}
	if maxBytes <= 0 {
		maxBytes = maxMemoryPreviewBytes
	}
	truncated := false
	src := content
	if len(src) > maxBytes {
		cut := maxBytes
		for cut > 0 && !utf8.RuneStart(src[cut]) {
			cut--
		}
		src = src[:cut]
		truncated = true
	}
	lines := make([]string, 0, min(maxLines, 64))
	rest := src
	for {
		if len(lines) >= maxLines {
			truncated = true
			break
		}
		idx := strings.IndexByte(rest, '\n')
		if idx < 0 {
			lines = append(lines, strings.TrimSuffix(rest, "\r"))
			break
		}
		lines = append(lines, strings.TrimSuffix(rest[:idx], "\r"))
		rest = rest[idx+1:]
	}
	return lines, truncated
}

func buildMemoryReadOnlyLine(c *ui.Context, p theme.Palette, idx int, line string) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		ui.Box(c.Key(fmt.Sprintf("ext-mem-ln-%d", idx))).Height(theme.Space4)
		return
	}
	if strings.HasPrefix(trimmed, "#") {
		heading := strings.TrimSpace(strings.TrimLeft(trimmed, "#"))
		ui.Text(c, heading).FontSize(theme.FontTitle).FontWeight(theme.WeightSemibold).
			LineHeight(1.45).TextColor(p.Ink)
		return
	}
	ui.Text(c, line).FontSize(theme.FontBody).LineHeight(1.55).TextColor(p.InkMuted)
}

func memoryKindLabel(kind string) string {
	switch kind {
	case "user":
		return "个人记忆"
	case "learned":
		return "项目经验"
	case "summary":
		return "自动摘要"
	default:
		return "记忆文件"
	}
}
