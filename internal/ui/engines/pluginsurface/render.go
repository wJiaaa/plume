// 声明式插件 UI 表面（card / panel / form / settings）的原生 MyGo 停靠区渲染投影。
// 全面复用 internal/ui/{atoms/action,atoms/display,molecules/form} 原子组件，保证插件界面与宿主应用视觉与主题过渡完全一致。
package pluginsurface

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/ui/atoms/action"

	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

// BuildDock 仅在存在合法合批快照时使用原生组件投影 card/panel/form/settings，
// 空快照时零节点输出，绝不影响原有主界面、欢迎页与右侧面板布局。
func (st *State) BuildDock(c *ui.Context, p Palette) {
	if st == nil || len(st.surfaces) == 0 {
		return
	}
	ui.Column(c.Key("plugin-surfaces-dock")).Width(308).Shrink(0).FillHeight().
		Background(p.Sidebar).BorderWidth(0, 0, 0, 1).BorderColor(p.Line).Children(func() {
		layout.NativeScroll(c, p, "plugin-surfaces-scroll", &st.scroll, layout.NativeScrollOptions{
			TopInset:    4,
			BottomInset: 4,
		}, func() {
			ui.Column(c).Padding(theme.Space12, theme.Space12, theme.Space16, theme.Space12).Gap(theme.Space10).Children(func() {
				for _, s := range st.surfaces {
					st.buildSingleSurface(c, p, s)
				}
			})
		})
	})
}

func (st *State) buildSingleSurface(c *ui.Context, p Palette, s Surface) {
	doc := s.Document
	// 控件键纳入实例代际与文档修订，确保后台换代/换修订后旧按下按钮不会复用新控件身份触发新修订动作。
	keyPrefix := fmt.Sprintf("psurf-%s-%s-%s-r%d", s.Owner, s.Generation, doc.ID, s.Revision)
	ownerLabel := strings.TrimSpace(s.OwnerName)
	if ownerLabel == "" {
		ownerLabel = s.Owner
	}

	variant := display.CardSurface
	if doc.Kind == uischema.KindPanel || doc.Kind == uischema.KindSettings {
		variant = display.CardElevated
	}

	display.Card(c, p, display.CardSpec{
		Key:     keyPrefix,
		Variant: variant,
		PadY:    theme.Space12,
		PadX:    theme.Space12,
		Gap:     theme.Space8,
	}, func() {
		// 宿主统一标注来源插件名与表面类型，防止插件冒充宿主系统提示。
		ui.Row(c.Key(keyPrefix + "-meta")).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			ui.Text(c, "插件 · "+ownerLabel).FontSize(11).FontWeight(theme.WeightMedium).TextColor(p.InkMuted).SingleLine().Grow(1).MinWidth(0)
			ui.Text(c, string(doc.Kind)).FontSize(theme.FontMicro).TextColor(p.InkFaint).SingleLine()
		})
		ui.Text(c, doc.Title).FontSize(theme.FontTitle).FontWeight(theme.WeightSemibold).TextColor(p.Ink)

		switch doc.Kind {
		case uischema.KindCard, uischema.KindPanel:
			st.buildBlocks(c, p, keyPrefix, doc.Body)
		case uischema.KindForm, uischema.KindSettings:
			st.buildFields(c, p, keyPrefix, s)
		}

		if draft := st.drafts[draftKey(s.Owner, doc.ID)]; draft != nil && draft.validationError != "" {
			ui.Text(c, draft.validationError).FontSize(theme.FontCaption).TextColor(p.Danger)
		}

		if len(doc.Actions) > 0 {
			ui.Row(c.Key(keyPrefix + "-actions")).FillWidth().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
				for _, act := range doc.Actions {
					tone := action.ToneSecondary
					if act.EffectiveStyle() == uischema.StylePrimary {
						tone = action.ToneAccent
					}
					owner, gen, docID, displayedRev, actID := s.Owner, s.Generation, doc.ID, s.Revision, act.ID
					action.Button(c, p, action.ButtonSpec{
						Key:   keyPrefix + "-act-" + act.ID,
						Label: act.Label,
						Tone:  tone,
						Size:  action.SizeMD,
						OnClick: func() {
							_ = st.SubmitActionForRevision(owner, gen, docID, displayedRev, actID)
						},
					})
				}
			})
		}
	})
}

