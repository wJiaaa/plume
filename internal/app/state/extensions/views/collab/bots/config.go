// config.go 渲染智能体配置页（草稿与已创建共用）：头像、名称、描述、模型、指令、权限，已创建的再加记忆与技能，
// 以及拿当前内容和已保存版本比较的底栏。模型、记忆和技能都即时生效，不算未保存。
package bots

import (
	"encoding/json"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

const (
	maxNameRunes        = 40
	maxDescriptionRunes = 120
	maxInstructionRunes = 20000
	configMaxWidth      = 640
	configAvatarSize    = 64
	modelPickerWidth    = 240
)

// formValues 是配置页里会被「保存」写回插件的字段。
type formValues struct {
	Name         string
	Avatar       string
	Description  string
	Instructions string
	Permission   string
}

func valuesOf(b botRecord) formValues {
	return formValues{Name: b.Name, Avatar: b.Avatar, Description: b.Description, Instructions: b.Instructions, Permission: b.Permission}
}

type configForm struct {
	p     *pageCtrl
	botID string // 草稿为空

	name, desc, instr, avatar, model *ui.Signal[string]
	perm                             *ui.Signal[int]
	saved                            *ui.Signal[formValues]
	ready, busy, failed, avatarOpen  *ui.Signal[bool]

	lastPerm    int
	nameAtFocus string
	nameEl      ui.Element
	descEl      ui.Element
	avatarEl    ui.Element
	fetchSeq    uint64
	disposed    bool
}

func newConfigForm(p *pageCtrl, botID string) *configForm {
	var init formValues
	model := ""
	if botID == "" {
		if d := p.ws.draft; d != nil {
			init = formValues{Name: d.Name, Avatar: d.Avatar, Description: d.Description, Instructions: d.Instructions, Permission: d.Permission}
			model = d.Model
		}
	} else if b, ok := p.ws.botByID(botID); ok {
		init = valuesOf(b)
	}
	return &configForm{
		p:          p,
		botID:      botID,
		name:       ui.NewSignal(init.Name),
		desc:       ui.NewSignal(init.Description),
		instr:      ui.NewSignal(init.Instructions),
		avatar:     ui.NewSignal(init.Avatar),
		model:      ui.NewSignal(model),
		perm:       ui.NewSignal(permIndex(init.Permission)),
		saved:      ui.NewSignal(init),
		ready:      ui.NewSignal(botID == ""),
		busy:       ui.NewSignal(false),
		failed:     ui.NewSignal(false),
		avatarOpen: ui.NewSignal(false),
		lastPerm:   permIndex(init.Permission),
	}
}

func (f *configForm) isDraft() bool { return f.botID == "" }

func (f *configForm) selfID() string {
	if f.isDraft() {
		return draftID
	}
	return f.botID
}

func (f *configForm) current() formValues {
	return formValues{Name: f.name.Get(), Avatar: f.avatar.Get(), Description: f.desc.Get(), Instructions: f.instr.Get(), Permission: permValue(f.perm.Get())}
}

func (f *configForm) peek() formValues {
	return formValues{Name: f.name.Peek(), Avatar: f.avatar.Peek(), Description: f.desc.Peek(), Instructions: f.instr.Peek(), Permission: permValue(f.perm.Peek())}
}

// dirty 报告已创建智能体的配置和已保存版本不同；内容改回去后自动恢复为干净。
func (f *configForm) dirty() bool {
	return !f.isDraft() && f.ready.Get() && f.current() != f.saved.Get()
}

func validValues(v formValues) bool {
	return charCount(v.Name) <= maxNameRunes && charCount(v.Description) <= maxDescriptionRunes && charCount(v.Instructions) <= maxInstructionRunes
}

func (f *configForm) build() {
	c := ui.Current()
	ws := f.p.ws
	ui.OnCleanup(func() { f.disposed = true })
	if !f.isDraft() {
		if c != nil {
			c.Post(f.fetch)
		}
		// 列表变化（其他窗口改了它）时，没有未保存改动才重新拉取全文。
		firstList := true
		ui.Watch(ws.listRev.Get, func(_, _ uint64) {
			if firstList {
				firstList = false
				return
			}
			if !f.busy.Peek() && !ui.Untrack(f.dirty) {
				f.fetch()
			}
		})
	}
	consumeRename := func() {
		if ws.renameTarget == f.selfID() {
			ws.renameTarget = ""
			if f.nameEl.Valid() {
				f.nameEl.Focus()
			}
		}
	}
	firstRename := true
	ui.Watch(ws.renameReq.Get, func(_, _ uint64) {
		if firstRename {
			firstRename = false
			if c != nil {
				c.Post(func() {
					if !f.disposed {
						consumeRename()
					}
				})
			}
			return
		}
		consumeRename()
	})

	scroll := ui.NewScrollState()
	ui.Column().Key("bots-cfg-"+f.selfID()).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.MinWidth(0)).Children(func() {
		layout.NativeScroll("bots-cfg-scroll-"+f.selfID(), scroll, layout.NativeScrollOptions{}, func() {
			ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(28, 24, 32, 24)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.MaxWidth(configMaxWidth), s.Gap(26)).Children(func() {
					f.buildIdentity()
					f.buildModelRow()
					f.buildInstructions()
					f.buildPermission()
					if !f.isDraft() {
						newMemorySection(f.p, f.botID).build()
						newSkillsSection(f.p, f.botID).build()
					}
				})
			})
		})
		f.buildFooter()
	})
	buildAvatarPicker(avatarPickerSpec{
		key:      "bots-cfg-avatar-" + f.selfID(),
		deps:     f.p.deps,
		open:     f.avatarOpen,
		anchor:   &f.avatarEl,
		selected: f.avatar.Get,
		used:     f.usedAvatars,
		onPick: func(k string) {
			f.avatar.Set(k)
			f.syncDraft()
		},
	})
}

