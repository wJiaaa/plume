// rules.go 渲染项目规范弹窗：「项目成员共用」与「仅自己」两页切换、编辑与保存，入口为 buildRulesDialog。
package knowledge

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent/prompt"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

const (
	savedFeedbackDuration = 2 * time.Second

	rulesDialogWidth  = float32(680)
	rulesEditorHeight = float32(344)
	// rulesChromeHeight 是弹窗内除编辑框以外的高度（含窗口四周留白），窗口很矮时从编辑框里扣，保证底部按钮始终可见。
	rulesChromeHeight = float32(292)
)

// leaveAction 记录被「还有没保存的修改」拦下来的动作，用户选「放弃」后继续执行。
type leaveAction uint8

const (
	leaveNone leaveAction = iota
	leaveClose
	leaveSettings
)

func buildRulesDialog(ctl *Controller, host Host, target Target) {
	ss := newSession(host)
	docs := [2]*rulesDoc{newRulesDoc(prompt.InstructionScopeShared), newRulesDoc(prompt.InstructionScopePersonal)}
	tab := ui.NewSignal(0)
	pending := ui.NewSignal(leaveNone)
	// 视图构建期不能写信号，读盘结果必须等这一帧结束后再回来。
	ss.ctx.Post(func() {
		if !ss.alive() {
			return
		}
		for _, d := range docs {
			ss.loadRules(d, target.CWD)
		}
	})
	ui.OnCleanup(func() {
		for _, d := range docs {
			if d.cancelSaved != nil {
				d.cancelSaved()
			}
		}
	})

	leave := func(act leaveAction) {
		ctl.Close()
		if act == leaveSettings && host.OpenGlobalRules != nil {
			host.OpenGlobalRules()
		}
	}
	requestLeave := func(act leaveAction) {
		switch {
		case !docs[0].dirtyNow() && !docs[1].dirtyNow():
			leave(act)
		case pending.Peek() != leaveNone:
			// 确认条已经出现时再按 Esc 或点外面，按「继续编辑」处理，不丢内容。
			pending.Set(leaveNone)
		default:
			pending.Set(act)
		}
	}
	titleFn := func() string { return locales.KnowRulesTitle(target.ProjectName) }

	overlay.ModalDialog(overlay.ModalDialogSpec{
		BackdropKey: "know-rules-backdrop",
		DialogKey:   "know-rules-dialog",
		Label:       titleFn,
		Width:       rulesDialogWidth,
		OnClose:     func() { requestLeave(leaveClose) },
		Body: func() {
			r := theme.Reader()
			ui.Column().Key("know-rules-body").Style(
				s.Width(s.Fill), s.Padding(theme.Space20, theme.Space24, theme.Space24, theme.Space24), s.Background(theme.ColorOf(r, pageColor)),
			).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12)).Children(func() {
					ui.Text(titleFn).Style(
						s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(s.Palette.Text),
						s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
					)
					// 图标比 28 的热区小一圈，右移后图形边缘才与下方编辑框对齐。
					ui.Box().Style(s.NoShrink(true), s.X(theme.Space6)).Children(func() {
						buildCloseButton(func() { requestLeave(leaveClose) })
					})
				})
				ui.Row().Style(s.Margin(theme.Space20, 0, 0, 0)).Children(func() {
					form.SegmentedWithSpec(form.SegmentedSpec{
						Key: "know-rules-scope", Label: locales.KnowRulesScopeLabel, Selected: tab,
						Options: []form.SegmentedOption{
							{Key: "shared", Label: locales.KnowRulesTabShared},
							{Key: "personal", Label: locales.KnowRulesTabPersonal},
						},
					})
				})
				ui.Text(func() string {
					if tab.Get() == 1 {
						return locales.KnowRulesHintPersonal()
					}
					return locales.KnowRulesHintShared()
				}).Style(s.FontSize(theme.FontCaption), s.TextColor(theme.ColorOf(r, faint)), s.Margin(theme.Space12, 0, 0, 0))

				buildRulesEditor(ss, docs, tab, target.CWD)
				buildRulesPathRow(docs, tab, func() { requestLeave(leaveSettings) })
				buildRulesFooter(ss, docs, tab, target.CWD, pending, leave)
			})
		},
	})
}

