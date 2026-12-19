// skills.go 渲染拍档自己的技能：配置页里确认或丢弃它提出的草稿、启停、手写添加、修改与删除；
// 私聊输入框上方的草稿卡片让用户不离开对话就能处理最新的一份。全局技能所有会话共用，这里只说明去哪儿管理。
package bots

import (
	"encoding/json"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

const (
	skillPreviewMaxHeight = 280
	// skillCardMinWidth 让技能网格在配置页最宽时排两列，窄到放不下两列时自动变一列。
	skillCardMinWidth = 240
	// chatColumnMaxWidth 与宿主对话列的默认最大宽度一致，草稿卡片和输入框对齐。
	chatColumnMaxWidth = 760
	// skillNew 是「添加技能」弹窗打开时 editing 的取值，其余非空值是正在修改的技能名。
	skillNew = "\x00new"
)

// callSkills 调用拍档 botID 的技能 RPC；成功时顺带更新列表里的待确认草稿数。
func (ws *botsWorkspace) callSkills(botID, method string, args skillArgs, done func(skillsResult, error)) {
	args.ID = botID
	callRPC(ws.rpcView(), method, args, func(raw json.RawMessage, err error) {
		var res skillsResult
		if err == nil {
			err = decodeResult(raw, &res)
		}
		if err == nil {
			ws.setPendingSkills(botID, len(res.Drafts))
		}
		done(res, err)
	})
}

type skillsSection struct {
	p     *pageCtrl
	botID string

	skills       *ui.Signal[[]skillItem]
	drafts       *ui.Signal[[]skillDraft]
	loaded, busy *ui.Signal[bool]
	errText      *ui.Signal[string]
	// expanded 是展开了内容预览的草稿名。
	expanded *ui.Signal[string]
	// editing 是正在添加（skillNew）或修改的技能，removing 是等确认删除的技能名；空表示没有弹窗。
	editing, removing *ui.Signal[string]

	seq      uint64
	disposed bool
}

func newSkillsSection(p *pageCtrl, botID string) *skillsSection {
	return &skillsSection{
		p:        p,
		botID:    botID,
		skills:   ui.NewSignalFunc[[]skillItem](nil, slices.Equal),
		drafts:   ui.NewSignalFunc[[]skillDraft](nil, slices.Equal),
		loaded:   ui.NewSignal(false),
		busy:     ui.NewSignal(false),
		errText:  ui.NewSignal(""),
		expanded: ui.NewSignal(""),
		editing:  ui.NewSignal(""),
		removing: ui.NewSignal(""),
	}
}

// call 调用技能 RPC，最新一次的结果整体替换列表。done 非空时由调用方处理出错（比如弹窗里就地提示），
// 否则错误显示在技能区下方。
func (k *skillsSection) call(method string, args skillArgs, done func(error)) {
	if k.disposed {
		return
	}
	k.seq++
	seq := k.seq
	if method != rpcSkills {
		k.busy.Set(true)
	}
	k.p.ws.callSkills(k.botID, method, args, func(res skillsResult, err error) {
		if k.disposed {
			return
		}
		if seq == k.seq {
			k.busy.Set(false)
			switch {
			case err == nil:
				k.errText.Set("")
				k.loaded.Set(true)
				k.skills.Set(res.Skills)
				k.drafts.Set(res.Drafts)
			case done == nil:
				k.errText.Set(locales.BotsSkillsFailed(err.Error()))
			}
		}
		if done != nil {
			done(err)
		}
	})
}

// skill 返回名为 name 的技能，没有时返回零值。
func (k *skillsSection) skill(name string) skillItem {
	for _, it := range k.skills.Get() {
		if it.Name == name {
			return it
		}
	}
	return skillItem{}
}

func (k *skillsSection) enabledOf(name string) bool {
	for _, it := range k.skills.Get() {
		if it.Name == name {
			return it.Enabled
		}
	}
	return false
}

func (k *skillsSection) build() {
	r := theme.Reader()
	ws := k.p.ws
	c := ui.Current()
	ui.OnCleanup(func() { k.disposed = true })
	// 配置页显示时读取；显示期间列表有变化（例如它刚提了一份草稿）就重新读取。
	ui.Watch(func() uint64 {
		if ws.tab.Get() != tabConfig {
			return 0
		}
		return ws.listRev.Get() + 1
	}, func(v, prev uint64) {
		if v == 0 || v == prev {
			return
		}
		load := func() { k.call(rpcSkills, skillArgs{}, nil) }
		if c != nil {
			c.Post(load)
		} else {
			load()
		}
	})
	ui.DynamicOn(k.editing.Get, func(target string) {
		if target != "" {
			k.buildEditor(target)
		}
	})
	ui.DynamicOn(k.removing.Get, func(name string) {
		if name != "" {
			k.buildRemoveConfirm(name)
		}
	})
	ui.Column().Key("bots-skills-"+k.botID).Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
		sectionHeader(r, locales.BotsSkillsTitle, func() string { return "" })
		sectionNote(r, locales.BotsSkillsHint, false)
		ui.Show(func() bool { return len(k.drafts.Get()) > 0 }, func() {
			ui.Text(func() string { return locales.BotsSkillsPending(len(k.drafts.Get())) }).Style(
				s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.Padding(theme.Space4, 0, 0, 0),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })),
			)
			ui.For(k.drafts, func(d skillDraft) string { return d.Name + "\x00" + d.Description + "\x00" + d.Content },
				func(d skillDraft) { k.buildDraft(r, d) })
		})
		ui.Show(func() bool { return k.loaded.Get() && len(k.skills.Get()) == 0 }, func() {
			ui.Text(locales.BotsSkillsEmpty).Style(
				s.FontSize(theme.FontControl), s.LineHeight(1.5),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
			)
		})
		ui.Box().Key("bots-skills-grid-"+k.botID).Style(
			s.Width(s.Fill), s.Columns(s.RepeatAutoFill(s.Fr(1).Min(skillCardMinWidth))), s.Gap(theme.Space8),
		).Children(func() {
			ui.For(func() []string {
				items := k.skills.Get()
				names := make([]string, len(items))
				for i, it := range items {
					names[i] = it.Name
				}
				return names
			}, func(name string) string { return name }, func(name string) { k.buildSkill(r, name) })
		})
		action.Button(action.ButtonSpec{
			Key:      "bots-skill-addbtn-" + k.botID,
			Label:    locales.BotsSkillAdd,
			Icon:     icons.Plus,
			Tone:     action.ToneOutline,
			Size:     action.SizeSM,
			Disabled: func() bool { return !k.loaded.Get() || k.busy.Get() },
			OnClick:  func() { k.editing.Set(skillNew) },
		})
		ui.Show(func() bool { return k.errText.Get() != "" }, func() {
			ui.Text(k.errText).Style(
				s.FontSize(theme.FontCaption),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })),
			)
		})
	})
}

