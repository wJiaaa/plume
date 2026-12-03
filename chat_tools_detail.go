// chat_tools_detail.go 渲染工具调用展开详情、路径头、命令代码框、JSON 框与输出滚动区。
package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/locales"
)

func (a *app) buildToolCallDetail(c *ui.Context, itemKey string, tc *toolCallEntry, cwd string, p palette) {
	m := locales.In(c.Locale())
	rawInput := tc.effectiveInput()
	ui.Column(c.Key(itemKey + "-detail")).FillWidth().Gap(6).Children(func() {
		// 1. edit / write 带前后文本：路径行 + 内嵌 DiffView（DiffBars 左缘色条 + 词级差异）。
		if tc.diffPath != "" && (tc.diffOld != "" || tc.diffNew != "") {
			if tc.diffState == nil {
				tc.diffState, tc.diffFits, tc.diffTruncated = buildInlineDiffStateWithClamp(tc.diffPath, tc.diffOld, tc.diffNew)
			}
			diffPath := tc.diffPath
			a.buildToolPathHeader(c, itemKey+"-diffpath", relativeDisplayPath(cwd, diffPath), diffPath, p)
			tc.diffState.Indicators = a.prefs.diffIndicators()
			tc.diffState.Theme = a.plumeEditorTheme(p, p.shell)
			tc.diffState.Font = ui.Font{Family: a.resolvedCodeFont(), Size: max(float32(11.5), a.prefs.codeFontSizeValue()-1)}
			tc.diffState.LineHeight = a.prefs.codeLineHeightValue()
			box := ui.Box(c.Key(itemKey+"-diffbox")).FillWidth().Radius(p.rBtn).Border(1, p.lineSoft).Background(tc.diffState.Theme.Background).Clip()
			if !tc.diffFits {
				box.Height(260)
				diffState := tc.diffState
				guardNestedEditorScroll(c, box, diffState.ScrollY)
			}
			box.Children(func() {
				dv := editor.DiffView(c.Key(itemKey+"-diff"), tc.diffState).FillWidth()
				if !tc.diffFits {
					dv.FillHeight()
				}
			})
			if tc.diffTruncated > 0 {
				ui.Text(c, m.ToolDiffTruncatedNotice(tc.diffTruncated)).
					FontSize(11.5).TextColor(p.inkFaint)
			}
			return
		}

		// 2. read 工具：路径头 + 语法高亮只读 editor.View（带独立行号栏，复制不粘行号）。
		if tc.name == "read" {
			fp := tc.ensureParsedArgs().path
			resolved := fp
			if resolved != "" && !filepath.IsAbs(resolved) && cwd != "" {
				resolved = filepath.Join(cwd, resolved)
			}
			if resolved != "" {
				a.buildToolPathHeader(c, itemKey+"-readpath", relativeDisplayPath(cwd, resolved), resolved, p)
			}
			if tc.done && !tc.isError && tc.result != "" {
				if !tc.readEdParsed {
					tc.readEdParsed = true
					if code, _, note, ok := parseReadToolOutput(tc.result); ok {
						buf := editor.NewBuffer(code)
						if lang := editor.LanguageFor(filepath.Base(resolved)); lang != nil {
							buf.SetLanguage(lang)
						}
						visualRows := 0
						for _, line := range strings.Split(code, "\n") {
							visualRows += max(1, (len(line)+71)/72)
						}
						fit := visualRows <= 18
						tc.readEdFits = fit
						tc.readEdTailNote = note
						tc.readEdState = &editor.State{
							Buffer:          buf,
							ReadOnly:        true,
							SoftWrap:        true,
							LineNumbers:     editor.LineNumbersOn,
							NoFolding:       true,
							NoActiveLine:    true,
							NoScrollPastEnd: true,
							FitContent:      fit,
						}
					}
				}
				if tc.readEdState != nil {
					tc.readEdState.Theme = a.plumeEditorTheme(p, p.shell)
					tc.readEdState.Font = ui.Font{Family: a.resolvedCodeFont(), Size: max(float32(11.5), a.prefs.codeFontSizeValue()-1)}
					tc.readEdState.LineHeight = a.prefs.codeLineHeightValue()
					edBox := ui.Box(c.Key(itemKey+"-readbox")).FillWidth().Radius(p.rBtn).Border(1, p.lineSoft).Background(tc.readEdState.Theme.Background).Clip()
					if !tc.readEdFits {
						edBox.Height(260)
						readEdState := tc.readEdState
						guardNestedEditorScroll(c, edBox, readEdState.ScrollY)
					}
					edBox.Children(func() {
						ev := editor.View(c.Key(itemKey+"-readview"), tc.readEdState).FillWidth()
						if !tc.readEdFits {
							ev.FillHeight()
						}
					})
					if tc.readEdTailNote != "" {
						ui.Text(c, tc.readEdTailNote).FontSize(12).TextColor(p.inkFaint)
					}
					return
				}
			}
		}

		// 3. bash 命令框（对齐 CommandBox：$ 淡色前缀 + shell 词法着色 + 悬停复制按钮）。
		if tc.name == "bash" {
			cmd := tc.ensureParsedArgs().command
			if cmd != "" {
				a.buildCommandCodeBox(c, itemKey+"-cmd", cmd, &tc.copiedUntil, p)
			}
		} else if tc.name != "read" && len(rawInput) > 0 && string(bytes.TrimSpace(rawInput)) != "{}" {
			// 4. 通用工具（ls / glob / grep 等）：展示带 JSON 词法着色的参数框（对齐 JsonBox）。
			a.buildJSONCodeBox(c, itemKey+"-args", rawInput, p)
		}

		// 5. 输出区：运行中展示实时流式输出 + 计时；完成后展示带悬停复制键的输出框（上限 20,000 字）。
		const maxOutputRunes = 20000
		if !tc.done {
			if tc.liveOutput != "" {
				a.buildToolOutputBox(c, itemKey+"-liveout", tc.liveOutput, false, &tc.outCopiedUntil, maxOutputRunes, p)
			}
			elapsedText := m.ToolWaitingOutput()
			if !tc.startedAt.IsZero() {
				elapsed := max(time.Duration(0), c.Now().Sub(tc.startedAt))
				c.After(time.Second - elapsed%time.Second)
				elapsedText = m.ToolRunningElapsed(formatElapsed(elapsed))
			}
			ui.Text(c, elapsedText).FontSize(12).TextColor(p.inkFaint).FontFeatures("tnum")
			return
		}
		if tc.result != "" {
			a.buildToolOutputBox(c, itemKey+"-out", tc.result, tc.isRealFailure(), &tc.outCopiedUntil, maxOutputRunes, p)
			return
		}
		switch tc.status {
		case "stopped":
			ui.Text(c, m.ToolStatusStopped()).FontSize(12).TextColor(p.inkFaint)
		case "denied":
			ui.Text(c, m.ToolStatusCanceled()).FontSize(12).TextColor(p.inkFaint)
		default:
			ui.Text(c, m.ToolNoOutput()).FontSize(12).TextColor(p.inkFaint)
		}
	})
}

