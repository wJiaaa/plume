// chat_markdown_code.go 负责编辑器主题映射、一体化全宽代码块与零抖动零遮罩的复制/终端运行工具栏。
package markdown

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/codetheme"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// plumeEditorTheme 返回与 Plume 色板和所选浅/深代码主题一致的 MyGo editor.Theme，供文件预览、Git Diff 与审批卡共用。
func (a *view) plumeEditorTheme(p theme.Palette, bg ui.Color) *editor.Theme {
	ct := codetheme.SyntaxColors(p, bg, a.Prefs.CodeLightThemeID(), a.Prefs.CodeDarkThemeID())
	fg := ct.Text
	ct.LineNumber = fg.Alpha(0.45)
	ct.ActiveLineNumber = fg
	ct.ActiveLine = fg.Alpha(0.04)
	ct.Selection = p.Accent.Alpha(0.24)
	ct.InactiveSelection = fg.Alpha(0.10)
	ct.Cursor = fg
	ct.IndentGuide = fg.Alpha(0.10)
	ct.ActiveIndentGuide = fg.Alpha(0.22)
	if ct.Added.A == 0 {
		ct.Added = p.Ok
	}
	if ct.Deleted.A == 0 {
		ct.Deleted = p.Danger
	}
	ct.Modified = p.Accent
	return ct
}

func isRunnableShellLang(lang string) bool {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "bash", "sh", "zsh", "shell", "console", "terminal":
		return true
	default:
		return false
	}
}

func codeBlockHasRunnableShell(b *markdown.CodeBlockView) bool {
	if !isRunnableShellLang(b.Language) {
		return false
	}
	n := b.LineCount()
	for k := 0; k < n; k++ {
		trimmed := strings.TrimSpace(b.Line(k))
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "$ ") {
			trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "$ "))
		}
		if trimmed != "" {
			return true
		}
	}
	return false
}

