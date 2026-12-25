// skill_dialog.go 是配置页「技能」区的两个弹窗：手写添加或修改一个技能，以及删除前的确认。
package bots

import (
	"regexp"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	skillDialogWidth = 520
	skillContentMinH = 160
	skillContentMaxH = 320
	// 以下上限与插件、核心技能加载器一致。
	maxSkillNameLen   = 64
	maxSkillDescRunes = 1024
	maxSkillContent   = 32 << 10
)

// skillNameRe 与核心技能加载器的命名规则一致：小写字母和数字，用单个连字符连接。
var skillNameRe = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// skillEditor 是添加或修改技能弹窗的表单；original 为空表示添加。
type skillEditor struct {
	k                            *skillsSection
	original                     string
	name, desc, content, errText *ui.Signal[string]
	saving                       *ui.Signal[bool]
}

// buildEditor 弹出添加（target 为 skillNew）或修改技能的表单：名字、什么时候用、做法，保存后立即生效。
func (k *skillsSection) buildEditor(target string) {
	r := theme.Reader()
	cur := skillItem{}
	if target != skillNew {
		cur = ui.Untrack(func() skillItem { return k.skill(target) })
	}
	e := &skillEditor{
		k: k, original: cur.Name,
		name: ui.NewSignal(cur.Name), desc: ui.NewSignal(cur.Description), content: ui.NewSignal(cur.Content),
		errText: ui.NewSignal(""), saving: ui.NewSignal(false),
	}
	title := locales.BotsSkillAdd
	if e.original != "" {
		title = locales.BotsSkillEdit
	}
	overlay.ModalDialog(overlay.ModalDialogSpec{
		DialogKey:  "bots-skill-editor",
		Label:      title,
		Width:      skillDialogWidth,
		BlockClose: e.saving.Get,
		OnClose:    e.close,
		Body: func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space20, theme.Space20, 0, theme.Space20), s.Gap(theme.Space16)).Children(func() {
				ui.Text(title).Style(
					s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightMedium),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
				)
				ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
					form.TextField(form.TextFieldSpec{
						BoxKey:      "bots-skill-name-box",
						InputKey:    "bots-skill-name",
						Value:       e.name,
						Label:       locales.BotsSkillNameLabel,
						Placeholder: func() string { return "weekly-report" },
						Height:      theme.HeightLG,
						AutoFocus:   true,
						OnSubmit:    e.save,
					})
					ui.Text(e.nameHint).Style(
						s.FontSize(theme.FontCaption),
						s.Dynamic(func() s.Attr {
							c := r.Get()
							if e.nameProblem() {
								return s.TextColor(c.Danger)
							}
							return s.TextColor(c.InkFaint)
						}),
					)
				})
				form.TextField(form.TextFieldSpec{
					BoxKey:      "bots-skill-desc-box",
					InputKey:    "bots-skill-desc",
					Value:       e.desc,
					Label:       locales.BotsSkillDescLabel,
					Placeholder: locales.BotsSkillDescPlaceholder,
					OnSubmit:    e.save,
				})
				buildAreaField(areaFieldSpec{
					key: "bots-skill-content", value: e.content,
					label: locales.BotsSkillContentLabel, placeholder: locales.BotsSkillContentPlaceholder,
					minHeight: skillContentMinH, maxHeight: skillContentMaxH,
				})
				ui.Show(func() bool { return e.errText.Get() != "" }, func() {
					ui.Text(e.errText).Style(
						s.FontSize(theme.FontCaption),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })),
					)
				})
			})
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Padding(theme.Space20), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
				action.Button(action.ButtonSpec{
					Key: "bots-skill-cancel", Label: locales.CommonCancel, Tone: action.ToneOutline, Size: action.SizeXL,
					Disabled: e.saving.Get, OnClick: e.close,
				})
				action.Button(action.ButtonSpec{
					Key: "bots-skill-ok", Label: locales.CommonSave, Tone: action.TonePrimary, Size: action.SizeXL,
					Disabled: func() bool { return e.saving.Get() || !e.valid() },
					OnClick:  e.save,
				})
			})
		},
	})
}