func (a *app) buildToolOutputBox(c *ui.Context, key, raw string, isErr bool, copiedUntil *time.Time, maxRunes int, p palette) {
	m := locales.In(c.Locale())
	out := raw
	if r := []rune(out); len(r) > maxRunes {
		out = string(r[:maxRunes]) + "\n" + m.ToolOutputTruncatedNotice()
	}
	col := p.ink
	if isErr {
		col = p.danger
	}
	copied := copiedUntil != nil && c.Now().Before(*copiedUntil)
	if copied {
		c.After(copiedUntil.Sub(c.Now()))
	}
	// 对齐旧 Plume ToolBody.tsx Output：输出区无背景色、无外框，直接以等宽文本呈现。
	wrap := ui.Box(c.Key(key + "-wrap")).FillWidth()
	hovered := wrap.Hovered()
	wrap.Children(func() {
		sc := ui.Scroll(c.Key(key + "-scroll")).FillWidth().MaxHeight(300)
		guardNestedScroll(sc)
		sc.Children(func() {
			// 右侧为滚动条轨道（8px）与悬停复制按钮（22px，Right(15)）留出余量，避免互相遮挡。
			ui.Box(c).FillWidth().Padding(2, 40, 2, 2).Children(func() {
				ui.Text(c, out).Font(a.resolvedCodeFont()).FontSize(max(float32(11.5), a.prefs.codeFontSizeValue()-1)).
					LineHeight(1.5).TextColor(col).Selectable()
			})
		})
		if hovered || copied {
			btn, _ := copyIconButton(c, p, copyButtonSpec{
				key:      key + "-copy",
				label:    m.ToolCopyOutput(),
				text:     raw,
				until:    copiedUntil,
				size:     22,
				iconSize: 12,
				radius:   p.rSM,
			})
			btn.Absolute().Top(2).Right(15)
		}
	})
}