// usedAvatars 返回其他智能体正在用的头像键，选择浮层里把它们显示得淡一些。
func (f *configForm) usedAvatars() map[string]bool {
	used := map[string]bool{}
	for _, b := range f.p.ws.bots {
		if b.ID != f.botID {
			used[b.Avatar] = true
		}
	}
	return used
}

// syncDraft 把草稿表单写回工作区，切走再回来时还能接着写；已创建的智能体不需要。
func (f *configForm) syncDraft() {
	ws := f.p.ws
	if !f.isDraft() || ws.draft == nil {
		return
	}
	v := f.peek()
	*ws.draft = botDraft{Avatar: v.Avatar, Name: v.Name, Description: v.Description, Instructions: v.Instructions, Permission: v.Permission, Model: f.model.Peek()}
	ws.draftRev.Set(ws.draftRev.Peek() + 1)
}

func (f *configForm) buildIdentity() {
	r := theme.Reader()
	id := f.selfID()
	ui.Row().Key("bots-cfg-id-"+id).Style(s.Width(s.Fill), s.Gap(theme.Space16), s.Align(s.Center)).Children(func() {
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:         "bots-cfg-avatar-btn-" + id,
			Label:       locales.BotsChooseAvatar,
			Tooltip:     locales.BotsChooseAvatar,
			Tone:        primitive.ToneGhost,
			Radius:      primitive.RadiusPill,
			Width:       configAvatarSize + 8,
			Height:      configAvatarSize + 8,
			Align:       s.Center,
			Justify:     s.Center,
			HasExpanded: true,
			Expanded:    f.avatarOpen.Get,
			Ref:         &f.avatarEl,
			OnClick:     func() { f.avatarOpen.Set(!f.avatarOpen.Peek()) },
			Children: func(primitive.InteractiveState) {
				buildAvatar("bots-cfg-av-"+id, f.p.deps, f.avatar.Get, configAvatarSize)
			},
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			f.buildNameInput(r)
			ui.Row().Key("bots-cfg-desc-box-" + id).Style(inlineFieldStyle(r, 30)...).Children(func() {
				ui.TextInputBase(f.desc).
					Placeholder(locales.BotsDescriptionPlaceholder).
					OnChange(f.syncDraft).
					Key("bots-cfg-desc-"+id).
					Label(locales.BotsDescriptionPlaceholder).
					Style(
						s.FontSize(theme.FontSmall), s.Grow(1), s.MinWidth(0),
						s.PlaceholderColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
					).
					ContextMenu(func(menu *ui.Menu) { menu.EditItems() }).
					Ref(&f.descEl)
			})
		})
	})
}

