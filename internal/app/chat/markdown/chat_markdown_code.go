// chat_markdown_code.go 负责编辑器主题映射、一体化全宽代码块与零抖动零遮罩的复制/终端运行工具栏。
package markdown

import (
	"fmt"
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
	const codeCollapseThreshold = 22
	const codePreviewLines = 16
	lineCount := b.LineCount()
	canFold := !b.Open && lineCount > codeCollapseThreshold

	box := ui.Column(c.Key("mdcode-"+copyKey)).FillWidth().Margin(4, 0).
		Background(th.CodeBlockBackground).Border(1, th.CodeBlockBorder).Radius(th.CodeBlockRadius).Clip()
	expanded := ui.Local(box, "mdcode-expanded", func() bool { return false })

	box.Children(func() {
		ui.Row(c).FillWidth().Height(36).Padding(0, 8, 0, 14).Gap(6).AlignItems(ui.Center).Children(func() {
			langLabel := strings.ToLower(strings.TrimSpace(b.Language))
			if langLabel != "" {
				ui.Text(c, langLabel).Font("monospace").FontSize(12).TextColor(codeInk.Alpha(0.55)).SingleLine().Unselectable().Shrink(1).MinWidth(0)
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

			copyCode := b.Code()
			if !b.Open {
				copyCode = strings.TrimSuffix(copyCode, "\n")
			}
			kit.CopyPillButton(c, p, kit.CopyPillSpec{
				Key:        "code-copy-" + copyKey,
				Label:      m.MdCopyCode(),
				Tooltip:    m.MdCopyCode(),
				CopyText:   m.CommonCopy(),
				CopiedText: m.CommonCopied(),
				Text:       copyCode,
				Height:     26,
				FontSize:   12,
				IconSize:   13.5,
				Radius:     p.RSM,
				Ink:        codeInk,
			})
		})
		ui.Box(c).FillWidth().Height(1).Background(th.CodeBlockBorder.Alpha(0.68))

		bodyWrap := ui.Column(c).FillWidth().Padding(8, 2, 10, 2).FontSize(codeSize)
		if canFold && !*expanded {
			previewH := float32(codePreviewLines)*codeSize*th.CodeLineHeight + 18
			bodyWrap.MaxHeight(previewH).ClipY()
		}
		bodyWrap.Children(func() {
			bodyEl := b.BodyWithFontSize(c, codeSize)
			if letterSpacing != 0 {
				bodyEl.LetterSpacing(letterSpacing)
			}
		})
		if canFold {
			ui.Box(c).FillWidth().Height(1).Background(th.CodeBlockBorder.Alpha(0.68))
			en := strings.HasPrefix(strings.ToLower(c.Locale()), "en")
			toggleLabel := fmt.Sprintf("展开全部（共 %d 行）", lineCount)
			if en {
				toggleLabel = fmt.Sprintf("Show all (%d lines)", lineCount)
			}
			if *expanded {
				toggleLabel = "收起"
				if en {
					toggleLabel = "Collapse"
				}
			}
			btn := ui.ButtonBase(c.Key("mdcode-toggle-"+copyKey)).FillWidth().Height(28).Padding(0, 10).Gap(4).
				Justify(ui.Center).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(toggleLabel).Expanded(*expanded)
			bg, fg := ui.Transparent, p.InkMuted
			if btn.Hovered() {
				bg, fg = p.CardHover, p.Ink
			}
			p.Hover(btn.Background(bg)).Children(func() {
				ui.Text(c, toggleLabel).FontSize(11.5).TextColor(fg).SingleLine()
				deg := float32(0)
				if *expanded {
					deg = 180
				}
				ic := ui.Icon(c, icons.ChevronDown).Size(12, 12).TextColor(fg).Shrink(0)
				theme.AnimatePoseOrInstant(ic, ui.Pose{Rotate: deg}, ui.Animation{
					Duration: 120 * time.Millisecond,
					Ease:     theme.EasePlumeOut,
				}, reduced)
			})
			btn.OnClick(func() { *expanded = !*expanded })
		}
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