func buildRulesEditor(ss *session, docs [2]*rulesDoc, tab *ui.Signal[int], cwd string) {
	winSize := ss.ctx.Size()
	height := func() s.Length {
		return s.Px(max(float32(96), min(rulesEditorHeight, winSize.Get().Height-rulesChromeHeight)))
	}
	focused := false
	type editorKey struct {
		tab    int
		loaded bool
	}
	ui.Box().Key("know-rules-editor-slot").Style(s.Width(s.Fill), s.Height(height), s.Margin(theme.Space12, 0, 0, 0)).Children(func() {
		ui.DynamicOn(func() editorKey {
			i := tab.Get()
			return editorKey{tab: i, loaded: docs[i].loaded.Get()}
		}, func(k editorKey) {
			if !k.loaded {
				return
			}
			d := docs[k.tab]
			buildSoftEditor(form.TextAreaSpec{
				InputKey: "know-rules-input-" + string(d.scope), Value: d.draft,
				Placeholder: locales.KnowRulesPlaceholder, Height: rulesEditorHeight,
				// 只在刚打开时抢一次焦点；之后切页由分段控件保留焦点，方向键才能继续用。
				AutoFocus: !focused,
				OnTextKey: saveOnCmdS(func() { ss.saveRules(d, cwd) }),
			}).Style(s.Height(height))
			focused = true
		})
	})
}

func buildRulesPathRow(docs [2]*rulesDoc, tab *ui.Signal[int], onGlobal func()) {
	r := theme.Reader()
	ui.Row().Style(s.Width(s.Fill), s.MinHeight(theme.HeightXS), s.Align(s.Center), s.Gap(theme.Space8), s.Margin(theme.Space12, 0, 0, 0)).Children(func() {
		// 个人规范还没有内容时不露出本机存放位置，只告诉用户保存后才会创建。
		ui.Show(func() bool {
			d := docs[tab.Get()]
			return d.scope == prompt.InstructionScopeShared || d.exists.Get()
		}, func() {
			ui.Text(func() string { return docs[tab.Get()].path.Get() }).Style(
				s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(theme.ColorOf(r, faint)),
				s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
			)
		})
		ui.Show(func() bool {
			d := docs[tab.Get()]
			return d.loaded.Get() && !d.exists.Get()
		}, func() {
			ui.Text(locales.KnowRulesCreatedOnSave).Style(s.FontSize(theme.FontCaption), s.TextColor(theme.ColorOf(r, faint)), s.NoShrink(true))
		})
		ui.Spacer()
		buildLink("know-rules-global", locales.KnowRulesGlobalLink, true, onGlobal)
	})
}

func buildRulesFooter(
	ss *session, docs [2]*rulesDoc, tab *ui.Signal[int], cwd string,
	pending *ui.Signal[leaveAction], leave func(leaveAction),
) {
	ui.Row().Key("know-rules-footer").Style(s.Width(s.Fill), s.MinHeight(theme.HeightLG), s.Align(s.Center), s.Gap(theme.Space8), s.Margin(theme.Space20, 0, 0, 0)).Children(func() {
		ui.DynamicOn(pending.Get, func(act leaveAction) {
			if act != leaveNone {
				buildUnsavedBar(func() { leave(act) }, func() { pending.Set(leaveNone) })
				return
			}
			ui.Text(func() string {
				d := docs[tab.Get()]
				if msg := d.problem.Get().text(); msg != "" {
					return msg
				}
				if len(d.draft.Get()) > prompt.InstructionByteLimit {
					return locales.KnowRulesTooLong()
				}
				return ""
			}).Style(
				s.FontSize(theme.FontSmall), s.Grow(1), s.MinWidth(0),
				s.TextColor(func() s.Color {
					if docs[tab.Get()].problem.Get() != rulesOK {
						return s.Palette.Danger
					}
					return s.Palette.TextMuted
				}),
			)
			ui.Show(func() bool { return docs[tab.Get()].problem.Get() == rulesConflict }, func() {
				action.Button(action.ButtonSpec{
					Key: "know-rules-reload", Label: locales.KnowRulesReload, Tone: action.ToneSecondary, Size: action.SizeXL,
					OnClick: func() { ss.loadRules(docs[tab.Peek()], cwd) },
				})
			})
			action.Button(action.ButtonSpec{
				Key: "know-rules-save", Tone: action.TonePrimary, Size: action.SizeXL,
				Label: func() string {
					if d := docs[tab.Get()]; d.saved.Get() && !d.dirty() {
						return locales.CommonSaved()
					}
					return locales.CommonSave()
				},
				Disabled: func() bool {
					d := docs[tab.Get()]
					return !d.loaded.Get() || d.saving.Get() || !d.dirty() || d.problem.Get() == rulesConflict
				},
				OnClick: func() { ss.saveRules(docs[tab.Peek()], cwd) },
			})
		})
	})
}

// saveOnCmdS 让编辑框内的 Cmd+S（Windows、Linux 为 Ctrl+S）等同于点「保存」。
func saveOnCmdS(save func()) func(ui.TextKey) bool {
	return func(k ui.TextKey) bool {
		if k.Key != ui.KeyS || k.Mods != ui.Cmd {
			return false
		}
		save()
		return true
	}
}