// buildNameInput 渲染就地编辑的名称：回车完成并跳到描述，Esc 恢复聚焦前的名字，清空后离开也会恢复。
func (f *configForm) buildNameInput(r ui.Reader[theme.Palette]) {
	id := f.selfID()
	ui.Row().Key("bots-cfg-name-box-" + id).Style(inlineFieldStyle(r, 36)...).Children(func() {
		in := ui.TextInputBase(f.name).
			Placeholder(locales.BotsDefaultName).
			OnChange(f.syncDraft).
			OnTextKey(func(k ui.TextKey) bool {
				if k.Mods != 0 {
					return false
				}
				switch k.Key {
				case ui.KeyEnter:
					if f.descEl.Valid() {
						f.descEl.Focus()
					}
					return true
				case ui.KeyEscape:
					k.SetText(f.nameAtFocus)
					f.syncDraft()
					return true
				default:
					return false
				}
			}).
			Key("bots-cfg-name-"+id).
			Label(locales.BotsNameLabel).
			Style(
				s.FontSize(18), s.FontWeight(theme.WeightSemibold), s.Grow(1), s.MinWidth(0),
				s.PlaceholderColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
			).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() }).
			Ref(&f.nameEl)
		in.OnFocus(func(focused bool) {
			if focused {
				f.nameAtFocus = f.name.Peek()
				return
			}
			if strings.TrimSpace(f.name.Peek()) == "" && f.nameAtFocus != "" {
				f.name.Set(f.nameAtFocus)
				f.syncDraft()
			}
		})
	})
}

// inlineFieldStyle 是看起来像文字、悬停和聚焦时才显出输入框的样式。
func inlineFieldStyle(r ui.Reader[theme.Palette], height float32) []s.Attr {
	return []s.Attr{
		s.Width(s.Fill), s.Height(height), s.Padding(0, theme.Space8), s.Align(s.Center),
		s.BorderWidth(1), s.BorderColor(s.Transparent),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Radius(cur.RBtn),
				s.Hover(s.Background(cur.CardHover)),
				s.FocusWithin(s.Background(cur.Input), s.BorderColor(cur.Accent.Alpha(0.55))),
				theme.HoverWithAttr(motion.FieldFocusSpec(), cur.Animating),
			)
		}),
	}
}

func (f *configForm) fieldLabel(text func() string) {
	r := theme.Reader()
	ui.Text(text).Style(
		s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.Grow(1), s.MinWidth(0), s.SingleLine(true),
		s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
	)
}

// buildModelRow 渲染模型菜单。已创建的智能体直接改会话模型，回复中禁用；草稿记下选择，创建时带上。
func (f *configForm) buildModelRow() {
	deps := f.p.deps
	if deps.ModelPicker == nil {
		return
	}
	ws := f.p.ws
	id := f.selfID()
	ui.Row().Key("bots-cfg-model-"+id).Style(s.Width(s.Fill), s.Gap(theme.Space12), s.Align(s.Center)).Children(func() {
		f.fieldLabel(locales.BotsFieldModel)
		if f.isDraft() {
			ui.DynamicOn(f.model.Get, func(sel string) {
				deps.ModelPicker(ModelPickerOptions{
					Key: "bots-model-draft", Selected: sel, Width: modelPickerWidth,
					FollowDefaultLabel: locales.BotsModelFollowDefault,
					OnSelect: func(modelID string) {
						f.model.Set(modelID)
						f.syncDraft()
					},
				})
			})
			return
		}
		sessionID := func() string { return ws.readRecord(f.botID).SessionID }
		ui.DynamicOn(func() string { return deps.meta(sessionID()).ModelID }, func(sel string) {
			deps.ModelPicker(ModelPickerOptions{
				Key: "bots-model-" + f.botID, Selected: sel, Width: modelPickerWidth,
				FollowDefaultLabel: locales.BotsModelFollowDefault,
				Disabled:           func() bool { return deps.meta(sessionID()).Running },
				OnSelect: func(modelID string) {
					if sid := ui.Untrack(sessionID); modelID != "" && sid != "" && deps.SetSessionModel != nil {
						deps.SetSessionModel(sid, modelID)
					}
				},
			})
		})
	})
}

