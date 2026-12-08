// chat_tools_detail.go 渲染工具调用展开详情、路径顶栏、一体化命令执行卡、只读代码/Diff 预览与输出卡。
package tools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	chatmd "plume/internal/app/chat/markdown"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/codeview"
	"plume/internal/ui/tokens/theme"
)

type toolDetailSnap struct {
	hasDiff   bool
	diffLen   int
	done      bool
	isErr     bool
	liveLen   int
	resultLen int
	inputLen  int
	bgStatus  string
	effStatus string
}

func (a *view) buildToolCallDetail(sessionID, itemKey string, tc *state.ToolCallEntry, cwd string, p theme.Palette) {
	c := ui.Current()
	loc := c.Locale()
	m := locales.In(loc)
	codeTheme := chatmd.ReplyMarkdownTheme(a.App, p).CodeColors
	codeFont := a.ResolvedCodeFont()
	codeSize := max(float32(11.5), a.Prefs.CodeFontSizeValue()-1)
	reduced := a.ReduceMotion() || p.Reduced
	lb := codeviewLabelsForLocale(loc)
	const maxOutputRunes = 20000

	snapMemo := ui.NewMemo(func() toolDetailSnap {
		_ = a.Signals.Watch(kit.DomainChat)
		bgSt := ""
		if bg, ok := a.bgJobSnapshotForCall(sessionID, tc); ok {
			bgSt = string(bg.Status)
		}
		return toolDetailSnap{
			hasDiff:   tc.DiffPath != "" && (tc.DiffOld != "" || tc.DiffNew != ""),
			diffLen:   len(tc.DiffOld) + len(tc.DiffNew),
			done:      tc.Done,
			isErr:     tc.IsRealFailure(),
			liveLen:   len(tc.LiveOutput),
			resultLen: len(tc.Result),
			inputLen:  len(tc.EffectiveInput()),
			bgStatus:  bgSt,
			effStatus: a.effectiveToolCallStatus(sessionID, tc),
		}
	})

	ui.Column().Key(itemKey+"-detail").Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
		ui.DynamicOn(snapMemo.Get, func(sn toolDetailSnap) {
			rawInput := tc.EffectiveInput()
			// 1. edit / write 带前后文本：一体化路径顶栏 + 内嵌 DiffView。
			if sn.hasDiff {
				a.buildToolDiffCard(itemKey, tc, cwd, codeFont, codeSize, m, p)
				return
			}
			// 2. read 工具：一体化路径顶栏（含复制源码）+ 语法高亮只读 editor.View。
			if tc.Name == "read" && a.tryBuildToolReadCard(itemKey, tc, cwd, codeFont, codeSize, reduced, lb, p) {
				return
			}
			// 3. bash / monitor：命令与结果合为一体化圆角细框执行卡片。
			if tc.Name == "bash" || tc.Name == "monitor" {
				cmd := tc.EnsureParsedArgs().Command
				if cmd == "" {
					cmd = ExtractToolJSONString(rawInput, "command")
				}
				bgNotice, bgNoticeCol := a.bgJobTerminalStatusNotice(sessionID, tc, p)
				spec := codeview.ExecCardSpec{
					Key: itemKey + "-exec", Command: cmd, IsError: tc.IsRealFailure(), Running: !tc.Done,
					NoticeText: bgNotice, NoticeColor: bgNoticeCol, MaxRunes: maxOutputRunes,
					FontFamily: codeFont, FontSize: codeSize, CodeTheme: codeTheme, Reduced: reduced, Labels: lb,
				}
				if !tc.Done {
					if tc.LiveOutput != "" {
						spec.Output, spec.HasOutput = tc.LiveOutput, true
					}
					codeview.ExecCard(p, spec)
					elapsed := runningElapsedSignal(m, tc.StartedAt)
					ui.Text(elapsed.Get).Style(s.FontSize(12), s.TextColor(p.InkFaint), s.FontFeatures("tnum"))
					return
				}
				if tc.Result != "" {
					spec.Output, spec.HasOutput = tc.Result, true
				} else {
					spec.StatusText, spec.StatusColor = a.emptyResultStatusText(sessionID, m, tc), p.InkFaint
				}
				codeview.ExecCard(p, spec)
				return
			}
			// 4. 专属结构化详情或通用 JSON 参数框；ls 若仅传 path 则跳过冗余参数卡。
			if !a.buildSpecializedToolMetaRows(sessionID, itemKey, tc, m, p) &&
				tc.Name != "read" && tc.Name != "bg_delivery" &&
				!isRedundantLSPathInput(tc.Name, rawInput) &&
				len(rawInput) > 0 && string(bytes.TrimSpace(rawInput)) != "{}" {
				a.buildJSONCodeBox(itemKey+"-args", rawInput, false, p)
			}
			if bgStatusText, bgStatusCol := a.bgJobTerminalStatusNotice(sessionID, tc, p); bgStatusText != "" {
				ui.Text(bgStatusText).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(bgStatusCol))
			}
			// 5. 通用工具输出区：包裹在 OutputCard 内。
			if !tc.Done {
				if tc.LiveOutput != "" {
					codeview.OutputCard(p, codeview.OutputCardSpec{
						Key: itemKey + "-liveout", Raw: tc.LiveOutput, ToolHint: tc.Name, MaxRunes: maxOutputRunes,
						FontFamily: codeFont, FontSize: codeSize, CodeTheme: codeTheme, Reduced: reduced, Labels: lb,
					})
				}
				elapsed := runningElapsedSignal(m, tc.StartedAt)
				ui.Text(elapsed.Get).Style(s.FontSize(12), s.TextColor(p.InkFaint), s.FontFeatures("tnum"))
				return
			}
			if tc.Result != "" {
				codeview.OutputCard(p, codeview.OutputCardSpec{
					Key: itemKey + "-out", Raw: tc.Result, ToolHint: tc.Name, IsError: tc.IsRealFailure(),
					MaxRunes: maxOutputRunes, FontFamily: codeFont, FontSize: codeSize,
					CodeTheme: codeTheme, Reduced: reduced, Labels: lb,
				})
				return
			}
			ui.Text(a.emptyResultStatusText(sessionID, m, tc)).Style(s.FontSize(12), s.TextColor(p.InkFaint))
		})
	})
}

