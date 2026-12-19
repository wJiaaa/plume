// config.go 渲染已创建拍档的配置页：头像、名称、描述、模型、指令、权限、记忆与技能。
// 改了就自动保存（停手片刻后存，离开时把没存的存掉），失败时底部说明并可重试。
package bots

import (
	"encoding/json"
	"strings"
	"time"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/icons"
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
	// autoSaveDelay 是停手多久后自动保存，打字时不会每个字都存一次。
	autoSaveDelay = 600 * time.Millisecond
)

// formValues 是配置页里自动保存写回插件的字段。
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
	botID string

	name, desc, instr, avatar *ui.Signal[string]
	perm                      *ui.Signal[int]
	saved                     *ui.Signal[formValues]
	ready, busy, avatarOpen   *ui.Signal[bool]
	// saveErr 是上一次自动保存失败的原因，空表示没问题。
	saveErr *ui.Signal[string]

	ctx         *ui.Context
	cancelSave  func()
	lastPerm    int
	nameAtFocus string
	nameEl      ui.Element
	descEl      ui.Element
	avatarEl    ui.Element
	fetchSeq    uint64
	disposed    bool
}

func newConfigForm(p *pageCtrl, botID string) *configForm {
	b, _ := p.ws.botByID(botID)
	init := valuesOf(b)
	return &configForm{
		p:          p,
		botID:      botID,
		name:       ui.NewSignal(init.Name),
		desc:       ui.NewSignal(init.Description),
		instr:      ui.NewSignal(init.Instructions),
		avatar:     ui.NewSignal(init.Avatar),
		perm:       ui.NewSignal(permIndex(init.Permission)),
		saved:      ui.NewSignal(init),
		ready:      ui.NewSignal(false),
		busy:       ui.NewSignal(false),
		saveErr:    ui.NewSignal(""),
		avatarOpen: ui.NewSignal(false),
		lastPerm:   permIndex(init.Permission),
	}
}

func (f *configForm) current() formValues {
	return formValues{Name: f.name.Get(), Avatar: f.avatar.Get(), Description: f.desc.Get(), Instructions: f.instr.Get(), Permission: permValue(f.perm.Get())}
}

func (f *configForm) peek() formValues {
	return formValues{Name: f.name.Peek(), Avatar: f.avatar.Peek(), Description: f.desc.Peek(), Instructions: f.instr.Peek(), Permission: permValue(f.perm.Peek())}
}

// normalized 是插件保存后会得到的样子，规则与插件 records.go 一致：名称和描述压成一行，指令去掉首尾空白。
// 只按它判断有没有改动，所以打字途中末尾的空格或换行不算改动，也不会被保存结果抹掉。
func normalized(v formValues) formValues {
	v.Name = singleLine(v.Name)
	v.Description = singleLine(v.Description)
	v.Instructions = strings.TrimSpace(strings.ReplaceAll(v.Instructions, "\r\n", "\n"))
	return v
}

