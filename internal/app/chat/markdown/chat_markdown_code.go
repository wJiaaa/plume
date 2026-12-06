// chat_markdown_code.go 负责编辑器主题映射、流式代码块宽度生长动画与复制/终端运行工具栏。
package markdown

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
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

type codeBlockWidthKey int

type codeBlockGrowState struct {
	wasStreaming    bool
	peakW           float32
	measuredLines   int
	measuredLastLen int
	longestW        float32
	lastParentW     float32
	gen             int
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

// buildCodeBlock 对齐 Plume .markdown-code + growing-width.ts：没有标题栏、默认自动换行、流式未闭合也允许复制；
// 流式写入期间平滑缓动代码框宽度增长（不超过父栏宽），结束后放开为自然自适应宽；
// 右上角提供复制按钮，可执行 shell 代码块在复制左侧增加「在终端运行」▶ 按钮。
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

	host := ui.Column(c.Key("mdcode-host-" + copyKey)).FillWidth().AlignItems(ui.Start)
	parentW := host.LayoutBounds().W
	streaming := markdown.StreamingActive(c) && b.Open
	gs := ui.Local(host, "mdcode-grow", func() codeBlockGrowState { return codeBlockGrowState{} })

	var boxWidth, codeTargetW float32
	growing := false
	if reduced {
		gs.wasStreaming = false
		gs.peakW = 0
		gs.measuredLines = 0
		gs.measuredLastLen = 0
		gs.longestW = 0
	} else if streaming || gs.wasStreaming {
		capW := parentW
		if capW <= 0 {
			capW = a.ChatMaxWidth()
		}
		pad := codeSize * th.CodeBlockPadding
		buttonsW := float32(36) // 右侧按钮簇：左距 4 + 复制 24 + 右距 8
		if runnable {
			buttonsW += 26 // 终端运行 24 + 间距 2
		}
		extraW := 2*pad + buttonsW + 4 // 左右边框 2 + 亚像素余量 2
		codeFont := th.CodeFont
		if codeFont == "" {
			codeFont = "monospace"
		}
		measureSize := codeSize
		lineCount := b.LineCount()
		lastLineLen := 0
		if lineCount > 0 {
			lastLineLen = len(b.Line(lineCount - 1))
		}
		if lineCount < gs.measuredLines ||
			(lineCount == gs.measuredLines && lastLineLen < gs.measuredLastLen) ||
			(parentW > 0 && gs.lastParentW > 0 && parentW > gs.lastParentW+1 && gs.longestW+extraW >= gs.lastParentW) {
			gs.measuredLines = 0
			gs.measuredLastLen = 0
			gs.longestW = 0
		}
		if (lineCount > gs.measuredLines || (lineCount == gs.measuredLines && lastLineLen > gs.measuredLastLen)) &&
			(capW <= 0 || gs.longestW+extraW < capW) {
			// 流式代码块单调追加，从上次末行起增量测量即可。
			startLine := max(0, gs.measuredLines-1)
			for k := startLine; k < lineCount; k++ {
				line := strings.TrimRight(b.Line(k), "\r")
				if line != "" {
					w, _ := c.MeasureText(0, ui.Span{Text: line, Font: codeFont, Size: measureSize, LetterSpacing: letterSpacing * measureSize})
					if w > gs.longestW {
						gs.longestW = w
					}
					if capW > 0 && gs.longestW+extraW >= capW {
						break
					}
				}
			}
			gs.measuredLines = lineCount
			gs.measuredLastLen = lastLineLen
		}
		naturalW := gs.longestW + extraW
		if streaming {
			gs.wasStreaming = true
			gs.peakW = max(gs.peakW, naturalW)
		}
		targetW := gs.peakW
		if !streaming {
			targetW = max(gs.peakW, naturalW)
		}
		if capW > 0 && targetW > capW {
			targetW = capW
		}
		if parentW > 0 && gs.lastParentW > 0 && math.Abs(float64(parentW-gs.lastParentW)) > 1 {
			gs.gen++
		}
		if parentW > 0 {
			gs.lastParentW = parentW
		}
		animW := host.AnimateTo(codeBlockWidthKey(gs.gen), targetW, ui.Animation{Duration: anim.PlumeDurationBase, Ease: anim.EasePlumeOut})
		moving := math.Abs(float64(animW-targetW)) > 0.5
		if streaming || moving {
			boxWidth = animW
			growing = moving
			codeTargetW = max(float32(0), targetW-buttonsW-2)
		} else {
			gs.wasStreaming = false
			gs.peakW = 0
			gs.measuredLines = 0
			gs.measuredLastLen = 0
			gs.longestW = 0
			gs.gen++
		}
	}

	host.Children(func() {
		box := ui.Row(c.Key("mdcode-"+copyKey)).AlignSelf(ui.Start).MaxWidthPercent(100).AlignItems(ui.Start).Margin(3, 0).
			Background(th.CodeBlockBackground).Border(1, th.CodeBlockBorder).Radius(th.CodeBlockRadius).Clip().
			// MyGo 的代码体顶上只留 0.25em，补到上下各 12px。
			Padding(12-0.25*codeSize, 0, 0, 0)
		if boxWidth > 0 {
			box.Width(boxWidth)
		}
		box.Children(func() {
			codeCol := ui.Column(c).Grow(1).MinWidth(0).FontSize(codeSize)
			renderCodeBody := func() {
				bodyEl := b.BodyWithFontSize(c, codeSize)
				if letterSpacing != 0 {
					bodyEl.LetterSpacing(letterSpacing)
				}
			}
			if growing && codeTargetW > 0 {
				// 宽度过渡期间按目标宽排版并裁切右沿，避免过渡中途被夹出多余折行把高度顶跳（对齐 markdown.css）。
				codeCol.Clip().Children(func() {
					ui.Column(c).Width(codeTargetW).Shrink(0).Children(renderCodeBody)
				})
			} else {
				codeCol.Children(renderCodeBody)
			}

			// 按钮与第一行代码居中对齐，图标前景色取自当前代码块前景色以确保自定义深浅代码主题下清晰可读。
			codeInk := p.Ink
			if th.CodeColors != nil && th.CodeColors.Text.A > 0 {
				codeInk = th.CodeColors.Text
			}
			topPad := max(float32(0), 10.5-(12-0.25*codeSize))
			ui.Row(c).Shrink(0).Padding(topPad, 8, 0, 4).Gap(2).AlignItems(ui.Center).Children(func() {
				if runnable {
					runBtn := ui.ButtonBase(c.Key("code-run-"+copyKey)).Size(24, 24).Radius(p.RSM).Center().
						Cursor(ui.CursorPointer).Label(m.MdRunInTerminal()).Tooltip(m.MdRunInTerminal())
					runBg := ui.Transparent
					if runBtn.Hovered() {
						runBg = codeInk.Alpha(0.08)
					}
					p.Hover(runBtn.Background(runBg))
					runBtn.Children(func() {
						ui.Icon(c, icons.Play).Size(12, 12).TextColor(codeInk.Alpha(0.70))
					})
					if runBtn.Clicked() {
						a.host.RunCommandInTerminal(c, b.Code())
					}
				}

				copyBtn := ui.ButtonBase(c.Key("code-copy-"+copyKey)).Size(24, 24).Radius(p.RSM).Center().
					Cursor(ui.CursorPointer).Label(m.MdCopyCode()).Tooltip(m.MdCopyCode())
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
				copyFg := codeInk.Alpha(0.65)
				copyBg := ui.Transparent
				if copyBtn.Hovered() {
					copyBg = codeInk.Alpha(0.08)
					copyFg = codeInk
				}
				copyBtn.Background(copyBg)
				copyIcon := icons.Copy
				if copied {
					copyIcon = icons.Check
					copyFg = p.Ok
				}
				copyBtn.Children(func() {
					ui.Icon(c, copyIcon).Size(13.5, 13.5).TextColor(copyFg)
				})
			})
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