func (a *app) buildToolPathHeader(c *ui.Context, key, shownPath, openPath string, p palette) {
	m := locales.In(c.Locale())
	btn := ui.ButtonBase(c.Key(key)).AlignSelf(ui.Start).MaxWidthPercent(100).Height(22).Padding(0, 4).
		Radius(p.rSM).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(m.ToolOpenFileLabel(shownPath)).Tooltip(m.ToolOpenInPreviewTooltip())
	p.hover(btn)
	fg := p.inkFaint
	if btn.Hovered() {
		btn.Background(p.cardHover)
		fg = p.ink
	}
	btn.Children(func() {
		ui.Text(c, shownPath).Font("monospace").FontSize(11.5).TextColor(fg).SingleLine().TruncateMiddle()
	})
	btn.OnClick(func() { a.openFilePreview(c, openPath) })
}

func (a *app) buildCommandCodeBox(c *ui.Context, key, cmd string, copiedUntil *time.Time, p palette) {
	m := locales.In(c.Locale())
	// 右侧常驻留出复制按钮的位置：按钮悬停才出现，若参与排版会挤窄命令文字、让折行来回跳。
	// 对齐旧 Plume CommandBox：沿用页面底色，不铺 Markdown 代码块的下沉灰底。
	box := ui.Row(c.Key(key)).FillWidth().Padding(6, 32, 6, 10).Gap(6).Radius(p.rBtn).
		Border(1, p.lineSoft).AlignItems(ui.Start)
	copied := copiedUntil != nil && c.Now().Before(*copiedUntil)
	if copied {
		c.After(copiedUntil.Sub(c.Now()))
	}
	codeFont := a.resolvedCodeFont()
	codeSize := max(float32(11.5), a.prefs.codeFontSizeValue()-1)
	spans := tokenizeShellSpans(cmd, codeFont, codeSize, a.replyMarkdownTheme(p).CodeColors, p)
	box.Children(func() {
		ui.Text(c, "$").Font(codeFont).FontSize(codeSize).LineHeight(1.5).TextColor(p.inkFaint).Shrink(0)
		ui.RichText(c, spans...).LineHeight(1.5).Selectable().Grow(1).MinWidth(0)
		if box.Hovered() || copied {
			btn, _ := copyIconButton(c, p, copyButtonSpec{
				key:      key + "-copy",
				label:    m.ToolCopyCommand(),
				text:     cmd,
				until:    copiedUntil,
				size:     22,
				iconSize: 12,
				radius:   p.rSM,
			})
			btn.Absolute().Top(6).Right(6)
		}
	})
}

func (a *app) buildJSONCodeBox(c *ui.Context, key string, raw json.RawMessage, p palette) {
	var pretty bytes.Buffer
	src := strings.TrimSpace(string(raw))
	if json.Indent(&pretty, raw, "", "  ") == nil {
		src = pretty.String()
	}
	if src == "" || src == "{}" {
		return
	}
	codeSize := max(float32(11.5), a.prefs.codeFontSizeValue()-1)
	spans := tokenizeJSONSpans(src, a.resolvedCodeFont(), codeSize, a.replyMarkdownTheme(p).CodeColors, p)
	sc := ui.Scroll(c.Key(key)).FillWidth().MaxHeight(160).Radius(p.rBtn).Border(1, p.lineSoft)
	guardNestedScroll(sc)
	sc.Children(func() {
		ui.Box(c).FillWidth().Padding(7, 10).Children(func() {
			ui.RichText(c, spans...).LineHeight(1.5).Selectable()
		})
	})
}