func singleLine(raw string) string {
	return strings.Join(strings.FieldsFunc(raw, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
}

// pending 返回要保存的内容以及是否需要保存；名字清空时沿用已保存的名字（离开名字框时也会恢复）。
func (f *configForm) pending() (formValues, bool) {
	saved := f.saved.Peek()
	v := normalized(f.peek())
	if v.Name == "" {
		v.Name = saved.Name
	}
	return v, f.ready.Peek() && v != saved && validValues(v)
}

func validValues(v formValues) bool {
	return charCount(v.Name) <= maxNameRunes && charCount(v.Description) <= maxDescriptionRunes && charCount(v.Instructions) <= maxInstructionRunes
}

func (f *configForm) build() {
	c := ui.Current()
	ws := f.p.ws
	id := f.botID
	f.ctx = c
	ui.OnCleanup(func() {
		f.flush()
		f.disposed = true
	})
	if c != nil {
		c.Post(f.fetch)
	}
	// 改了就在停手片刻后保存；保存途中的新改动等结果回来再存；切去对话时立刻存，下一句话就按新配置来。
	ui.Watch(func() formValues { return normalized(f.current()) }, func(_, _ formValues) {
		if f.ready.Peek() {
			f.scheduleSave()
		}
	})
	ui.Watch(ws.tab.Get, func(tab, _ int) {
		if tab != tabConfig {
			f.flush()
		}
	})
	// 列表变化（其他窗口改了它）时，没有未保存改动才重新拉取全文。
	firstList := true
	ui.Watch(ws.listRev.Get, func(_, _ uint64) {
		if firstList {
			firstList = false
			return
		}
		if _, changed := f.pending(); !f.busy.Peek() && !changed {
			f.fetch()
		}
	})

	scroll := ui.NewScrollState()
	ui.Column().Key("bots-cfg-"+id).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.MinWidth(0)).Children(func() {
		layout.NativeScroll("bots-cfg-scroll-"+id, scroll, layout.NativeScrollOptions{}, func() {
			ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(theme.Space16, 24, 32, 24)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.MaxWidth(configMaxWidth), s.Gap(theme.Space24)).Children(func() {
					f.buildIdentity()
					// 和设置页一样：浅底上放白卡，一行一项，左边图标和名称，右边控件。
					table.ReactiveSectionBlock(nil, nil, func() {
						f.buildModelRow()
						f.buildPermission()
					})
					buildInstructionsField("bots-cfg-instr-"+id, f.instr, 200, 420, true)
					newMemorySection(f.p, id).build()
					newSkillsSection(f.p, id).build()
					ui.Row().Style(s.Width(s.Fill)).Children(func() {
						action.Button(action.ButtonSpec{
							Key:     "bots-cfg-delete-" + id,
							Label:   locales.BotsDeleteAgent,
							Icon:    icons.Trash2,
							Tone:    action.ToneDangerOutline,
							OnClick: func() { ws.deleteTarget.Set(id) },
						})
					})
				})
			})
		})
		f.buildSaveError()
	})
	buildAvatarPicker(avatarPickerSpec{
		key:      "bots-cfg-avatar-" + id,
		deps:     f.p.deps,
		open:     f.avatarOpen,
		anchor:   &f.avatarEl,
		selected: f.avatar.Get,
		used:     func() map[string]bool { return usedAvatars(ws.bots, id) },
		onPick:   f.avatar.Set,
	})
}

// usedAvatars 返回除 self 以外的拍档正在用的头像键，选择浮层里把它们显示得淡一些。
func usedAvatars(bots []botRecord, self string) map[string]bool {
	used := map[string]bool{}
	for _, b := range bots {
		if b.ID != self {
			used[b.Avatar] = true
		}
	}
	return used
}

func (f *configForm) buildIdentity() {
	r := theme.Reader()
	id := f.botID
	ui.Row().Key("bots-cfg-id-"+id).Style(s.Width(s.Fill), s.Gap(theme.Space16), s.Align(s.Center)).Children(func() {
		buildAvatarButton("bots-cfg-avatar-btn-"+id, f.p.deps, f.avatar.Get, configAvatarSize, f.avatarOpen, &f.avatarEl)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			f.buildNameInput(r)
			ui.Row().Key("bots-cfg-desc-box-" + id).Style(inlineFieldStyle(r, 30)...).Children(func() {
				ui.TextInputBase(f.desc).
					Placeholder(locales.BotsDescriptionPlaceholder).
					MaxLength(maxDescriptionRunes).
					Key("bots-cfg-desc-"+id).
					Label(locales.BotsDescriptionPlaceholder).
					Style(
						s.FontSize(theme.FontSmall), s.Grow(1), s.MinWidth(0),
						s.PlaceholderColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
					).
					ContextMenu(theme.EditContextMenu).
					Ref(&f.descEl)
			})
		})
	})
}

// buildAvatarButton 渲染可点的圆形头像，点开小动物选择浮层；配置页和新建弹窗共用。
func buildAvatarButton(key string, deps hostKit, avatarKey func() string, size float32, open *ui.Signal[bool], anchor *ui.Element) {
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:         key,
		Label:       locales.BotsChooseAvatar,
		Tooltip:     locales.BotsChooseAvatar,
		Tone:        primitive.ToneGhost,
		Radius:      primitive.RadiusPill,
		Width:       size + 8,
		Height:      size + 8,
		Align:       s.Center,
		Justify:     s.Center,
		HasExpanded: true,
		Expanded:    open.Get,
		Ref:         anchor,
		OnClick:     func() { open.Set(!open.Peek()) },
		Children: func(primitive.InteractiveState) {
			buildAvatar(key+"-av", deps, avatarKey, size)
		},
	})
}