func (a *view) buildToolDiffCard(itemKey string, tc *state.ToolCallEntry, cwd, codeFont string, codeSize float32, m locales.Messages, p theme.Palette) {
	if tc.DiffState == nil {
		tc.DiffState, tc.DiffFits, tc.DiffTruncated = buildInlineDiffStateWithClamp(tc.DiffPath, tc.DiffOld, tc.DiffNew)
	}
	surface := codeview.CardSurface(p, nil)
	tc.DiffState.Indicators = a.Prefs.DiffIndicators()
	tc.DiffState.Theme = chatmd.PlumeEditorTheme(a.App, p, surface)
	tc.DiffState.Font = editor.Font{Family: codeFont, Size: codeSize}
	tc.DiffState.LineHeight = a.Prefs.CodeLineHeightValue()
	bg := tc.DiffState.Theme.Background

	ui.Column().Key(itemKey+"-diffcard").Style(
		s.Width(s.Fill), s.Radius(p.RBtn), s.BorderWidth(1), s.BorderColor(codeview.CardBorder(p)),
		s.Background(bg), s.Overflow(s.Clip),
	).Children(func() {
		a.buildToolCardFileHeader(itemKey+"-diffhdr", kit.RelativeDisplayPath(cwd, tc.DiffPath), tc.DiffPath, tc.DiffNew, m, p)
		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(codeview.SectionDivider(p)))
		ui.Box().Key(itemKey+"-diffbox").Style(s.Width(s.Fill), s.Background(bg), s.Overflow(s.Clip)).Children(func() {
			editor.DiffView(kit.IsolatedDiffState(tc.DiffState)).Key(itemKey + "-diff").Style(s.Width(s.Fill))
		})
	})
	if tc.DiffTruncated > 0 {
		ui.Text(m.ToolDiffTruncatedNotice(tc.DiffTruncated)).Style(s.FontSize(11.5), s.TextColor(p.InkFaint))
	}
}