// buildSkill 渲染网格里的一个技能：名字、两行描述和开关，悬停时出现「修改」「删除」；
// 开关先在本地翻转，结果以插件返回为准。
func (k *skillsSection) buildSkill(r ui.Reader[theme.Palette], name string) {
	key := "bots-skill-" + k.botID + "-" + name
	desc := func() string { return k.skill(name).Description }
	checked := ui.NewSignal(false)
	hovered := ui.NewSignal(false)
	ui.Watch(func() bool { return k.enabledOf(name) }, func(v, _ bool) { checked.Set(v) })
	ui.Row().Key(key).Style(
		s.Width(s.Fill), s.MinWidth(0), s.Padding(theme.Space10, theme.Space12), s.Gap(theme.Space10), s.Align(s.Start),
		s.BorderWidth(1),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RBtn), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
		}),
	).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(name).Style(
				s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.SingleLine(true),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
			)
			ui.Text(desc).Style(
				s.FontSize(theme.FontLabel), s.LineHeight(1.45), s.MaxLines(2),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
			)
		})
		ui.Row().Key(key+"-acts").Style(
			s.Gap(2), s.Align(s.Center), s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				if hovered.Get() {
					return s.Opacity(1)
				}
				return s.Of(s.Opacity(0), s.FocusWithin(s.Opacity(1)))
			}),
		).Children(func() {
			action.IconButton(action.IconSpec{
				Key: key + "-edit", Icon: icons.Pencil, Label: locales.BotsSkillEdit, Size: 24, IconSize: 13,
				Disabled: k.busy.Get,
				OnClick:  func() { k.editing.Set(name) },
			})
			action.IconButton(action.IconSpec{
				Key: key + "-del", Icon: icons.Trash2, Label: locales.CommonDelete, Size: 24, IconSize: 13,
				Tone:     action.IconToneDangerHover,
				Disabled: k.busy.Get,
				OnClick:  func() { k.removing.Set(name) },
			})
		})
		form.Switch(key+"-switch", locales.BotsSkillToggle(name), checked, func(on bool) {
			k.call(rpcSkillSet, skillArgs{Name: name, Enabled: on}, nil)
		})
	}).OnHover(hovered.Set)
}

