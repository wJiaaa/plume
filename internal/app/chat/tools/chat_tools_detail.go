// chat_tools_detail.go 渲染工具调用展开详情、路径顶栏、一体化命令执行卡、只读代码/Diff 预览与输出卡。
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
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/codeview"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildToolCallDetail(c *ui.Context, sessionID, itemKey string, tc *state.ToolCallEntry, cwd string, p theme.Palette) {
	m := locales.In(c.Locale())
	rawInput := tc.EffectiveInput()
	codeTheme := chatmd.ReplyMarkdownTheme(a.App, p).CodeColors
	codeFont := a.ResolvedCodeFont()
	codeSize := max(float32(11.5), a.Prefs.CodeFontSizeValue()-1)
	reduced := a.ReduceMotion(c)
	lb := codeviewLabelsForLocale(c.Locale())
	const maxOutputRunes = 20000

	ui.Column(c.Key(itemKey + "-detail")).FillWidth().Gap(6).Children(func() {
		// 1. edit / write 带前后文本：一体化路径顶栏 + 内嵌 DiffView + 溢出上下虚化边界。
		if tc.DiffPath != "" && (tc.DiffOld != "" || tc.DiffNew != "") {
			a.buildToolDiffCard(c, itemKey, tc, cwd, codeFont, codeSize, reduced, p)
			return
		}

		// 2. read 工具：一体化路径顶栏（含复制源码）+ 语法高亮只读 editor.View + 溢出上下虚化边界。
		if tc.Name == "read" && a.tryBuildToolReadCard(c, itemKey, tc, cwd, codeFont, codeSize, reduced, p) {
			return
		}

		// 3. bash / monitor：命令与结果合为一体化圆角细框执行卡片（对标 Arc 执行详情卡）。
		if tc.Name == "bash" || tc.Name == "monitor" {
			cmd := tc.EnsureParsedArgs().Command
			if cmd == "" {
				cmd = ExtractToolJSONString(rawInput, "command")
			}
			bgNotice, bgNoticeCol := a.bgJobTerminalStatusNotice(sessionID, tc, p)
			spec := codeview.ExecCardSpec{
				Key:            itemKey + "-exec",
				Command:        cmd,
				IsError:        tc.IsRealFailure(),
				Running:        !tc.Done,
				NoticeText:     bgNotice,
				NoticeColor:    bgNoticeCol,
				MaxRunes:       maxOutputRunes,
				FontFamily:     codeFont,
				FontSize:       codeSize,
				CodeTheme:      codeTheme,
				CmdCopiedUntil: &tc.CopiedUntil,
				OutCopiedUntil: &tc.OutCopiedUntil,
				Reduced:        reduced,
				Labels:         lb,
			}
			if !tc.Done {
				if tc.LiveOutput != "" {
					spec.Output = tc.LiveOutput
					spec.HasOutput = true
				}
				spec.StatusText = a.runningElapsedText(c, m, tc)
				spec.StatusColor = p.InkFaint
			} else if tc.Result != "" {
				spec.Output = tc.Result
				spec.HasOutput = true
			} else {
				spec.StatusText = a.emptyResultStatusText(sessionID, m, tc)
				spec.StatusColor = p.InkFaint
			}
			codeview.ExecCard(c, p, spec)
			return
		}

		// 4. 专属结构化详情（协作工具、定时唤醒与插件规则）或通用 JSON 参数框。
		// ls 若仅传了已在行标题展示的 path，跳过冗余 JSON 参数卡，直接呈现干净的目录列表卡片。
		if a.buildSpecializedToolMetaRows(c, sessionID, itemKey, tc, p) {
			// 已渲染结构化详情，跳过冗余裸 JSON 框。
		} else if tc.Name != "read" && tc.Name != "bg_delivery" && !isRedundantLSPathInput(tc.Name, rawInput) && len(rawInput) > 0 && string(bytes.TrimSpace(rawInput)) != "{}" {
			a.buildJSONCodeBox(c, itemKey+"-args", rawInput, false, p)
		}
		if bgStatusText, bgStatusCol := a.bgJobTerminalStatusNotice(sessionID, tc, p); bgStatusText != "" {
			ui.Text(c, bgStatusText).FontSize(12).FontWeight(500).TextColor(bgStatusCol)
		}

		// 5. 通用工具输出区：包裹在带细框、顶栏复制、格式化高亮与上下虚化边界的 OutputCard 内。
		if !tc.Done {
			if tc.LiveOutput != "" {
				codeview.OutputCard(c, p, codeview.OutputCardSpec{
					Key:         itemKey + "-liveout",
					Raw:         tc.LiveOutput,
					ToolHint:    tc.Name,
					MaxRunes:    maxOutputRunes,
					FontFamily:  codeFont,
					FontSize:    codeSize,
					CodeTheme:   codeTheme,
					CopiedUntil: &tc.OutCopiedUntil,
					Reduced:     reduced,
					Labels:      lb,
				})
			}
			ui.Text(c, a.runningElapsedText(c, m, tc)).FontSize(12).TextColor(p.InkFaint).FontFeatures("tnum")
			return
		}
		if tc.Result != "" {
			codeview.OutputCard(c, p, codeview.OutputCardSpec{
				Key:         itemKey + "-out",
				Raw:         tc.Result,
				ToolHint:    tc.Name,
				IsError:     tc.IsRealFailure(),
				MaxRunes:    maxOutputRunes,
				FontFamily:  codeFont,
				FontSize:    codeSize,
				CodeTheme:   codeTheme,
				CopiedUntil: &tc.OutCopiedUntil,
				Reduced:     reduced,
				Labels:      lb,
			})
			return
		}
		ui.Text(c, a.emptyResultStatusText(sessionID, m, tc)).FontSize(12).TextColor(p.InkFaint)
	})
}