func (a *view) tryBuildToolReadCard(itemKey string, tc *state.ToolCallEntry, cwd, codeFont string, codeSize float32, reduced bool, lb codeview.Labels, p theme.Palette) bool {
	m := locales.In(ui.Current().Locale())
	fp := tc.EnsureParsedArgs().Path
	resolved := fp
	if resolved != "" && !filepath.IsAbs(resolved) && cwd != "" {
		resolved = filepath.Join(cwd, resolved)
	}
	if !tc.Done || tc.IsError || tc.Result == "" {
		if resolved != "" {
			a.buildToolPathHeader(itemKey+"-readpath", kit.RelativeDisplayPath(cwd, resolved), resolved, m, p)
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
				Buffer: buf, ReadOnly: true, SoftWrap: true, LineNumbers: editor.LineNumbersOn,
				NoFolding: true, NoActiveLine: true, NoScrollPastEnd: true, FitContent: true,
			}
		}
	}
	if tc.ReadEdState == nil {
		if resolved != "" {
			a.buildToolPathHeader(itemKey+"-readpath", kit.RelativeDisplayPath(cwd, resolved), resolved, m, p)
		}
		return false
	}
	surface := codeview.CardSurface(p, nil)
	tc.ReadEdState.Theme = chatmd.PlumeEditorTheme(a.App, p, surface)
	tc.ReadEdState.Font = editor.Font{Family: codeFont, Size: codeSize}
	tc.ReadEdState.LineHeight = a.Prefs.CodeLineHeightValue()
	bg := tc.ReadEdState.Theme.Background

	const readPreviewLines = 16
	totalLines := tc.ReadEdState.Buffer.LineCount()
	canFold := totalLines > readPreviewLines
	readExpanded := ui.NewSignal(false)
	var previewState *editor.State
	if canFold {
		lines := strings.SplitN(tc.ReadEdState.Buffer.String(), "\n", readPreviewLines+1)
		buf := editor.NewBuffer(strings.Join(lines[:min(readPreviewLines, len(lines))], "\n"))
		if lang := editor.LanguageFor(filepath.Base(resolved)); lang != nil {
			buf.SetLanguage(lang)
		}
		previewState = &editor.State{
			Buffer: buf, ReadOnly: true, SoftWrap: true, LineNumbers: editor.LineNumbersOn,
			NoFolding: true, NoActiveLine: true, NoScrollPastEnd: true, FitContent: true,
			Theme: tc.ReadEdState.Theme, Font: tc.ReadEdState.Font, LineHeight: tc.ReadEdState.LineHeight,
		}
	}

	ui.Column().Key(itemKey+"-readcard").Style(
		s.Width(s.Fill), s.Radius(p.RBtn), s.BorderWidth(1), s.BorderColor(codeview.CardBorder(p)),
		s.Background(bg), s.Overflow(s.Clip),
	).Children(func() {
		if resolved != "" {
			a.buildToolCardFileHeader(itemKey+"-readhdr", kit.RelativeDisplayPath(cwd, resolved), resolved, tc.ReadEdState.Buffer.String(), m, p)
			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(codeview.SectionDivider(p)))
		}
		ui.Box().Key(itemKey+"-readbox").Style(s.Width(s.Fill), s.Background(bg), s.Overflow(s.Clip)).Children(func() {
			if !canFold {
				editor.View(kit.IsolatedEditorState(tc.ReadEdState)).Key(itemKey + "-readview").Style(s.Width(s.Fill))
				return
			}
			ui.DynamicOn(readExpanded.Get, func(exp bool) {
				if !exp && previewState != nil {
					editor.View(kit.IsolatedEditorState(previewState)).Key(itemKey + "-readview-preview").Style(s.Width(s.Fill))
					return
				}
				editor.View(kit.IsolatedEditorState(tc.ReadEdState)).Key(itemKey + "-readview").Style(s.Width(s.Fill))
			})
		})
		if canFold {
			expandLabel := fmt.Sprintf(lb.ExpandAllFmt, totalLines)
			codeview.BuildExpandToggleBar(p, itemKey+"-read-toggle", func() string {
				if readExpanded.Get() {
					return lb.Collapse
				}
				return expandLabel
			}, readExpanded, true, reduced, func() { readExpanded.Set(!readExpanded.Peek()) })
		}
	})
	if tc.ReadEdTailNote != "" {
		ui.Text(tc.ReadEdTailNote).Style(s.FontSize(12), s.TextColor(p.InkFaint))
	}
	return true
}

func (a *view) buildToolCardFileHeader(key, shownPath, openPath, copyText string, m locales.Messages, p theme.Palette) {
	ui.Row().Key(key).Style(s.Width(s.Fill), s.Height(30), s.Padding(0, 6, 0, 8), s.Gap(6), s.Align(s.Center)).Children(func() {
		a.buildToolPathHeader(key+"-path", shownPath, openPath, m, p)
		ui.Spacer()
		if copyText != "" {
			kit.CopyPillButton(p, kit.CopyPillSpec{
				Key: key + "-copy", Label: m.ToolCopyOutput(), Text: copyText,
				Height: 22, FontSize: 11.5, IconSize: 12, Radius: p.RSM,
			})
		}
	})
}