// buildDraft 渲染一份草稿：名字、描述、是否替换同名技能、可展开的内容预览，以及丢弃 / 启用。
func (k *skillsSection) buildDraft(r ui.Reader[theme.Palette], d skillDraft) {
	key := "bots-draft-" + k.botID + "-" + d.Name
	ui.Column().Key(key).Style(
		s.Width(s.Fill), s.Padding(theme.Space10, theme.Space12), s.Gap(theme.Space6), s.BorderWidth(1),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RBtn), s.Background(cur.Card), s.BorderColor(cur.Accent.Alpha(0.45)))
		}),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
			ui.Text(d.Name).Style(
				s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.Grow(1), s.MinWidth(0), s.SingleLine(true),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
			)
			action.Button(action.ButtonSpec{
				Key: key + "-reject", Label: locales.BotsSkillReject, Tone: action.ToneGhost, Size: action.SizeSM,
				Disabled: k.busy.Get,
				OnClick:  func() { k.call(rpcSkillDraft, skillArgs{Name: d.Name, Accept: false}, nil) },
			})
			action.Button(action.ButtonSpec{
				Key: key + "-accept", Label: locales.BotsSkillAccept, Tone: action.TonePrimary, Size: action.SizeSM,
				Disabled: k.busy.Get,
				OnClick:  func() { k.call(rpcSkillDraft, skillArgs{Name: d.Name, Accept: true}, nil) },
			})
		})
		ui.Text(d.Description).Style(
			s.FontSize(theme.FontLabel), s.LineHeight(1.5),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
		)
		if d.Replaces {
			sectionNote(r, locales.BotsSkillReplaces, true)
		}
		open := func() bool { return k.expanded.Get() == d.Name }
		ui.Row().Style(s.Width(s.Fill)).Children(func() {
			action.Button(action.ButtonSpec{
				Key: key + "-toggle", Tone: action.ToneGhost, Size: action.SizeXS,
				Label: func() string {
					if open() {
						return locales.BotsSkillHideContent()
					}
					return locales.BotsSkillShowContent()
				},
				HasExpanded: true,
				Expanded:    open,
				OnClick: func() {
					if k.expanded.Peek() == d.Name {
						k.expanded.Set("")
					} else {
						k.expanded.Set(d.Name)
					}
				},
			})
		})
		ui.Show(open, func() { buildSkillPreview(r, key, d.Content, skillPreviewMaxHeight) })
	})
}

// buildSkillPreview 渲染技能内容的预览框：超过 maxHeight 时在框内滚动。
func buildSkillPreview(r ui.Reader[theme.Palette], key, content string, maxHeight float32) {
	ui.Box().Key(key+"-preview").Style(
		s.Width(s.Fill), s.BorderWidth(1), theme.MotionAttr(motion.CollapseSpec()),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RBtn), s.Background(cur.Input), s.BorderColor(cur.LineSoft))
		}),
	).Children(func() {
		layout.NativeScroll(key+"-scroll", ui.NewScrollState(), layout.NativeScrollOptions{
			MaxHeight: maxHeight, FitContent: true, GuardNested: true, ShowBarOnHover: true,
		}, func() {
			ui.Box().Style(s.Width(s.Fill), s.Padding(theme.Space10, theme.Space12)).Children(func() {
				buildMarkdown(r, key+"-md", content, theme.FontLabel)
			})
		})
	})
}

// buildDraftCard 在私聊输入框上方提示拍档刚提出的技能草稿：只放最新的一份，可看内容、启用或丢弃，
// 其余的在配置页。有待确认的草稿时才读取，列表一变（它又提了一份、或在别处处理过）就重读。
func (p *pageCtrl) buildDraftCard(id string) {
	ws := p.ws
	k := newSkillsSection(p, id)
	c := ui.Current()
	ui.OnCleanup(func() { k.disposed = true })
	ui.Watch(func() uint64 {
		if ws.readRecord(id).PendingSkills == 0 {
			return 0
		}
		return ws.listRev.Get()
	}, func(v, prev uint64) {
		if v == 0 {
			k.drafts.Set(nil)
			return
		}
		if v == prev {
			return
		}
		load := func() { k.call(rpcSkills, skillArgs{}, nil) }
		if c != nil {
			c.Post(load)
		} else {
			load()
		}
	})
	ui.Show(func() bool { return len(k.drafts.Get()) > 0 }, k.buildCard)
}