func (st *State) buildBlocks(c *ui.Context, p Palette, keyPrefix string, blocks []uischema.Block) {
	ui.Column(c.Key(keyPrefix + "-body")).FillWidth().Gap(theme.Space6).Children(func() {
		for i, blk := range blocks {
			bKey := fmt.Sprintf("%s-blk-%d", keyPrefix, i)
			switch blk.Kind {
			case uischema.BlockText:
				// 文本严格原样按纯文本渲染，禁止 HTML/Markdown/脚本执行。
				ui.Text(c, blk.Text).FontSize(theme.FontControl).LineHeight(1.45).TextColor(p.Ink)
			case uischema.BlockBadge:
				display.Badge(c, p, display.BadgeSpec{
					Key:  bKey,
					Text: blk.Text,
					Tone: mapBadgeTone(blk.EffectiveTone()),
					Dot:  true,
				})
			}
		}
	})
}

func (st *State) buildFields(c *ui.Context, p Palette, keyPrefix string, s Surface) {
	draft := st.drafts[draftKey(s.Owner, s.Document.ID)]
	if draft == nil {
		return
	}
	ui.Column(c.Key(keyPrefix + "-fields")).FillWidth().Gap(theme.Space8).Children(func() {
		for _, fld := range s.Document.Fields {
			fKey := keyPrefix + "-fld-" + fld.ID
			switch fld.Kind {
			case uischema.FieldText:
				ptr := draft.textValues[fld.ID]
				if ptr == nil {
					initVal, _ := fld.StringValue()
					ptr = &initVal
					draft.textValues[fld.ID] = ptr
				}
				form.Field(c, p, form.FieldSpec{
					Key:      fKey,
					Label:    fld.Label,
					Required: fld.Required,
				}, func() {
					form.TextField(c, p, form.TextFieldSpec{
						BoxKey:   fKey + "-box",
						InputKey: fKey + "-input",
						Value:    ptr,
						Label:    fld.Label,
						Height:   theme.HeightDefault,
					})
				})

			case uischema.FieldToggle:
				val := draft.boolValues[fld.ID]
				fieldID := fld.ID
				row := p.Hover(ui.ButtonBase(c.Key(fKey)).FillWidth().Height(theme.HeightDefault).Padding(0, theme.Space8).Radius(p.RBtn).
					Cursor(ui.CursorPointer).Label(fld.Label))
				bg := ui.Transparent
				if row.Hovered() {
					bg = p.CardHover
				}
				row.Background(bg).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
						ui.Text(c, fld.Label).FontSize(theme.FontControl).TextColor(p.Ink).Grow(1).MinWidth(0)
						stateLabel := "关"
						tone := display.BadgeNeutral
						if val {
							stateLabel = "开"
							tone = display.BadgeInfo
						}
						display.Badge(c, p, display.BadgeSpec{Text: stateLabel, Tone: tone})
					})
				})
				row.OnClick(func() {
					draft.boolValues[fieldID] = !draft.boolValues[fieldID]
				})

			case uischema.FieldSelect:
				cur := draft.selectValues[fld.ID]
				fieldID := fld.ID
				form.Field(c, p, form.FieldSpec{
					Key:   fKey,
					Label: fld.Label,
				}, func() {
					ui.Row(c.Key(fKey + "-opts")).FillWidth().Wrap().Gap(theme.Space6).Children(func() {
						for _, opt := range fld.Options {
							optID := opt.ID
							action.Chip(c, p, action.ChipSpec{
								Key:      fKey + "-opt-" + opt.ID,
								Label:    opt.Label,
								Selected: cur == opt.ID,
								Accent:   true,
								OnClick: func() {
									draft.selectValues[fieldID] = optID
								},
							})
						}
					})
				})
			}
		}
	})
}

func mapBadgeTone(tone uischema.Tone) display.BadgeTone {
	switch tone {
	case uischema.ToneInfo:
		return display.BadgeInfo
	case uischema.ToneSuccess:
		return display.BadgeSuccess
	case uischema.ToneWarning:
		return display.BadgeWarning
	default:
		return display.BadgeNeutral
	}
}