func (f *configForm) buildInstructions() {
	r := theme.Reader()
	id := f.selfID()
	ui.Column().Key("bots-cfg-instr-"+id).Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space12), s.Align(s.Center)).Children(func() {
			f.fieldLabel(locales.BotsFieldInstructions)
			ui.Text(func() string { return locales.BotsCharCount(charCount(f.instr.Get())) }).Style(
				s.FontSize(theme.FontCaption), s.NoShrink(true), s.FontFeatures("tnum"),
				s.Dynamic(func() s.Attr {
					cur := r.Get()
					if charCount(f.instr.Get()) > maxInstructionRunes {
						return s.TextColor(cur.Danger)
					}
					return s.TextColor(cur.InkFaint)
				}),
			)
		})
		ui.Box().Key("bots-cfg-instr-box-"+id).Style(
			s.Width(s.Fill), s.Padding(theme.Space10, theme.Space12), s.BorderWidth(1),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(
					s.Radius(cur.RBtn), s.Background(cur.Input), s.BorderColor(cur.Line),
					s.Hover(s.BorderColor(cur.InkFaint.Alpha(0.55))),
					s.FocusWithin(s.BorderColor(cur.Accent.Alpha(0.55))),
					theme.HoverWithAttr(motion.FieldFocusSpec(), cur.Animating),
				)
			}),
		).Children(func() {
			ui.TextAreaBase(f.instr).
				Placeholder(locales.BotsInstructionsPlaceholder).
				OnChange(f.syncDraft).
				Key("bots-cfg-instr-in-"+id).
				Label(locales.BotsFieldInstructions).
				Style(
					s.Width(s.Fill), s.MinHeight(200), s.MaxHeight(420),
					s.FontSize(theme.FontControl), s.LineHeight(1.55),
					s.PlaceholderColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
				).
				ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
		})
	})
}

// buildPermission 渲染三档权限。全局是「请求批准」时选「帮我批准」会弹回原档，并常驻一行说明。
func (f *configForm) buildPermission() {
	r := theme.Reader()
	deps := f.p.deps
	id := f.selfID()
	ui.Column().Key("bots-cfg-perm-"+id).Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space12), s.Align(s.Center)).Children(func() {
			f.fieldLabel(locales.BotsFieldPermission)
			form.SegmentedOptions("bots-cfg-perm-seg-"+id, f.perm, []form.SegmentedOption{
				{Label: locales.BotsPermissionFollow},
				{Label: locales.SettingsPermissionAuto},
				{Label: locales.SettingsPermissionAsk},
			}, true, func(i int) {
				if !permAllowed(permValue(i), deps.globalPermission()) {
					f.perm.Set(f.lastPerm)
					return
				}
				f.lastPerm = i
				f.syncDraft()
			})
		})
		ui.Show(func() bool { return deps.globalPermission() == permAsk }, func() {
			ui.Text(locales.BotsPermissionNoLooser).Style(
				s.FontSize(theme.FontCaption), s.LineHeight(1.5),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
			)
		})
	})
}

// buildFooter 渲染底栏。草稿只有「创建」；已创建的智能体只在有改动或保存中时出现。
func (f *configForm) buildFooter() {
	r := theme.Reader()
	id := f.selfID()
	visible := func() bool { return f.isDraft() || f.busy.Get() || f.dirty() }
	ui.Show(visible, func() {
		ui.Row().Key("bots-cfg-footer-"+id).Style(
			s.Width(s.Fill), s.Height(56), s.Padding(0, theme.Space20), s.Gap(theme.Space12),
			s.Align(s.Center), s.NoShrink(true), s.BorderWidth(1, 0, 0, 0),
			s.BorderColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })),
		).Children(func() {
			ui.Text(f.footerStatus).Style(
				s.FontSize(theme.FontSmall), s.Grow(1), s.MinWidth(0), s.SingleLine(true),
				s.Dynamic(func() s.Attr {
					cur := r.Get()
					if f.failed.Get() {
						return s.TextColor(cur.Danger)
					}
					return s.TextColor(cur.InkMuted)
				}),
			)
			action.Button(action.ButtonSpec{
				Key:      "bots-cfg-submit-" + id,
				Label:    f.footerAction,
				Tone:     action.TonePrimary,
				Pill:     true,
				Disabled: func() bool { return f.busy.Get() || !validValues(f.current()) },
				OnClick:  f.submit,
			})
		})
	})
}

func (f *configForm) footerStatus() string {
	switch {
	case f.isDraft() && f.failed.Get():
		return locales.BotsCreateFailed()
	case f.isDraft():
		return locales.BotsDraftHint()
	case f.failed.Get():
		return locales.BotsSaveFailed()
	default:
		return locales.BotsUnsavedChanges()
	}
}