func (k *skillsSection) buildCard() {
	r := theme.Reader()
	ws := k.p.ws
	key := "bots-draftcard-" + k.botID
	first := func() skillDraft {
		if ds := k.drafts.Get(); len(ds) > 0 {
			return ds[0]
		}
		return skillDraft{}
	}
	open := func() bool { return k.expanded.Get() != "" && k.expanded.Get() == first().Name }
	ui.Row().Key(key+"-dock").Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(0, 16, theme.Space8, 16)).Children(func() {
		ui.Column().Key(key).Style(
			s.Grow(1), s.MinWidth(0), s.MaxWidth(chatColumnMaxWidth), s.Padding(theme.Space10, theme.Space12),
			s.Gap(theme.Space6), s.BorderWidth(1), theme.MotionAttr(motion.CollapseSpec()),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RCard), s.Background(cur.Card), s.BorderColor(cur.Accent.Alpha(0.45)))
			}),
		).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
				ui.Icon(icons.Sparkles).Style(
					s.Width(14), s.Height(14), s.NoShrink(true),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })),
				)
				ui.Text(func() string { return locales.BotsSkillDraftCard(ws.botName(k.botID), first().Name) }).Style(
					s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.Grow(1), s.MinWidth(0), s.SingleLine(true),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
				)
				action.Button(action.ButtonSpec{
					Key: key + "-reject", Label: locales.BotsSkillReject, Tone: action.ToneGhost, Size: action.SizeSM,
					Disabled: k.busy.Get,
					OnClick:  func() { k.call(rpcSkillDraft, skillArgs{Name: first().Name, Accept: false}, nil) },
				})
				action.Button(action.ButtonSpec{
					Key: key + "-accept", Label: locales.BotsSkillAccept, Tone: action.TonePrimary, Size: action.SizeSM,
					Disabled: k.busy.Get,
					OnClick:  func() { k.call(rpcSkillDraft, skillArgs{Name: first().Name, Accept: true}, nil) },
				})
			})
			ui.Text(func() string { return first().Description }).Style(
				s.FontSize(theme.FontLabel), s.LineHeight(1.5), s.MaxLines(2),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
			)
			ui.Show(func() bool { return first().Replaces }, func() { sectionNote(r, locales.BotsSkillReplaces, true) })
			ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
				action.Button(action.ButtonSpec{
					Key: key + "-toggle", Tone: action.ToneGhost, Size: action.SizeXS,
					Label: func() string {
						if open() {
							return locales.BotsSkillHideContent()
						}
						return locales.BotsSkillShowContent()
					},
					HasExpanded: true,
					Expanded:    open,
					OnClick: func() {
						if ui.Untrack(open) {
							k.expanded.Set("")
						} else {
							k.expanded.Set(ui.Untrack(first).Name)
						}
					},
				})
				ui.Box().Style(s.Grow(1))
				ui.Show(func() bool { return len(k.drafts.Get()) > 1 }, func() {
					action.Button(action.ButtonSpec{
						Key: key + "-more", Tone: action.ToneGhost, Size: action.SizeXS,
						Label:   func() string { return locales.BotsSkillDraftMore(len(k.drafts.Get()) - 1) },
						OnClick: func() { ws.tab.Set(tabConfig) },
					})
				})
			})
			ui.DynamicOn(func() string {
				if open() {
					return first().Content
				}
				return ""
			}, func(content string) {
				if content != "" {
					buildSkillPreview(r, key, content, skillPreviewMaxHeight)
				}
			})
			ui.Show(func() bool { return k.errText.Get() != "" }, func() {
				ui.Text(k.errText).Style(
					s.FontSize(theme.FontCaption),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })),
				)
			})
		})
	})
}

// 技能预览框里的 Markdown 仍用插件自己的小号主题（群聊正文已改走宿主的主对话 Markdown）。
func markdownOptions(r ui.Reader[theme.Palette], size float32) *markdown.Options {
	return &markdown.Options{
		HardBreaks: true,
		Theme:      func() *markdown.Theme { return markdownTheme(r.Get(), size) },
		OnLink: func(url string) {
			if c := ui.Current(); c != nil {
				c.OpenURL(url)
			}
		},
	}
}

func buildMarkdown(r ui.Reader[theme.Palette], key, text string, size float32) {
	markdown.View(text, markdownOptions(r, size)).Key(key)
}

func markdownTheme(cur theme.Palette, size float32) *markdown.Theme {
	return &markdown.Theme{
		FontSize: size, LineHeight: 1.6, CodeFont: "monospace", CodeLineHeight: 1.45,
		Text: cur.Ink, Muted: cur.InkMuted, Link: cur.Accent, Strong: cur.Ink,
		StrongWeight: int(theme.WeightSemibold), Deleted: cur.InkMuted,
		Code: cur.InlineCodeFg, CodeBackground: cur.InlineCodeBg, CodeSize: 0.88,
		CodePaddingX: 5, CodeRadius: 5.5, InlineCodeMargin: 0.22,
		BlockSpacing: 0.7, ItemSpacing: 0.25, QuoteBar: cur.Line, QuoteText: cur.InkMuted, QuoteBarWidth: 2,
		Rule: cur.LineSoft, CodeBlockBackground: cur.CodeBg, CodeBlockBorder: cur.LineSoft,
		CodeBlockRadius: cur.RSM, CodeBlockPadding: 0.75, TableBorder: cur.LineSoft, TableHeader: cur.Elevated,
	}
}