// buildNameInput 渲染就地编辑的名称：回车完成并跳到描述，Esc 恢复聚焦前的名字，清空后离开也会恢复，所以空着时占位显示已保存的名字。
func (f *configForm) buildNameInput(r ui.Reader[theme.Palette]) {
	id := f.botID
	ui.Row().Key("bots-cfg-name-box-" + id).Style(inlineFieldStyle(r, 36)...).Children(func() {
		in := ui.TextInputBase(f.name).
			Placeholder(func() string { return f.saved.Get().Name }).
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
					// 改过名时 Esc 先恢复；没改过就不拦，交给配置弹窗关闭。
					if f.name.Peek() == f.nameAtFocus {
						return false
					}
					k.SetText(f.nameAtFocus)
					return true
				default:
					return false
				}
			}).
			MaxLength(maxNameRunes).
			Key("bots-cfg-name-"+id).
			Label(locales.BotsNameLabel).
			Style(
				s.FontSize(18), s.FontWeight(theme.WeightSemibold), s.Grow(1), s.MinWidth(0),
				s.PlaceholderColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
			).
			ContextMenu(theme.EditContextMenu).
			Ref(&f.nameEl)
		in.OnFocus(func(focused bool) {
			if focused {
				f.nameAtFocus = f.name.Peek()
				return
			}
			if strings.TrimSpace(f.name.Peek()) == "" && f.nameAtFocus != "" {
				f.name.Set(f.nameAtFocus)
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

func fieldLabel(text func() string) {
	r := theme.Reader()
	ui.Text(text).Style(
		s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.Grow(1), s.MinWidth(0), s.SingleLine(true),
		s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
	)
}

// buildModelRow 渲染模型菜单：只能选具体的文本模型，选了立即保存，私聊和群聊下一轮就用上。
func (f *configForm) buildModelRow() {
	deps := f.p.deps
	if deps.ModelMenu == nil {
		return
	}
	ws := f.p.ws
	id := f.botID
	r := theme.Reader()
	saving := ui.NewSignal(false)
	errText := ui.NewSignal("")
	// 没选模型，或选的模型已经从设置里删掉了，都提示换一个。
	hint := func() string {
		model := ws.readRecord(id).Model
		switch {
		case errText.Get() != "":
			return errText.Get()
		case model == "":
			return locales.BotsModelRequired()
		case deps.textModel(model) == "":
			return locales.BotsModelGone()
		}
		return ""
	}
	ui.Column().Key("bots-cfg-model-" + id).Style(s.Width(s.Fill)).Children(func() {
		table.ReactiveSettingRowWithIcon(icons.Brain, locales.BotsFieldModel, nil, func() {
			ui.DynamicOn(func() string { return ws.readRecord(id).Model }, func(sel string) {
				deps.ModelMenu(modelMenuSpec{
					Key: "bots-model-" + id, Selected: sel, Width: modelPickerWidth, NoEngines: true,
					Placeholder: locales.BotsModelRequired,
					Disabled:    saving.Get,
					OnSelect: func(modelID string) {
						if modelID == "" || modelID == sel || f.disposed {
							return
						}
						saving.Set(true)
						errText.Set("")
						ws.patchBot(botPatch{ID: id, Model: &modelID}, func(err error) {
							if f.disposed {
								return
							}
							saving.Set(false)
							if err != nil {
								errText.Set(locales.BotsSaveFailedDetail(err.Error()))
							}
						})
					},
				})
			})
		})
		// 红字接在这一行下面，和名称左边对齐。
		ui.Show(func() bool { return hint() != "" }, func() {
			ui.Text(hint).Style(
				s.FontSize(theme.FontCaption), s.LineHeight(1.48), s.Margin(-4, 0, 0, 0),
				s.Padding(0, theme.Space16, theme.Space12, settingRowTextInset),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })),
			)
		})
	})
}