func (a *view) buildToolDiffCard(c *ui.Context, itemKey string, tc *state.ToolCallEntry, cwd, codeFont string, codeSize float32, reduced bool, p theme.Palette) {
	m := locales.In(c.Locale())
	if tc.DiffState == nil {
		tc.DiffState, tc.DiffFits, tc.DiffTruncated = buildInlineDiffStateWithClamp(tc.DiffPath, tc.DiffOld, tc.DiffNew)
	}
	surface := codeview.CardSurface(p, nil)
	tc.DiffState.Indicators = a.Prefs.DiffIndicators()
	tc.DiffState.Theme = chatmd.PlumeEditorTheme(a.App, p, surface)
	tc.DiffState.Font = ui.Font{Family: codeFont, Size: codeSize}
	tc.DiffState.LineHeight = a.Prefs.CodeLineHeightValue()
	bg := tc.DiffState.Theme.Background

	card := ui.Column(c.Key(itemKey+"-diffcard")).FillWidth().Radius(p.RBtn).
		Border(1, codeview.CardBorder(p)).Background(bg).Clip()
	card.Children(func() {
		a.buildToolCardFileHeader(c, itemKey+"-diffhdr", kit.RelativeDisplayPath(cwd, tc.DiffPath), tc.DiffPath, tc.DiffNew, &tc.OutCopiedUntil, bg, p)
		ui.Box(c).FillWidth().Height(1).Background(codeview.SectionDivider(p))
		box := ui.Box(c.Key(itemKey + "-diffbox")).FillWidth().Background(bg).Clip()
		box.Children(func() {
			editor.DiffView(c.Key(itemKey+"-diff"), tc.DiffState).FillWidth()
		})
	})
	if tc.DiffTruncated > 0 {
		ui.Text(c, m.ToolDiffTruncatedNotice(tc.DiffTruncated)).FontSize(11.5).TextColor(p.InkFaint)
	}
}

