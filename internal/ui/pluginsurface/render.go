// 声明式插件 UI 表面（card / panel / form / settings）的原生 MyGo 停靠区渲染投影。
package pluginsurface

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/wJiaaa/plume/pkg/uischema"
)

// BuildDock 仅在存在合法合批快照时使用原生组件投影 card/panel/form/settings，
// 空快照时零节点输出，绝不影响原有主界面、欢迎页与右侧面板布局。
func (st *State) BuildDock(c *ui.Context, p Palette) {
	if st == nil || len(st.surfaces) == 0 {
		return
	}
	ui.Column(c.Key("plugin-surfaces-dock")).Width(308).Shrink(0).FillHeight().
		Background(p.Sidebar).BorderWidth(0, 0, 0, 1).BorderColor(p.Line).Children(func() {
		ui.Scroll(c.Key("plugin-surfaces-scroll")).Grow(1).MinHeight(0).TrackScroll(&st.scroll).Children(func() {
			ui.Column(c).Padding(12, 12, 16, 12).Gap(10).Children(func() {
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

	bg := p.Card
	if doc.Kind == uischema.KindPanel || doc.Kind == uischema.KindSettings {
		bg = p.Shell
	}

	ui.Column(c.Key(keyPrefix)).FillWidth().Padding(12, 12, 12, 12).Gap(8).
		Radius(p.RCard).Background(bg).Border(1, p.Line).Children(func() {
		// 宿主统一标注来源插件名与表面类型，防止插件冒充宿主系统提示。
		ui.Row(c.Key(keyPrefix + "-meta")).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "插件 · "+ownerLabel).FontSize(11).FontWeight(500).TextColor(p.InkMuted).SingleLine().Grow(1).MinWidth(0)
			ui.Text(c, string(doc.Kind)).FontSize(10.5).TextColor(p.InkFaint).SingleLine()
		})
		ui.Text(c, doc.Title).FontSize(14).FontWeight(600).TextColor(p.Ink)

		switch doc.Kind {
		case uischema.KindCard, uischema.KindPanel:
			st.buildBlocks(c, p, keyPrefix, doc.Body)
		case uischema.KindForm, uischema.KindSettings:
			st.buildFields(c, p, keyPrefix, s)
		}

		if draft := st.drafts[draftKey(s.Owner, doc.ID)]; draft != nil && draft.validationError != "" {
			ui.Text(c, draft.validationError).FontSize(12).TextColor(p.Danger)
		}

		if len(doc.Actions) > 0 {
			ui.Row(c.Key(keyPrefix + "-actions")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				for _, act := range doc.Actions {
					btnKey := keyPrefix + "-act-" + act.ID
					btn := p.Hover(ui.ButtonBase(c.Key(btnKey)).Height(28).Padding(0, 10).Radius(p.RBtn).Center().
						Cursor(ui.CursorPointer).Label(act.Label))
					if act.EffectiveStyle() == uischema.StylePrimary {
						btn.Background(p.Accent)
						btn.Children(func() {
							ui.Text(c, act.Label).FontSize(12.5).FontWeight(500).TextColor(ui.RGB(255, 255, 255)).SingleLine()
						})
					} else {
						bgBtn := p.CardHover
						if btn.Hovered() {
							bgBtn = p.Elevated
						}
						btn.Background(bgBtn).Border(1, p.Line)
						btn.Children(func() {
							ui.Text(c, act.Label).FontSize(12.5).TextColor(p.Ink).SingleLine()
						})
					}
					owner, gen, docID, displayedRev, actID := s.Owner, s.Generation, doc.ID, s.Revision, act.ID
					btn.OnClick(func() {
						_ = st.SubmitActionForRevision(owner, gen, docID, displayedRev, actID)
					})
				}
			})
		}
	})
}

func (st *State) buildBlocks(c *ui.Context, p Palette, keyPrefix string, blocks []uischema.Block) {
	ui.Column(c.Key(keyPrefix + "-body")).FillWidth().Gap(6).Children(func() {
		for i, blk := range blocks {
			bKey := fmt.Sprintf("%s-blk-%d", keyPrefix, i)
			switch blk.Kind {
			case uischema.BlockText:
				// 文本严格原样按纯文本渲染，禁止 HTML/Markdown/脚本执行。
				ui.Text(c, blk.Text).FontSize(13).LineHeight(1.45).TextColor(p.Ink)
			case uischema.BlockBadge:
				badgeBg, badgeFg := badgeToneColors(p, blk.EffectiveTone())
				ui.Row(c.Key(bKey)).Padding(2, 8, 2, 8).Radius(p.RSM).Background(badgeBg).Children(func() {
					ui.Text(c, blk.Text).FontSize(11.5).FontWeight(500).TextColor(badgeFg).SingleLine()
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
	ui.Column(c.Key(keyPrefix + "-fields")).FillWidth().Gap(8).Children(func() {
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
				ui.Column(c.Key(fKey)).FillWidth().Gap(4).Children(func() {
					label := fld.Label
					if fld.Required {
						label += " *"
					}
					ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(p.InkMuted)
					ui.Row(c.Key(fKey+"-box")).FillWidth().Height(30).Padding(0, 8).AlignItems(ui.Center).
						Radius(p.RBtn).Background(p.Input).Border(1, p.Line).Children(func() {
						ui.TextInputBase(c.Key(fKey+"-input"), ptr).
							Label(fld.Label).
							PlaceholderColor(p.InkFaint).
							FontSize(13).TextColor(p.Ink).
							Grow(1).MinWidth(0)
					})
				})

			case uischema.FieldToggle:
				val := draft.boolValues[fld.ID]
				fieldID := fld.ID
				row := p.Hover(ui.ButtonBase(c.Key(fKey)).FillWidth().Height(30).Padding(0, 8).Radius(p.RBtn).
					Cursor(ui.CursorPointer).Label(fld.Label))
				bg := ui.Transparent
				if row.Hovered() {
					bg = p.CardHover
				}
				row.Background(bg)
				row.Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Text(c, fld.Label).FontSize(13).TextColor(p.Ink).Grow(1).MinWidth(0)
						stateLabel := "关"
						pillBg := p.Elevated
						pillFg := p.InkMuted
						if val {
							stateLabel = "开"
							pillBg = p.AccentDim
							pillFg = p.Accent
						}
						ui.Row(c).Padding(2, 8, 2, 8).Radius(p.RSM).Background(pillBg).Children(func() {
							ui.Text(c, stateLabel).FontSize(11.5).FontWeight(500).TextColor(pillFg).SingleLine()
						})
					})
				})
				row.OnClick(func() {
					draft.boolValues[fieldID] = !draft.boolValues[fieldID]
				})

			case uischema.FieldSelect:
				cur := draft.selectValues[fld.ID]
				fieldID := fld.ID
				ui.Column(c.Key(fKey)).FillWidth().Gap(4).Children(func() {
					ui.Text(c, fld.Label).FontSize(12).FontWeight(500).TextColor(p.InkMuted)
					ui.Row(c.Key(fKey + "-opts")).FillWidth().Gap(6).Children(func() {
						for _, opt := range fld.Options {
							selected := cur == opt.ID
							optID := opt.ID
							ob := p.Hover(ui.ButtonBase(c.Key(fKey+"-opt-"+opt.ID)).Height(26).Padding(0, 8).Radius(p.RSM).Center().
								Cursor(ui.CursorPointer).Label(opt.Label))
							if selected {
								ob.Background(p.AccentDim).Border(1, p.Accent)
								ob.Children(func() {
									ui.Text(c, opt.Label).FontSize(12).FontWeight(500).TextColor(p.Accent).SingleLine()
								})
							} else {
								ob.Background(p.Input).Border(1, p.Line)
								ob.Children(func() {
									ui.Text(c, opt.Label).FontSize(12).TextColor(p.InkMuted).SingleLine()
								})
							}
							ob.OnClick(func() {
								draft.selectValues[fieldID] = optID
							})
						}
					})
				})
			}
		}
	})
}

func badgeToneColors(p Palette, tone uischema.Tone) (bg, fg ui.Color) {
	switch tone {
	case uischema.ToneInfo:
		return p.AccentDim, p.Accent
	case uischema.ToneSuccess:
		return p.Ok.Alpha(0.14), p.Ok
	case uischema.ToneWarning:
		return p.Warning.Alpha(0.16), p.Warning
	default:
		return p.Elevated, p.InkMuted
	}
}
