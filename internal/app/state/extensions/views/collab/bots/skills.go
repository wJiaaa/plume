// skills.go 渲染配置页的「技能」区：智能体提出的技能草稿逐份确认或丢弃，它自己的技能用两列开关启停。
// 全局技能所有会话共用，这里只说明去哪儿管理，不重复列出。
package bots

import (
	"encoding/json"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const skillPreviewMaxHeight = 280

type skillsSection struct {
	p     *pageCtrl
	botID string

	skills       *ui.Signal[[]skillItem]
	drafts       *ui.Signal[[]skillDraft]
	loaded, busy *ui.Signal[bool]
	errText      *ui.Signal[string]
	// expanded 是展开了内容预览的草稿名。
	expanded *ui.Signal[string]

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
	}
}

// call 调用技能 RPC，结果回来时整体替换列表，并把待确认数同步给顶栏「配置」标签。
func (k *skillsSection) call(method string, args skillArgs) {
	if k.disposed {
		return
	}
	k.seq++
	seq := k.seq
	if method != rpcSkills {
		k.busy.Set(true)
	}
	args.ID = k.botID
	callRPC(k.p.ws.rpcView(), method, args, func(raw json.RawMessage, err error) {
		if k.disposed || seq != k.seq {
			return
		}
		k.busy.Set(false)
		var res skillsResult
		if err == nil {
			err = decodeResult(raw, &res)
		}
		if err != nil {
			k.errText.Set(locales.BotsSkillsFailed(err.Error()))
			return
		}
		k.errText.Set("")
		k.loaded.Set(true)
		k.skills.Set(res.Skills)
		k.drafts.Set(res.Drafts)
		k.p.ws.setPendingSkills(k.botID, len(res.Drafts))
	})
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
		load := func() { k.call(rpcSkills, skillArgs{}) }
		if c != nil {
			c.Post(load)
		} else {
			load()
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
			s.Width(s.Fill), s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(theme.Space8),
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
		ui.Show(func() bool { return k.errText.Get() != "" }, func() {
			ui.Text(k.errText).Style(
				s.FontSize(theme.FontCaption),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })),
			)
		})
	})
}

// buildSkill 渲染网格里的一个技能：名字、两行描述和开关；开关先在本地翻转，结果以插件返回为准。
func (k *skillsSection) buildSkill(r ui.Reader[theme.Palette], name string) {
	key := "bots-skill-" + k.botID + "-" + name
	desc := func() string {
		for _, it := range k.skills.Get() {
			if it.Name == name {
				return it.Description
			}
		}
		return ""
	}
	checked := ui.NewSignal(false)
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
		form.Switch(key+"-switch", locales.BotsSkillToggle(name), checked, func(on bool) {
			k.call(rpcSkillSet, skillArgs{Name: name, Enabled: on})
		})
	})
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
			ui.Icon(icons.Sparkles).Style(
				s.Width(14), s.Height(14), s.NoShrink(true),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })),
			)
			ui.Text(d.Name).Style(
				s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.Grow(1), s.MinWidth(0), s.SingleLine(true),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
			)
			action.Button(action.ButtonSpec{
				Key: key + "-reject", Label: locales.BotsSkillReject, Tone: action.ToneGhost, Size: action.SizeSM,
				Disabled: k.busy.Get,
				OnClick:  func() { k.call(rpcSkillDraft, skillArgs{Name: d.Name, Accept: false}) },
			})
			action.Button(action.ButtonSpec{
				Key: key + "-accept", Label: locales.BotsSkillAccept, Tone: action.TonePrimary, Size: action.SizeSM,
				Disabled: k.busy.Get,
				OnClick:  func() { k.call(rpcSkillDraft, skillArgs{Name: d.Name, Accept: true}) },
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
		ui.Show(open, func() {
			ui.Box().Key(key+"-preview").Style(
				s.Width(s.Fill), s.BorderWidth(1),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					return s.Of(s.Radius(cur.RBtn), s.Background(cur.Input), s.BorderColor(cur.LineSoft))
				}),
			).Children(func() {
				layout.NativeScroll(key+"-scroll", ui.NewScrollState(), layout.NativeScrollOptions{
					MaxHeight: skillPreviewMaxHeight, FitContent: true, GuardNested: true, ShowBarOnHover: true,
				}, func() {
					ui.Box().Style(s.Width(s.Fill), s.Padding(theme.Space10, theme.Space12)).Children(func() {
						buildMarkdown(r, key+"-md", d.Content, theme.FontLabel)
					})
				})
			})
		})
	})
}