func (f *configForm) footerAction() string {
	switch {
	case f.busy.Get() && f.isDraft():
		return locales.BotsCreating()
	case f.busy.Get():
		return locales.BotsSaving()
	case f.failed.Get():
		return locales.CommonRetry()
	case f.isDraft():
		return locales.CommonCreate()
	default:
		return locales.CommonSave()
	}
}

func (f *configForm) submit() {
	if f.busy.Peek() || !validValues(f.peek()) {
		return
	}
	if f.isDraft() {
		f.create()
		return
	}
	f.save()
}

// fetch 拉取带指令全文的记录。
func (f *configForm) fetch() {
	if f.disposed || f.isDraft() {
		return
	}
	f.fetchSeq++
	seq := f.fetchSeq
	callRPC(f.p.view, rpcGet, idArgs{ID: f.botID}, func(raw json.RawMessage, err error) {
		if f.disposed || seq != f.fetchSeq {
			return
		}
		var res botResult
		if err == nil {
			err = decodeResult(raw, &res)
		}
		if err == nil {
			f.applyRecord(res.Bot, f.saved.Peek())
		}
	})
}

// applyRecord 采纳插件返回的记录：只覆盖仍等于 baseline 的字段，用户在请求途中的新改动保留。
func (f *configForm) applyRecord(b botRecord, baseline formValues) {
	next := valuesOf(b)
	syncField := func(sig *ui.Signal[string], base, val string) {
		if sig.Peek() == base {
			sig.Set(val)
		}
	}
	syncField(f.name, baseline.Name, next.Name)
	syncField(f.avatar, baseline.Avatar, next.Avatar)
	syncField(f.desc, baseline.Description, next.Description)
	syncField(f.instr, baseline.Instructions, next.Instructions)
	if permValue(f.perm.Peek()) == baseline.Permission {
		f.perm.Set(permIndex(next.Permission))
		f.lastPerm = permIndex(next.Permission)
	}
	f.saved.Set(next)
	f.ready.Set(true)
}

// save 只把和已保存版本不同的字段发给插件；名字清空时沿用已保存的名字。
func (f *configForm) save() {
	cur, saved := f.peek(), f.saved.Peek()
	cur.Name = strings.TrimSpace(cur.Name)
	if cur.Name == "" {
		cur.Name = saved.Name
	}
	patch := botPatch{ID: f.botID}
	pick := func(dst **string, val, old string) {
		if val != old {
			v := val
			*dst = &v
		}
	}
	pick(&patch.Name, cur.Name, saved.Name)
	pick(&patch.Avatar, cur.Avatar, saved.Avatar)
	pick(&patch.Description, cur.Description, saved.Description)
	pick(&patch.Instructions, cur.Instructions, saved.Instructions)
	pick(&patch.Permission, cur.Permission, saved.Permission)
	f.busy.Set(true)
	f.failed.Set(false)
	sent := f.peek()
	callRPC(f.p.view, rpcUpdate, patch, func(raw json.RawMessage, err error) {
		if f.disposed {
			return
		}
		f.busy.Set(false)
		var res botResult
		if err == nil {
			err = decodeResult(raw, &res)
		}
		if err != nil {
			f.failed.Set(true)
			return
		}
		f.applyRecord(res.Bot, sent)
		f.p.ws.applyRecord(res.Bot)
	})
}

// create 依次让插件建目录、写文件、建私聊会话并保存记录，成功后切到它的对话。
func (f *configForm) create() {
	cur := f.peek()
	name := strings.TrimSpace(cur.Name)
	if name == "" {
		name = locales.BotsDefaultName()
	}
	patch := botPatch{
		Name: &name, Avatar: &cur.Avatar, Description: &cur.Description,
		Instructions: &cur.Instructions, Permission: &cur.Permission, Model: f.model.Peek(),
	}
	ws := f.p.ws
	f.busy.Set(true)
	f.failed.Set(false)
	callRPC(f.p.view, rpcCreate, patch, func(raw json.RawMessage, err error) {
		var res botResult
		if err == nil {
			err = decodeResult(raw, &res)
		}
		if f.disposed {
			// 已经离开草稿：仍要收掉草稿、补上新记录，免得重复创建。
			if err == nil {
				ws.completeCreate(res.Bot, false)
			}
			return
		}
		f.busy.Set(false)
		if err != nil {
			f.failed.Set(true)
			return
		}
		ws.completeCreate(res.Bot, true)
	})
}