// buildInstructionsField 渲染「指令」标题、字数和多行输入框；配置页和新建弹窗共用，高度按场景传入，section 见 areaFieldSpec。
func buildInstructionsField(key string, value *ui.Signal[string], minHeight, maxHeight float32, section bool) {
	buildAreaField(areaFieldSpec{
		key: key, value: value, label: locales.BotsFieldInstructions, placeholder: locales.BotsInstructionsPlaceholder,
		minHeight: minHeight, maxHeight: maxHeight, maxLen: maxInstructionRunes, section: section,
		count: func(v string) string { return locales.BotsCharCount(charCount(v)) },
		over:  func(v string) bool { return charCount(v) > maxInstructionRunes },
	})
}

// areaFieldSpec 描述一项带标题的多行输入：count 非空时标题右侧显示计数，over 为真时计数标红。
type areaFieldSpec struct {
	key                  string
	value                *ui.Signal[string]
	label, placeholder   func() string
	minHeight, maxHeight float32
	maxLen               int // 最多能输入多少字，0 不限
	count                func(string) string
	over                 func(string) bool
	// section 为真时标题和计数照设置页的分组标题写（配置页用），输入框圆角同设置页卡片；弹窗里仍是普通表单标题。
	section bool
}

func buildAreaField(sp areaFieldSpec) {
	r := theme.Reader()
	count := func() {
		if sp.count == nil {
			return
		}
		ui.Text(func() string { return sp.count(sp.value.Get()) }).Style(
			s.FontSize(theme.FontCaption), s.NoShrink(true), s.FontFeatures("tnum"),
			s.Dynamic(func() s.Attr {
				cur := r.Get()
				if sp.over != nil && sp.over(sp.value.Get()) {
					return s.TextColor(cur.Danger)
				}
				return s.TextColor(cur.InkFaint)
			}),
		)
	}
	ui.Column().Key(sp.key).Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
		if sp.section {
			table.SectionHeader(sp.label, count)
		} else {
			ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space12), s.Align(s.Center)).Children(func() {
				fieldLabel(sp.label)
				count()
			})
		}
		ui.Box().Key(sp.key+"-box").Style(
			s.Width(s.Fill), s.Padding(theme.Space10, theme.Space12), s.BorderWidth(1),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				radius := cur.RBtn
				if sp.section {
					radius = cur.RCard
				}
				return s.Of(
					s.Radius(radius), s.Background(cur.Input), s.BorderColor(cur.Line),
					s.Hover(s.BorderColor(cur.InkFaint.Alpha(0.55))),
					s.FocusWithin(s.BorderColor(cur.Accent.Alpha(0.55))),
					theme.HoverWithAttr(motion.FieldFocusSpec(), cur.Animating),
				)
			}),
		).Children(func() {
			ui.TextAreaBase(sp.value).
				Placeholder(sp.placeholder).
				MaxLength(sp.maxLen).
				Key(sp.key+"-in").
				Label(sp.label).
				Style(
					s.Width(s.Fill), s.MinHeight(sp.minHeight), s.MaxHeight(sp.maxHeight),
					s.FontSize(theme.FontControl), s.LineHeight(1.55),
					s.PlaceholderColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
				).
				ContextMenu(theme.EditContextMenu)
		})
	})
}

// buildPermission 渲染三档权限。全局是「请求批准」时选「帮我批准」会弹回原档，这一行的说明写着为什么。
func (f *configForm) buildPermission() {
	deps := f.p.deps
	id := f.botID
	ui.Column().Key("bots-cfg-perm-" + id).Style(s.Width(s.Fill)).Children(func() {
		ui.DynamicOn(func() bool { return deps.globalPermission() == permAsk }, func(strict bool) {
			var detail func() string
			if strict {
				detail = locales.BotsPermissionNoLooser
			}
			table.ReactiveSettingRowWithIcon(icons.ShieldCheck, locales.BotsFieldPermission, detail, func() {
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
				})
			})
		})
	})
}