func (e *skillEditor) close() {
	if !e.saving.Peek() {
		e.k.editing.Set("")
	}
}

// taken 报告名字已被另一个技能占用。
func (e *skillEditor) taken() bool {
	name := strings.TrimSpace(e.name.Get())
	return name != e.original && e.k.skill(name).Name != ""
}

func (e *skillEditor) nameProblem() bool {
	name := strings.TrimSpace(e.name.Get())
	return name != "" && (len(name) > maxSkillNameLen || !skillNameRe.MatchString(name) || e.taken())
}

// nameHint 在名字下面说明规则；名字被占用时直接说出来。
func (e *skillEditor) nameHint() string {
	if e.taken() {
		return locales.BotsSkillNameTaken(strings.TrimSpace(e.name.Get()))
	}
	return locales.BotsSkillNameHint()
}

func (e *skillEditor) valid() bool {
	name, desc := strings.TrimSpace(e.name.Get()), strings.TrimSpace(e.desc.Get())
	content := strings.TrimSpace(e.content.Get())
	return name != "" && !e.nameProblem() && desc != "" && utf8.RuneCountInString(desc) <= maxSkillDescRunes &&
		content != "" && len(content) <= maxSkillContent
}

func (e *skillEditor) save() {
	if e.saving.Peek() || !ui.Untrack(e.valid) {
		return
	}
	e.saving.Set(true)
	e.errText.Set("")
	args := skillArgs{
		Name: strings.TrimSpace(e.name.Peek()), Description: e.desc.Peek(), Content: e.content.Peek(), Original: e.original,
	}
	e.k.call(rpcSkillSave, args, func(err error) {
		e.saving.Set(false)
		if err != nil {
			e.errText.Set(locales.BotsSaveFailedDetail(err.Error()))
			return
		}
		e.k.editing.Set("")
	})
}

// buildRemoveConfirm 删除技能前确认一次：一句话说清后果，删除失败时留在弹窗里说明。
func (k *skillsSection) buildRemoveConfirm(name string) {
	r := theme.Reader()
	deleting := ui.NewSignal(false)
	errText := ui.NewSignal("")
	closeDialog := func() {
		if !deleting.Peek() {
			k.removing.Set("")
		}
	}
	titleFn := func() string { return locales.BotsSkillDeleteTitle(name) }
	ui.DynamicOn(deleting.Get, func(busy bool) {
		overlay.ConfirmDialog(overlay.ConfirmDialogSpec{
			DialogKey:       "bots-skill-delete",
			Label:           titleFn,
			Icon:            icons.Trash2,
			Title:           titleFn,
			Detail:          locales.BotsSkillDeleteDetail,
			BlockClose:      deleting.Get,
			CancelKey:       "bots-skill-delete-cancel",
			CancelLabel:     locales.CommonCancel,
			CancelDisabled:  busy,
			ConfirmKey:      "bots-skill-delete-ok",
			ConfirmLabel:    locales.CommonDelete,
			ConfirmTone:     overlay.DialogToneDanger,
			ConfirmDisabled: busy,
			Body: func() {
				ui.Show(func() bool { return errText.Get() != "" }, func() {
					ui.Text(errText).Style(
						s.FontSize(theme.FontCaption),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })),
					)
				})
			},
			OnCancel: closeDialog,
			OnConfirm: func() {
				if deleting.Peek() {
					return
				}
				deleting.Set(true)
				errText.Set("")
				k.call(rpcSkillDelete, skillArgs{Name: name}, func(err error) {
					deleting.Set(false)
					if err != nil {
						errText.Set(locales.BotsDeleteFailed(err.Error()))
						return
					}
					k.removing.Set("")
				})
			},
		})
	})
}