func (a *view) tryBuildToolReadCard(c *ui.Context, itemKey string, tc *state.ToolCallEntry, cwd, codeFont string, codeSize float32, reduced bool, p theme.Palette) bool {
	fp := tc.EnsureParsedArgs().Path
	resolved := fp
	if resolved != "" && !filepath.IsAbs(resolved) && cwd != "" {
		resolved = filepath.Join(cwd, resolved)
	}
	if !tc.Done || tc.IsError || tc.Result == "" {
		if resolved != "" {
			a.buildToolPathHeader(c, itemKey+"-readpath", kit.RelativeDisplayPath(cwd, resolved), resolved, p)
		}
		return false
	}
	if !tc.ReadEdParsed {
		tc.ReadEdParsed = true
		if code, _, note, ok := ParseReadToolOutput(tc.Result); ok {
			buf := editor.NewBuffer(code)
			if lang := editor.LanguageFor(filepath.Base(resolved)); lang != nil {
				buf.SetLanguage(lang)
			}
			tc.ReadEdFits = true
			tc.ReadEdTailNote = note
			tc.ReadEdState = &editor.State{
				Buffer:          buf,
				ReadOnly:        true,
				SoftWrap:        true,
				LineNumbers:     editor.LineNumbersOn,
				NoFolding:       true,
				NoActiveLine:    true,
				NoScrollPastEnd: true,
				FitContent:      true,
			}
		}
	}
	if tc.ReadEdState == nil {
		if resolved != "" {
			a.buildToolPathHeader(c, itemKey+"-readpath", kit.RelativeDisplayPath(cwd, resolved), resolved, p)
		}
		return false
	}
	surface := codeview.CardSurface(p, nil)
	tc.ReadEdState.Theme = chatmd.PlumeEditorTheme(a.App, p, surface)
	tc.ReadEdState.Font = ui.Font{Family: codeFont, Size: codeSize}
	tc.ReadEdState.LineHeight = a.Prefs.CodeLineHeightValue()
	bg := tc.ReadEdState.Theme.Background

	const readPreviewLines = 16
	totalLines := tc.ReadEdState.Buffer.LineCount()
	canFold := totalLines > readPreviewLines
	card := ui.Column(c.Key(itemKey+"-readcard")).FillWidth().Radius(p.RBtn).
		Border(1, codeview.CardBorder(p)).Background(bg).Clip()
	readExpanded := ui.Local(card, "read-expanded", func() bool { return false })
	var previewState *editor.State
	if canFold && !*readExpanded {
		previewState = *ui.Local(card, "read-preview-ed", func() *editor.State {
			lines := strings.SplitN(tc.ReadEdState.Buffer.String(), "\n", readPreviewLines+1)
			buf := editor.NewBuffer(strings.Join(lines[:min(readPreviewLines, len(lines))], "\n"))
			if lang := editor.LanguageFor(filepath.Base(resolved)); lang != nil {
				buf.SetLanguage(lang)
			}
			return &editor.State{
				Buffer: buf, ReadOnly: true, SoftWrap: true, LineNumbers: editor.LineNumbersOn,
				NoFolding: true, NoActiveLine: true, NoScrollPastEnd: true, FitContent: true,
			}
		})
		previewState.Theme = tc.ReadEdState.Theme
		previewState.Font = tc.ReadEdState.Font
		previewState.LineHeight = tc.ReadEdState.LineHeight
	}
	card.Children(func() {
		if resolved != "" {
			a.buildToolCardFileHeader(c, itemKey+"-readhdr", kit.RelativeDisplayPath(cwd, resolved), resolved, tc.ReadEdState.Buffer.String(), &tc.OutCopiedUntil, bg, p)
			ui.Box(c).FillWidth().Height(1).Background(codeview.SectionDivider(p))
		}
		edBox := ui.Box(c.Key(itemKey + "-readbox")).FillWidth().Background(bg).Clip()
		edBox.Children(func() {
			if previewState != nil {
				editor.View(c.Key(itemKey+"-readview-preview"), previewState).FillWidth()
			} else {
				editor.View(c.Key(itemKey+"-readview"), tc.ReadEdState).FillWidth()
			}
		})
		if canFold {
			lb := codeviewLabelsForLocale(c.Locale())
			toggleLabel := fmt.Sprintf(lb.ExpandAllFmt, totalLines)
			if *readExpanded {
				toggleLabel = lb.Collapse
			}
			codeview.BuildExpandToggleBar(c, p, itemKey+"-read-toggle", toggleLabel, *readExpanded, true, reduced, func() {
				*readExpanded = !*readExpanded
			})
		}
	})
	if tc.ReadEdTailNote != "" {
		ui.Text(c, tc.ReadEdTailNote).FontSize(12).TextColor(p.InkFaint)
	}
	return true
}