// buildCodeBlock 渲染一体化全宽圆角代码块（流式与完成态始终保持全宽零横向跳变）；
// 右上角提供固定宽度槽位、零遮罩零重影的复制按钮（点击对勾弹性弹出、1800ms 自动复原）与可执行 Shell 的终端运行按钮。
func (a *view) buildCodeBlock(c *ui.Context, b *markdown.CodeBlockView, p theme.Palette, msgID int, sessionID, paneID string) {
	if a.tryBuildChoicesBlock(c, b, p, msgID, sessionID, paneID) {
		return
	}
	if a.tryBuildPluginCodeBlock(c, b, p, msgID, sessionID, paneID) {
		return
	}
	m := locales.In(c.Locale())
	th := a.replyMarkdownTheme(p)
	cs := a.Prefs.CodeStyle()
	codeSize := cs.FontSize
	letterSpacing := cs.LetterSpacingEm
	copyKey := fmt.Sprintf("%d:%d", msgID, b.Index)
	if paneID != "" {
		copyKey = fmt.Sprintf("%s:%d:%d", paneID, msgID, b.Index)
	}
	runnable := codeBlockHasRunnableShell(b)
	reduced := a.ReduceMotion(c)

	codeInk := p.Ink
	if th.CodeColors != nil && th.CodeColors.Text.A > 0 {
		codeInk = th.CodeColors.Text
	}
	box := ui.Column(c.Key("mdcode-"+copyKey)).FillWidth().Margin(4, 0).
		Background(th.CodeBlockBackground).Border(1, th.CodeBlockBorder).Radius(th.CodeBlockRadius).Clip()

	box.Children(func() {
		ui.Row(c).FillWidth().Height(36).Padding(4, 8, 0, 16).Gap(6).AlignItems(ui.Center).Children(func() {
			langLabel := strings.ToLower(strings.TrimSpace(b.Language))
			if langLabel != "" {
				ui.Text(c, langLabel).Font("monospace").FontSize(12).TextColor(codeInk.Alpha(0.50)).SingleLine().Unselectable().Shrink(1).MinWidth(0)
			}
			ui.Spacer(c)
			if runnable {
				runBtn := ui.ButtonBase(c.Key("code-run-"+copyKey)).Size(26, 26).Radius(p.RSM).Center().
					Cursor(ui.CursorPointer).Label(m.MdRunInTerminal()).Tooltip(m.MdRunInTerminal())
				runBg := ui.Transparent
				runFg := codeInk.Alpha(0.76)
				if runBtn.Pressed() {
					runBg = codeInk.Alpha(0.12)
					runFg = codeInk
				} else if runBtn.Hovered() {
					runBg = codeInk.Alpha(0.07)
					runFg = codeInk
				}
				p.Hover(runBtn.Background(runBg))
				theme.ApplyPressMotion(runBtn, runBtn.Pressed(), reduced)
				runBtn.Children(func() {
					kit.AnimatedIcon(c, "code-run-ico-"+copyKey, icons.Play, 12, runFg, runBtn.Hovered(), reduced)
				})
				if runBtn.Clicked() {
					a.host.RunCommandInTerminal(c, b.Code())
				}
			}

			// 锁定按钮固定宽度容纳「复制」与「已复制」中更宽者，杜绝切换时按钮左缘横向跳动；
			// 图标与文案通过状态分离 Key 干脆切换，彻底消除白色渐隐遮罩、新旧叠影与颜色错拍。
			copyLabel := m.CommonCopy()
			copiedLabel := m.CommonCopied()
			wCopy, _ := c.MeasureText(0, ui.Span{Text: copyLabel, Size: 12})
			wCopied, _ := c.MeasureText(0, ui.Span{Text: copiedLabel, Size: 12})
			stableBtnW := float32(math.Ceil(float64(max(wCopy, wCopied)))) + 40

			copyBtn := ui.ButtonBase(c.Key("code-copy-"+copyKey)).Height(26).Width(stableBtnW).Padding(0, 8).Radius(p.RSM).
				Justify(ui.Center).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(m.MdCopyCode()).Tooltip(m.MdCopyCode())
			p.Hover(copyBtn)
			copiedUntil := ui.Local(copyBtn, "copy-until", func() time.Time { return time.Time{} })
			if copyBtn.Clicked() {
				copyCode := b.Code()
				if !b.Open {
					copyCode = strings.TrimSuffix(copyCode, "\n")
				}
				c.WriteClipboard(copyCode)
				*copiedUntil = c.Now().Add(kit.CopyFeedbackDuration)
			}
			copied := c.Now().Before(*copiedUntil)
			if copied {
				c.After(copiedUntil.Sub(c.Now()))
			}
			copyFg := codeInk.Alpha(0.76)
			copyBg := ui.Transparent
			if copyBtn.Pressed() {
				copyBg = codeInk.Alpha(0.12)
				copyFg = codeInk
			} else if copyBtn.Hovered() {
				copyBg = codeInk.Alpha(0.07)
				copyFg = codeInk
			}
			copyBtn.Background(copyBg)
			theme.ApplyPressMotion(copyBtn, copyBtn.Pressed(), reduced)

			copyIcon, copyText, stateTag := icons.Copy, copyLabel, "copy"
			if copied {
				copyIcon, copyText, stateTag = icons.Check, copiedLabel, "copied"
				copyFg = p.Ok
			}
			copyBtn.Children(func() {
				ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
					if !copied {
						kit.AnimatedIcon(c, "code-copy-ico-"+copyKey+"-copy", icons.Copy, 13.5, copyFg, copyBtn.Hovered(), reduced)
					} else {
						icoSlot := ui.Box(c.Key("code-copy-ico-"+copyKey+"-copied")).Size(13.5, 13.5).Center().Shrink(0)
						if !reduced {
							popped := ui.Local(icoSlot, "pop", func() bool { return false })
							if !*popped {
								*popped = true
								icoSlot.Scale(0.68, 0.68)
								c.AnimationFrame()
							} else {
								icoSlot.AnimatePose(ui.Pose{Scale: 1}, ui.Animation{Spring: ui.SpringOptions{Duration: 220 * time.Millisecond, Bounce: 0.22}})
							}
						}
						icoSlot.Children(func() {
							ui.Icon(c, copyIcon).Size(13.5, 13.5).TextColor(copyFg)
						})
					}
					ui.Text(c.Key("code-copy-txt-"+copyKey+"-"+stateTag), copyText).FontSize(12).TextColor(copyFg).SingleLine().Unselectable()
				})
			})
		})

		ui.Column(c).FillWidth().Padding(4, 2, 8, 2).FontSize(codeSize).Children(func() {
			bodyEl := b.BodyWithFontSize(c, codeSize)
			if letterSpacing != 0 {
				bodyEl.LetterSpacing(letterSpacing)
			}
		})
	})
}

func (a *view) tryBuildPluginCodeBlock(c *ui.Context, b *markdown.CodeBlockView, p theme.Palette, msgID int, sessionID, paneID string) bool {
	if b == nil || b.Open || strings.TrimSpace(b.Language) == "" || a == nil || a.RT == nil || a.RT.Plugins == nil {
		return false
	}
	blockID := fmt.Sprintf("%d:%d", msgID, b.Index)
	if paneID != "" {
		blockID = fmt.Sprintf("%s:%d:%d", paneID, msgID, b.Index)
	}
	popout, windowID, newWV := state.ResolveSessionWebViewTarget(a.App, c, nil)
	req := stateplugins.CodeBlockReq{
		SessionID:     sessionID,
		BlockID:       blockID,
		Language:      strings.TrimSpace(b.Language),
		Code:          strings.TrimSuffix(b.Code(), "\n"),
		Popout:        popout,
		WindowID:      windowID,
		NewWebView:    newWV,
		BuildFallback: func() {},
	}
	cb := a.RT.Plugins.FindCodeBlockContributor(req)
	if cb == nil {
		return false
	}
	rendered := false
	ui.Column(c.Key("plugin-codeblock-"+blockID)).FillWidth().Margin(3, 0).Children(func() {
		rendered = cb.BuildCodeBlock(c, p, req)
	})
	if rendered && a.host.OnPluginCodeBlockRendered != nil {
		a.host.OnPluginCodeBlockRendered(paneID, blockID)
	}
	return rendered
}