// buildSaveError 在自动保存失败时于底部说明原因并给出「重试」；改动一直留在表单里，再改也会重试。
func (f *configForm) buildSaveError() {
	r := theme.Reader()
	id := f.botID
	ui.Show(func() bool { return f.saveErr.Get() != "" }, func() {
		ui.Row().Key("bots-cfg-error-"+id).Style(
			s.Width(s.Fill), s.Height(48), s.Padding(0, theme.Space20), s.Gap(theme.Space12),
			s.Align(s.Center), s.NoShrink(true), s.BorderWidth(1, 0, 0, 0),
			s.BorderColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })),
		).Children(func() {
			ui.Text(func() string { return locales.BotsSaveFailedDetail(f.saveErr.Get()) }).Style(
				s.FontSize(theme.FontSmall), s.Grow(1), s.MinWidth(0), s.SingleLine(true),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })),
			)
			action.Button(action.ButtonSpec{
				Key:      "bots-cfg-retry-" + id,
				Label:    locales.CommonRetry,
				Tone:     action.ToneOutline,
				Size:     action.SizeSM,
				Disabled: f.busy.Get,
				OnClick:  f.autoSave,
			})
		})
	})
}

// scheduleSave 重新计时，停手 autoSaveDelay 后保存。
func (f *configForm) scheduleSave() {
	if f.cancelSave != nil {
		f.cancelSave()
		f.cancelSave = nil
	}
	if f.ctx == nil {
		f.autoSave()
		return
	}
	f.cancelSave = f.ctx.After(autoSaveDelay, f.autoSave)
}

func (f *configForm) autoSave() {
	f.cancelSave = nil
	if f.disposed || f.busy.Peek() {
		return
	}
	f.save()
}

// flush 立刻保存还没来得及存的改动：切去对话、换到别的拍档或配置页卸载时调用。
func (f *configForm) flush() {
	if f.cancelSave != nil {
		f.cancelSave()
		f.cancelSave = nil
	}
	if _, changed := f.pending(); changed && !f.busy.Peek() {
		f.save()
	}
}

// fetch 拉取带指令全文的记录。
func (f *configForm) fetch() {
	if f.disposed {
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

// applyRecord 采纳插件返回的记录。字段只在三者都成立时才被覆盖：用户在请求途中没再改（仍等于 baseline）、
// 记录里的值确实变了、输入框按插件规则整理后和它不同。这样打字中的末尾空格、刚清空待重写的名字都不会被抹掉。
func (f *configForm) applyRecord(b botRecord, baseline formValues) {
	next, prev, have := valuesOf(b), f.saved.Peek(), normalized(f.peek())
	syncField := func(sig *ui.Signal[string], base, old, now, val string) {
		if sig.Peek() == base && val != old && now != val {
			sig.Set(val)
		}
	}
	syncField(f.name, baseline.Name, prev.Name, have.Name, next.Name)
	syncField(f.avatar, baseline.Avatar, prev.Avatar, have.Avatar, next.Avatar)
	syncField(f.desc, baseline.Description, prev.Description, have.Description, next.Description)
	syncField(f.instr, baseline.Instructions, prev.Instructions, have.Instructions, next.Instructions)
	if permValue(f.perm.Peek()) == baseline.Permission {
		f.perm.Set(permIndex(next.Permission))
		f.lastPerm = permIndex(next.Permission)
	}
	f.saved.Set(next)
	f.ready.Set(true)
}

// save 只把和已保存版本不同的字段发给插件；没有要存的（比如改回了原样）就只清掉失败提示。
func (f *configForm) save() {
	cur, changed := f.pending()
	if !changed {
		f.saveErr.Set("")
		return
	}
	saved := f.saved.Peek()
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
	sent := f.peek()
	callRPC(f.p.view, rpcUpdate, patch, func(raw json.RawMessage, err error) {
		var res botResult
		if err == nil {
			err = decodeResult(raw, &res)
		}
		f.busy.Set(false)
		if err != nil {
			f.saveErr.Set(err.Error())
			return
		}
		f.p.ws.applyRecord(res.Bot)
		f.saveErr.Set("")
		f.applyRecord(res.Bot, sent)
		// 保存途中又改了：接着存；已经离开配置页就立刻存。
		if normalized(f.peek()) == normalized(sent) {
			return
		}
		if f.disposed {
			f.save()
		} else {
			f.scheduleSave()
		}
	})
}