func (a *view) buildToolCardFileHeader(c *ui.Context, key, shownPath, openPath, copyText string, copiedUntil *time.Time, _ ui.Color, p theme.Palette) {
	m := locales.In(c.Locale())
	ui.Row(c.Key(key)).FillWidth().Height(30).Padding(0, 6, 0, 8).Gap(6).AlignItems(ui.Center).Children(func() {
		a.buildToolPathHeader(c, key+"-path", shownPath, openPath, p)
		ui.Spacer(c)
		if copyText != "" {
			kit.CopyPillButton(c, p, kit.CopyPillSpec{
				Key:      key + "-copy",
				Label:    m.ToolCopyOutput(),
				Text:     copyText,
				Until:    copiedUntil,
				Height:   22,
				FontSize: 11.5,
				IconSize: 12,
				Radius:   p.RSM,
			})
		}
	})
}

func (a *view) buildToolPathHeader(c *ui.Context, key, shownPath, openPath string, p theme.Palette) {
	m := locales.In(c.Locale())
	btn := ui.ButtonBase(c.Key(key)).AlignSelf(ui.Start).MaxWidthPercent(100).Height(22).Padding(0, 5).
		Radius(p.RSM).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(m.ToolOpenFileLabel(shownPath)).Tooltip(m.ToolOpenInPreviewTooltip()).Shrink(1).MinWidth(0)
	p.Hover(btn)
	fg := p.InkMuted
	if btn.Hovered() {
		btn.Background(p.Ink.Alpha(theme.Lerp(0.06, 0.10, p.DarkMix)))
		fg = p.Ink
	}
	btn.Children(func() {
		ui.Text(c, shownPath).Font("monospace").FontSize(11.5).TextColor(fg).SingleLine().TruncateMiddle()
	})
	btn.OnClick(func() { a.host.OpenFilePreview(c, openPath) })
}

func (a *view) buildCommandCodeBox(c *ui.Context, key, cmd string, copiedUntil *time.Time, softFill bool, p theme.Palette) {
	codeview.CodeBox(c, p, codeview.CodeBoxSpec{
		Key:         key,
		Raw:         cmd,
		IsShell:     true,
		SoftFill:    softFill,
		FontFamily:  a.ResolvedCodeFont(),
		FontSize:    max(float32(11.5), a.Prefs.CodeFontSizeValue()-1),
		CodeTheme:   chatmd.ReplyMarkdownTheme(a.App, p).CodeColors,
		CopiedUntil: copiedUntil,
		Reduced:     a.ReduceMotion(c),
		Labels:      codeviewLabelsForLocale(c.Locale()),
	})
}

func (a *view) buildJSONCodeBox(c *ui.Context, key string, raw json.RawMessage, softFill bool, p theme.Palette) {
	src := strings.TrimSpace(string(raw))
	if src == "" || src == "{}" {
		return
	}
	codeview.CodeBox(c, p, codeview.CodeBoxSpec{
		Key:        key,
		Raw:        src,
		IsJSON:     true,
		SoftFill:   softFill,
		MaxHeight:  160,
		FontFamily: a.ResolvedCodeFont(),
		FontSize:   max(float32(11.5), a.Prefs.CodeFontSizeValue()-1),
		CodeTheme:  chatmd.ReplyMarkdownTheme(a.App, p).CodeColors,
		Reduced:    a.ReduceMotion(c),
		Labels:     codeviewLabelsForLocale(c.Locale()),
	})
}

// buildSpecializedToolMetaRows 为协作工具、定时唤醒工具与外部插件 ToolLineRule 渲染可读的结构化键值对详情。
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
		for _, f := range EvalToolExpandFields(locales.In(c.Locale()), tc) {
			if val := strings.TrimSpace(f.Value); val != "" {
				rows = append(rows, detailKVRow{label: strings.TrimSpace(f.Label), value: val, kind: strings.ToLower(strings.TrimSpace(f.Kind))})
			}
		}
		if len(rows) == 0 {
			return false
		}
	}
	if len(rows) == 0 {
		return true
	}
	a.renderToolMetaKVCard(c, itemKey, rows, p)
	return true
}
