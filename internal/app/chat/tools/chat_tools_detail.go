// chat_tools_detail.go 渲染工具调用展开详情、路径头、命令代码框、JSON 框与输出滚动区。
package tools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	chatmd "plume/internal/app/chat/markdown"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildToolCallDetail(c *ui.Context, sessionID, itemKey string, tc *state.ToolCallEntry, cwd string, p theme.Palette) {
	m := locales.In(c.Locale())
	rawInput := tc.EffectiveInput()
	ui.Column(c.Key(itemKey + "-detail")).FillWidth().Gap(6).Children(func() {
		// 1. edit / write 带前后文本：路径行 + 内嵌 DiffView（DiffBars 左缘色条 + 词级差异）。
		if tc.DiffPath != "" && (tc.DiffOld != "" || tc.DiffNew != "") {
			if tc.DiffState == nil {
				tc.DiffState, tc.DiffFits, tc.DiffTruncated = buildInlineDiffStateWithClamp(tc.DiffPath, tc.DiffOld, tc.DiffNew)
			}
			diffPath := tc.DiffPath
			a.buildToolPathHeader(c, itemKey+"-diffpath", kit.RelativeDisplayPath(cwd, diffPath), diffPath, p)
			tc.DiffState.Indicators = a.Prefs.DiffIndicators()
			tc.DiffState.Theme = chatmd.PlumeEditorTheme(a.App, p, p.Shell)
			tc.DiffState.Font = ui.Font{Family: a.ResolvedCodeFont(), Size: max(float32(11.5), a.Prefs.CodeFontSizeValue()-1)}
			tc.DiffState.LineHeight = a.Prefs.CodeLineHeightValue()
			box := ui.Box(c.Key(itemKey+"-diffbox")).FillWidth().Radius(p.RBtn).Border(1, p.LineSoft).Background(tc.DiffState.Theme.Background).Clip()
			if !tc.DiffFits {
				box.Height(260)
				diffState := tc.DiffState
				kit.GuardNestedEditorScroll(c, box, diffState.ScrollY)
			}
			box.Children(func() {
				dv := editor.DiffView(c.Key(itemKey+"-diff"), tc.DiffState).FillWidth()
				if !tc.DiffFits {
					dv.FillHeight()
				}
			})
			if tc.DiffTruncated > 0 {
				ui.Text(c, m.ToolDiffTruncatedNotice(tc.DiffTruncated)).
					FontSize(11.5).TextColor(p.InkFaint)
			}
			return
		}

		// 2. read 工具：路径头 + 语法高亮只读 editor.View（带独立行号栏，复制不粘行号）。
		if tc.Name == "read" {
			fp := tc.EnsureParsedArgs().Path
			resolved := fp
			if resolved != "" && !filepath.IsAbs(resolved) && cwd != "" {
				resolved = filepath.Join(cwd, resolved)
			}
			if resolved != "" {
				a.buildToolPathHeader(c, itemKey+"-readpath", kit.RelativeDisplayPath(cwd, resolved), resolved, p)
			}
			if tc.Done && !tc.IsError && tc.Result != "" {
				if !tc.ReadEdParsed {
					tc.ReadEdParsed = true
					if code, _, note, ok := ParseReadToolOutput(tc.Result); ok {
						buf := editor.NewBuffer(code)
						if lang := editor.LanguageFor(filepath.Base(resolved)); lang != nil {
							buf.SetLanguage(lang)
						}
						visualRows := 0
						for _, line := range strings.Split(code, "\n") {
							visualRows += max(1, (len(line)+71)/72)
						}
						fit := visualRows <= 18
						tc.ReadEdFits = fit
						tc.ReadEdTailNote = note
						tc.ReadEdState = &editor.State{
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
				if tc.ReadEdState != nil {
					tc.ReadEdState.Theme = chatmd.PlumeEditorTheme(a.App, p, p.Shell)
					tc.ReadEdState.Font = ui.Font{Family: a.ResolvedCodeFont(), Size: max(float32(11.5), a.Prefs.CodeFontSizeValue()-1)}
					tc.ReadEdState.LineHeight = a.Prefs.CodeLineHeightValue()
					edBox := ui.Box(c.Key(itemKey+"-readbox")).FillWidth().Radius(p.RBtn).Border(1, p.LineSoft).Background(tc.ReadEdState.Theme.Background).Clip()
					if !tc.ReadEdFits {
						edBox.Height(260)
						readEdState := tc.ReadEdState
						kit.GuardNestedEditorScroll(c, edBox, readEdState.ScrollY)
					}
					edBox.Children(func() {
						ev := editor.View(c.Key(itemKey+"-readview"), tc.ReadEdState).FillWidth()
						if !tc.ReadEdFits {
							ev.FillHeight()
						}
					})
					if tc.ReadEdTailNote != "" {
						ui.Text(c, tc.ReadEdTailNote).FontSize(12).TextColor(p.InkFaint)
					}
					return
				}
			}
		}

		// 3. bash / monitor 命令框与专属结构化详情（协作工具、定时唤醒与后台任务终态）。
		if tc.Name == "bash" || tc.Name == "monitor" {
			cmd := tc.EnsureParsedArgs().Command
			if cmd == "" {
				cmd = ExtractToolJSONString(rawInput, "command")
			}
			if cmd != "" {
				a.buildCommandCodeBox(c, itemKey+"-cmd", cmd, &tc.CopiedUntil, false, p)
			}
		} else if a.buildSpecializedToolMetaRows(c, sessionID, itemKey, tc, p) {
			// 已渲染结构化详情，跳过冗余裸 JSON 框。
		} else if tc.Name != "read" && tc.Name != "bg_delivery" && len(rawInput) > 0 && string(bytes.TrimSpace(rawInput)) != "{}" {
			// 4. 通用工具（ls / glob / grep 等）：展示带 JSON 词法着色的参数框（对齐 JsonBox）。
			a.buildJSONCodeBox(c, itemKey+"-args", rawInput, false, p)
		}
		if bgStatusText, bgStatusCol := a.bgJobTerminalStatusNotice(sessionID, tc, p); bgStatusText != "" {
			ui.Text(c, bgStatusText).FontSize(12).FontWeight(500).TextColor(bgStatusCol)
		}

		// 5. 输出区：运行中展示实时流式输出 + 计时；完成后展示带悬停复制键的输出框（上限 20,000 字）。
		const maxOutputRunes = 20000
		if !tc.Done {
			if tc.LiveOutput != "" {
				a.buildToolOutputBox(c, itemKey+"-liveout", tc.LiveOutput, false, &tc.OutCopiedUntil, maxOutputRunes, p)
			}
			elapsedText := m.ToolWaitingOutput()
			if !tc.StartedAt.IsZero() {
				elapsed := max(time.Duration(0), c.Now().Sub(tc.StartedAt))
				c.After(time.Second - elapsed%time.Second)
				elapsedText = m.ToolRunningElapsed(kit.FormatElapsed(elapsed))
			}
			ui.Text(c, elapsedText).FontSize(12).TextColor(p.InkFaint).FontFeatures("tnum")
			return
		}
		if tc.Result != "" {
			a.buildToolOutputBox(c, itemKey+"-out", tc.Result, tc.IsRealFailure(), &tc.OutCopiedUntil, maxOutputRunes, p)
			return
		}
		switch a.effectiveToolCallStatus(sessionID, tc) {
		case "stopped":
			ui.Text(c, m.ToolStatusStopped()).FontSize(12).TextColor(p.InkFaint)
		case "denied":
			ui.Text(c, m.ToolStatusCanceled()).FontSize(12).TextColor(p.InkFaint)
		case "unanswered":
			ui.Text(c, "没人回答").FontSize(12).TextColor(p.InkFaint)
		default:
			ui.Text(c, m.ToolNoOutput()).FontSize(12).TextColor(p.InkFaint)
		}
	})
}

func (a *view) buildToolOutputBox(c *ui.Context, key, raw string, isErr bool, copiedUntil *time.Time, maxRunes int, p theme.Palette) {
	m := locales.In(c.Locale())
	out := raw
	if r := []rune(out); len(r) > maxRunes {
		out = string(r[:maxRunes]) + "\n" + m.ToolOutputTruncatedNotice()
	}
	col := p.Ink
	if isErr {
		col = p.Danger
	}
	copied := copiedUntil != nil && c.Now().Before(*copiedUntil)
	if copied {
		c.After(copiedUntil.Sub(c.Now()))
	}
	// 对齐旧 Plume ToolBody.tsx Output：输出区无背景色、无外框，直接以等宽文本呈现。
	wrap := ui.Box(c.Key(key + "-wrap")).FillWidth()
	hovered := wrap.Hovered()
	wrap.Children(func() {
		anim.NativeScroll(c, p, key+"-scroll", nil, anim.NativeScrollOptions{
			MaxHeight:   300,
			GuardNested: true,
			Reduced:     a.ReduceMotion(c),
			TopInset:    2,
			BottomInset: 2,
		}, func() {
			// 右侧为滚动条轨道（10px）与悬停复制按钮（22px，Right(15)）留出余量，避免互相遮挡。
			ui.Box(c).FillWidth().Padding(2, 40, 2, 2).Children(func() {
				ui.Text(c, out).Font(a.ResolvedCodeFont()).FontSize(max(float32(11.5), a.Prefs.CodeFontSizeValue()-1)).
					LineHeight(1.5).TextColor(col).Selectable()
			})
		})
		if hovered || copied {
			btn, _ := kit.CopyIconButton(c, p, kit.CopyButtonSpec{
				Key:      key + "-copy",
				Label:    m.ToolCopyOutput(),
				Text:     raw,
				Until:    copiedUntil,
				Size:     22,
				IconSize: 12,
				Radius:   p.RSM,
			})
			btn.Absolute().Top(2).Right(15)
		}
	})
}

func (a *view) buildToolPathHeader(c *ui.Context, key, shownPath, openPath string, p theme.Palette) {
	m := locales.In(c.Locale())
	btn := ui.ButtonBase(c.Key(key)).AlignSelf(ui.Start).MaxWidthPercent(100).Height(22).Padding(0, 4).
		Radius(p.RSM).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(m.ToolOpenFileLabel(shownPath)).Tooltip(m.ToolOpenInPreviewTooltip())
	p.Hover(btn)
	fg := p.InkFaint
	if btn.Hovered() {
		btn.Background(p.CardHover)
		fg = p.Ink
	}
	btn.Children(func() {
		ui.Text(c, shownPath).Font("monospace").FontSize(11.5).TextColor(fg).SingleLine().TruncateMiddle()
	})
	btn.OnClick(func() { a.host.OpenFilePreview(c, openPath) })
}

func (a *view) buildCommandCodeBox(c *ui.Context, key, cmd string, copiedUntil *time.Time, softFill bool, p theme.Palette) {
	m := locales.In(c.Locale())
	// 右侧常驻留出复制按钮的位置：按钮悬停才出现，若参与排版会挤窄命令文字、让折行来回跳。
	box := ui.Row(c.Key(key)).FillWidth().Gap(6).Radius(p.RBtn).AlignItems(ui.Start)
	if softFill {
		box.Padding(7, 30, 7, 10).Background(p.Card)
	} else {
		box.Padding(6, 32, 6, 10).Border(1, p.LineSoft)
	}
	copied := copiedUntil != nil && c.Now().Before(*copiedUntil)
	if copied {
		c.After(copiedUntil.Sub(c.Now()))
	}
	codeFont := a.ResolvedCodeFont()
	codeSize := max(float32(11.5), a.Prefs.CodeFontSizeValue()-1)
	spans := tokenizeShellSpans(cmd, codeFont, codeSize, chatmd.ReplyMarkdownTheme(a.App, p).CodeColors, p)
	box.Children(func() {
		ui.Text(c, "$").Font(codeFont).FontSize(codeSize).LineHeight(1.45).TextColor(p.InkFaint).Shrink(0)
		ui.RichText(c, spans...).LineHeight(1.45).Selectable().Grow(1).MinWidth(0)
		if box.Hovered() || copied {
			btn, _ := kit.CopyIconButton(c, p, kit.CopyButtonSpec{
				Key:      key + "-copy",
				Label:    m.ToolCopyCommand(),
				Text:     cmd,
				Until:    copiedUntil,
				Size:     22,
				IconSize: 12,
				Radius:   p.RSM,
			})
			btn.Absolute().Top(5).Right(5)
		}
	})
}

func (a *view) buildJSONCodeBox(c *ui.Context, key string, raw json.RawMessage, softFill bool, p theme.Palette) {
	var pretty bytes.Buffer
	src := strings.TrimSpace(string(raw))
	if json.Indent(&pretty, raw, "", "  ") == nil {
		src = pretty.String()
	}
	if src == "" || src == "{}" {
		return
	}
	codeSize := max(float32(11.5), a.Prefs.CodeFontSizeValue()-1)
	spans := tokenizeJSONSpans(src, a.ResolvedCodeFont(), codeSize, chatmd.ReplyMarkdownTheme(a.App, p).CodeColors, p)
	sc := anim.NativeScroll(c, p, key, nil, anim.NativeScrollOptions{
		MaxHeight:   160,
		GuardNested: true,
		Reduced:     a.ReduceMotion(c),
		TopInset:    2,
		BottomInset: 2,
	}, func() {
		ui.Box(c).FillWidth().Padding(7, 10).Children(func() {
			ui.RichText(c, spans...).LineHeight(1.45).Selectable()
		})
	}).Radius(p.RBtn)
	if softFill {
		sc.Background(p.Card)
	} else {
		sc.Border(1, p.LineSoft)
	}
}

type detailKVRow struct {
	label string
	value string
}

// buildSpecializedToolMetaRows 为协作工具与定时唤醒工具渲染可读的结构化键值对详情。
func (a *view) buildSpecializedToolMetaRows(c *ui.Context, sessionID, itemKey string, tc *state.ToolCallEntry, p theme.Palette) bool {
	raw := tc.EffectiveInput()
	var rows []detailKVRow
	add := func(label, val string) {
		if strings.TrimSpace(val) != "" {
			rows = append(rows, detailKVRow{label: label, value: strings.TrimSpace(val)})
		}
	}
	switch tc.Name {
	case "read_main_chat":
		add("检索词", ExtractToolJSONString(raw, "query"))
		if start := ExtractToolJSONString(raw, "start"); start != "" {
			add("方向", start)
		}
		if ret, ok := extractToolJSONInt(tc.Details, "returned"); ok {
			tot, _ := extractToolJSONInt(tc.Details, "totalMatches")
			add("返回条数", fmt.Sprintf("%d / %d", ret, tot))
		}
	case "control_main":
		add("动作", ExtractToolJSONString(raw, "action"))
		if extractToolJSONBool(raw, "discardPlan") {
			add("清理计划", "是")
		}
		if q, ok := extractToolJSONInt(tc.Details, "queuedCount"); ok {
			add("排队消息", fmt.Sprintf("%d 条", q))
		}
		if pending, ok := extractToolJSONInt(tc.Details, "pendingChildTasks"); ok && pending > 0 {
			add("待返回子任务", fmt.Sprintf("%d 个", pending))
		}
	case "send_to_session":
		to := ExtractToolJSONString(tc.Details, "toTitle")
		if to == "" {
			to = ExtractToolJSONString(raw, "to")
		}
		add("目标会话", to)
		add("投递状态", ExtractToolJSONString(tc.Details, "fate"))
		add("消息内容", ExtractToolJSONString(raw, "message"))
	case "cron_create", "schedule_wakeup", "cron_delete", "cron_list":
		add("任务编号", ExtractToolJSONString(raw, "id"))
		add("规则", ExtractToolJSONString(raw, "cron"))
		add("原因", ExtractToolJSONString(raw, "reason"))
		add("指令", ExtractToolJSONString(raw, "prompt"))
		if sec, ok := extractToolJSONInt(raw, "delay_seconds"); ok && sec > 0 {
			add("延迟", formatDelaySecondsZH(sec))
		}
		if a.effectiveToolCallStatus(sessionID, tc) == "stopped" {
			add("状态", "已停止")
		}
	default:
		return false
	}
	if len(rows) == 0 {
		return true
	}
	ui.Column(c.Key(itemKey+"-meta")).FillWidth().Padding(7, 10).Gap(4).Radius(p.RBtn).
		Background(p.Card).Border(1, p.LineSoft).Children(func() {
		for _, r := range rows {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Start).Children(func() {
				ui.Text(c, r.label).FontSize(12).TextColor(p.InkFaint).Width(68).Shrink(0)
				ui.Text(c, r.value).FontSize(12).LineHeight(1.45).TextColor(p.Ink).Selectable().Grow(1).MinWidth(0)
			})
		}
	})
	return true
}

func (a *view) bgJobTerminalStatusNotice(sessionID string, tc *state.ToolCallEntry, p theme.Palette) (string, ui.Color) {
	if tc == nil || !tc.Done {
		return "", ui.Transparent
	}
	if snap, ok := a.bgJobSnapshotForCall(sessionID, tc); ok {
		switch snap.Status {
		case bgjobs.StatusExited:
			if snap.ExitCode != nil {
				return fmt.Sprintf("在后台跑完了（退出码 %d）", *snap.ExitCode), p.Ok
			}
			return "在后台跑完了", p.Ok
		case bgjobs.StatusFailed:
			if snap.ExitCode != nil {
				return fmt.Sprintf("在后台失败（退出码 %d）", *snap.ExitCode), p.Danger
			}
			return "在后台失败", p.Danger
		case bgjobs.StatusStopped:
			return "已停止", p.InkFaint
		}
	}
	if tc.Name == "bash_output" || tc.Name == "bg_delivery" {
		switch strings.ToLower(strings.TrimSpace(ExtractToolJSONString(tc.Details, "status"))) {
		case "exited":
			return "在后台跑完了", p.Ok
		case "failed":
			return "在后台失败", p.Danger
		case "stopped":
			return "已停止", p.InkFaint
		}
	}
	return "", ui.Transparent
}