func (a *view) buildToolPathHeader(key, shownPath, openPath string, m locales.Messages, p theme.Palette) {
	hoverBg := p.Ink.Alpha(theme.Lerp(0.06, 0.10, p.DarkMix))
	btn := ui.ButtonBase().Key(key).Style(
		s.AlignSelf(s.Start), s.MaxWidth(s.Percent(100)), s.Height(22), s.Padding(0, 5), s.Radius(p.RSM),
		s.Align(s.Center), s.Cursor(s.CursorPointer), s.Shrink(1), s.MinWidth(0),
		s.Background(s.Transparent), s.TextColor(p.InkMuted),
		s.Hover(s.Background(hoverBg), s.TextColor(p.Ink)),
		theme.HoverAttr(p.Animating),
	).Label(m.ToolOpenFileLabel(shownPath)).Tooltip(m.ToolOpenInPreviewTooltip())
	btn.Children(func() {
		ui.Text(shownPath).Style(s.Font("monospace"), s.FontSize(11.5), s.SingleLine(true)).TruncateMiddle()
	})
	btn.OnClick(func() {
		if a.host.OpenFilePreview != nil {
			a.host.OpenFilePreview(openPath)
		}
	})
}

func (a *view) buildCommandCodeBox(key, cmd string, softFill bool, p theme.Palette) {
	codeview.CodeBox(p, codeview.CodeBoxSpec{
		Key: key, Raw: cmd, IsShell: true, SoftFill: softFill,
		FontFamily: a.ResolvedCodeFont(), FontSize: max(float32(11.5), a.Prefs.CodeFontSizeValue()-1),
		CodeTheme: chatmd.ReplyMarkdownTheme(a.App, p).CodeColors,
		Reduced:   a.ReduceMotion() || p.Reduced, Labels: codeviewLabelsForLocale(ui.Current().Locale()),
	})
}

func (a *view) buildJSONCodeBox(key string, raw json.RawMessage, softFill bool, p theme.Palette) {
	src := strings.TrimSpace(string(raw))
	if src == "" || src == "{}" {
		return
	}
	codeview.CodeBox(p, codeview.CodeBoxSpec{
		Key: key, Raw: src, IsJSON: true, SoftFill: softFill, MaxHeight: 160,
		FontFamily: a.ResolvedCodeFont(), FontSize: max(float32(11.5), a.Prefs.CodeFontSizeValue()-1),
		CodeTheme: chatmd.ReplyMarkdownTheme(a.App, p).CodeColors,
		Reduced:   a.ReduceMotion() || p.Reduced, Labels: codeviewLabelsForLocale(ui.Current().Locale()),
	})
}

// buildSpecializedToolMetaRows 为协作工具、定时唤醒工具与外部插件 ToolLineRule 渲染可读的结构化键值对详情。
func (a *view) buildSpecializedToolMetaRows(sessionID, itemKey string, tc *state.ToolCallEntry, m locales.Messages, p theme.Palette) bool {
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
		add("方向", ExtractToolJSONString(raw, "start"))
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
		for _, f := range EvalToolExpandFields(m, tc) {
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
	a.renderToolMetaKVCard(itemKey, rows, p)
	return true
}

func (a *view) buildPlanHandoffModelMenu(st *planCardState, p theme.Palette) {
	opts := make([]modelpicker.Option, 0, len(a.Models))
	for _, mdl := range a.Models {
		if id := strings.TrimSpace(mdl.Id); id != "" {
			opts = append(opts, modelpicker.Option{ID: id, ModelID: strings.TrimSpace(mdl.ModelID), Name: strings.TrimSpace(mdl.Name), Provider: strings.TrimSpace(mdl.Provider), Window: strings.TrimSpace(mdl.Window)})
		}
	}
	closeMenu := func() { st.rev.ModelMenuOpen = false; st.mp.Close(); st.notify(a) }
	modelpicker.BuildPopover(p, st.mp, modelpicker.Spec{
		Key: paneScopedKey(st.cp, "plan-handoff-model-menu-"+st.reqID), Label: st.m.PlanHandoffModelAria(), PlainRowLabel: true,
		AnchorOverride: &st.rev.ModelBtnHandle, ColumnHandle: paneColumnHandle(a.App, st.cp),
		SelectedFunc: func() string { _ = st.revTick.Get(); return st.rev.HandoffModel }, Options: opts,
		FollowDefaultLabel: st.m.PlanHandoffSameModel(), Placement: kit.PopoverTop, Align: kit.PopoverAlignEnd, Reduced: st.reduced,
		OnSelect: func(modelID string) { st.rev.HandoffModel = strings.TrimSpace(modelID); closeMenu() }, OnClose: closeMenu,
	})
}
