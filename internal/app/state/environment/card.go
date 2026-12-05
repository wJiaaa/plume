// card.go 负责汇总环境卡片分区快照并渲染浮于转录区右上角的实底环境卡片壳体、五段分区布局、可折叠分组与空态恢复入口。
package environment

import (
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	cardLaneInset       float32 = 12
	cardLaneMinWidth    float32 = 200
	cardLaneMaxWidth    float32 = 280
	cardLaneZIndex              = 25
	cardUnmountEpsilon  float32 = 0.001
	cardSettledEpsilon  float32 = 0.999
	groupCaretSize      float32 = 11
	groupRunningDotSize float32 = 6
	groupCaretAnimDur           = 150 * time.Millisecond
)

// BuildSections 汇总当前帧环境卡片的全部内建分区快照，作为 BuildToggle、BuildCard 与 BuildOverlays 共享的单一事实源。
func BuildSections(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host) []SectionSnapshot {
	sections := []SectionSnapshot{
		BuildOpenInSection(c, p, m, st, host),
		BuildGitBranchSection(c, p, m, st, host),
		BuildGitActionsSection(c, p, m, st, host),
		BuildReferencesSection(c, p, m, st, host),
	}
	if len(host.ApprovedPlans) > 0 {
		sections = append(sections, BuildPlansSection(c, p, m, st, host))
	}
	return sections
}

// BuildCard 渲染实底环境卡片：
// 宽屏并排态（ModeDocked 且展开）直接以流式子元素落位在右侧独立槽位中，不遮挡消息流；
// 窄屏悬浮态（ModeOverlay）与兼容悬浮态（ModeFloating）或宽屏退场过渡期以右上角浮层渲染（空处点击穿透），
// 两态统一施加随明暗平滑过渡的轻盈双层阴影，并在窄屏悬浮态下支持点击外部或按 Esc 自动收起。
func BuildCard(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host, stageWidth float32, sections []SectionSnapshot) {
	if st == nil {
		return
	}
	st.ResetForSession(host.SessionID, host.CWD)

	wantOpen := st.IsEffectiveOpen(host.Mode, host.Prefs)
	// 右侧并排栏在展开/稳态/滑出收起期间均由外壳的弹簧宽度 + 淡入遮罩驱动动效，
	// 此处不再叠第二层离屏缩放，确保滑出过程卡片内容完整不闪空。
	dockedFlow := st.DockedActive
	var progress float32
	var moving bool
	if dockedFlow {
		progress = 1
		st.OverlayVisible = false
	} else {
		reduced := host.Reduced || p.Reduced
		var remaining time.Duration
		progress, moving, remaining = st.Motion.SyncWithDuration(
			c.Now(),
			wantOpen,
			reduced,
			theme.CardEnterDuration,
			theme.CardExitDuration,
		)
		if !wantOpen && !moving && progress <= cardUnmountEpsilon {
			st.LastCardHeight = 0
			st.OverlayVisible = false
			return
		}
		if moving && remaining > 0 {
			c.After(remaining)
		}
		st.OverlayVisible = wantOpen
	}
	reduced := host.Reduced || p.Reduced

	headSections := VisibleSectionsByPlace(host.Prefs, sections, PlaceHead)
	vcsSections := VisibleSectionsByPlace(host.Prefs, sections, PlaceVCS)
	bgSections := VisibleSectionsByPlace(host.Prefs, sections, PlaceBackground)
	outSections := VisibleSectionsByPlace(host.Prefs, sections, PlaceOutput)
	bodySections := make([]SectionSnapshot, 0, len(bgSections)+len(outSections))
	bodySections = append(bodySections, bgSections...)
	bodySections = append(bodySections, outSections...)
	footSections := VisibleSectionsByPlace(host.Prefs, sections, PlaceFoot)
	hasAny := HasAnyVisibleContent(host.Prefs, sections)

	renderCard := func() {
		card := ui.Column(c.Key("env-card")).FillWidth().MaxHeightPercent(100).
			Radius(p.RCard).Border(1, p.LineFloat).Background(CardSurfaceColor(p)).Clip()
		if dockedFlow {
			card.Shrink(1).MinHeight(0)
		}
		p.ApplyPopoverShadow(card)
		cardHandle := ui.Local(card, "env-card-handle", func() ui.Handle { return ui.Handle{} })
		card.Bind(cardHandle)

		// 仅在悬浮开合动效期间挂载离屏缩放淡变效果，完全展开稳态与并排滑行态零离屏纹理开销。
		if !dockedFlow && (moving || progress < cardSettledEpsilon) {
			card.Effect(theme.DialogScaleFadeEffectAt(&st.Motion, 1, 0, ui.Point{X: 2, Y: 2}))
		}
		if !wantOpen || (dockedFlow && host.Mode != ModeDocked) {
			card.IgnoreInput(true)
		} else {
			if host.Mode == ModeOverlay {
				hasSubOverlay := st.HasOpenOverlay() || host.HasOpenSubMenu
				if !hasSubOverlay && !st.TogglePressedInside && (card.PressedOutside() || card.OverlayShortcut(0, ui.KeyEscape)) {
					st.OverlayOpen = false
					st.CloseMenus()
					if host.OnCloseSubMenus != nil {
						host.OnCloseSubMenus()
					}
				}
			}
			// 通过捕获阶段的 ObserveInput 监听右键按下，确保点击卡片内子按钮或空白内衬均稳定弹出显隐菜单。
			card.ObserveInput(func(ev ui.InputEvent) {
				if ev.Kind != ui.InputPointerDown || ev.Button != 1 || st.SectionsMenu {
					return
				}
				b := cardHandle.Bounds(c)
				st.CloseMenus()
				st.SectionsMenu = true
				st.UsePointAnchor = true
				st.SectionsPoint = ui.Point{X: b.X + ev.X, Y: b.Y + ev.Y}
			})
		}

		card.Children(func() {
			hasBefore := false
			if len(headSections) > 0 {
				buildCardBand(c, p, "env-card-head", headSections, false)
				hasBefore = true
			}
			if len(vcsSections) > 0 {
				buildCardBand(c, p, "env-card-vcs", vcsSections, hasBefore)
				hasBefore = true
			}
			if len(bodySections) > 0 {
				buildCardBody(c, p, st, host, bodySections, hasBefore, reduced)
				hasBefore = true
			}
			if !hasAny {
				buildEmptySectionsPrompt(c, p, m, st)
				hasBefore = true
			}
			if len(footSections) > 0 {
				buildCardBand(c, p, "env-card-foot", footSections, hasBefore)
			}
		})
		if wantOpen {
			if b := cardHandle.Bounds(c); b.H > 0 {
				st.LastCardHeight = b.H
			}
		} else {
			st.LastCardHeight = 0
		}
	}

	if dockedFlow {
		renderCard()
		return
	}

	laneW := cardLaneMaxWidth
	if stageWidth > 0 {
		laneW = min(cardLaneMaxWidth, max(cardLaneMinWidth, stageWidth-cardLaneInset*2))
	}
	lane := ui.Column(c.Key("env-card-lane")).Absolute().
		Top(cardLaneInset).Right(cardLaneInset).Bottom(cardLaneInset).
		Width(laneW).PassThrough().ZIndex(cardLaneZIndex)
	lane.Children(renderCard)
}

func buildCardBand(c *ui.Context, p theme.Palette, key string, sections []SectionSnapshot, withTopBorder bool) {
	band := ui.Column(c.Key(key)).FillWidth().Shrink(0).Padding(theme.Space6)
	if withTopBorder {
		band.BorderWidth(1, 0, 0, 0).BorderColor(p.LineFloat)
	}
	band.Children(func() {
		for _, sec := range sections {
			if sec.Render == nil {
				continue
			}
			ui.Column(c.Key("env-sec-" + string(sec.ID))).FillWidth().Children(func() {
				sec.Render(c, p)
			})
		}
	})
}

func buildCardBody(c *ui.Context, p theme.Palette, st *State, host Host, sections []SectionSnapshot, withTopBorder, reduced bool) {
	wrap := ui.Column(c.Key("env-card-body-wrap")).FillWidth().Shrink(1).MinHeight(0)
	if withTopBorder {
		wrap.BorderWidth(1, 0, 0, 0).BorderColor(p.LineFloat)
	}
	wrap.Children(func() {
		layout.NativeScroll(c, p, "env-card-body", &st.BodyScroll, layout.NativeScrollOptions{
			FitContent:  true,
			GuardNested: true,
			Reduced:     reduced,
			TopInset:    4,
			BottomInset: 4,
		}, func() {
			ui.Column(c.Key("env-card-body-inner")).FillWidth().Children(func() {
				for i, sec := range sections {
					buildGroup(c, p, host, sec, i > 0, reduced)
				}
			})
		})
	})
}

func buildGroup(c *ui.Context, p theme.Palette, host Host, sec SectionSnapshot, withTopBorder, reduced bool) {
	collapsed := host.Prefs.IsCollapsed(sec.ID)
	open := !collapsed

	group := ui.Column(c.Key("env-group-" + string(sec.ID))).FillWidth().Padding(theme.Space6)
	if withTopBorder {
		group.BorderWidth(1, 0, 0, 0).BorderColor(p.LineFloat)
	}
	group.Children(func() {
		ui.Box(c.Key("env-group-head-"+string(sec.ID))).FillWidth().Padding(0, theme.Space4).Children(func() {
			btn := ui.ButtonBase(c.Key("env-group-toggle-"+string(sec.ID))).FillWidth().
				Padding(theme.Space4, theme.Space6).Radius(p.RSM).
				Cursor(ui.CursorPointer).Label(sec.Label).Expanded(open)
			hot := btn.Hovered() || btn.Focused()
			fg := p.InkFaint
			caretTarget := p.InkFaint
			if hot {
				fg = p.Ink
				caretTarget = p.InkMuted
			}
			caretCol := p.AnimateColor(btn, "env-group-caret-col", caretTarget, ui.Animation{
				Duration:  groupCaretAnimDur,
				Ease:      theme.EasePlumeOut,
				NonMotion: true,
			})
			secID := sec.ID
			btn.OnClick(func() {
				if host.OnSavePrefs != nil {
					host.OnSavePrefs(host.Prefs.ToggleCollapsed(secID))
				}
			})
			btn.Children(func() {
				ui.Row(c).FillWidth().Gap(theme.Space6).AlignItems(ui.Center).Children(func() {
					p.Hover(ui.Text(c, sec.Label).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).
						TextColor(fg).SingleLine())
					if (sec.ShowCount || collapsed) && sec.ItemCount > 0 {
						p.Hover(ui.Text(c, strconv.Itoa(sec.ItemCount)).FontSize(theme.FontCaption).
							FontWeight(theme.WeightMedium).FontFeatures("tnum").
							TextColor(fg).SingleLine())
					}
					if collapsed && sec.Running {
						ui.Box(c.Key("env-group-running-"+string(sec.ID))).
							Size(groupRunningDotSize, groupRunningDotSize).
							Radius(groupRunningDotSize / 2).Background(p.Ok).Shrink(0).IgnoreInput(true)
					}
					caretDeg := float32(0)
					if open {
						caretDeg = 90
					}
					caretFade := float32(1)
					if hot || collapsed {
						caretFade = 0
					}
					caret := ui.Icon(c.Key("env-group-caret-"+string(sec.ID)), icons.Chevron).
						Size(groupCaretSize, groupCaretSize).TextColor(caretCol).Shrink(0)
					theme.AnimatePoseOrInstant(
						caret,
						ui.Pose{Rotate: caretDeg, Fade: caretFade},
						ui.Animation{Duration: groupCaretAnimDur, Ease: theme.EasePlumeOut},
						reduced,
					)
				})
			})
		})
		if sec.Render != nil {
			display.Collapse(c, "env-sec-collapse-"+string(sec.ID), open, reduced, func() {
				ui.Column(c.Key("env-sec-"+string(sec.ID))).FillWidth().Padding(0, 0, theme.Space2, 0).Children(func() {
					sec.Render(c, p)
				})
			})
		}
	})
}

func buildEmptySectionsPrompt(c *ui.Context, p theme.Palette, m locales.Messages, st *State) {
	ui.Column(c.Key("env-card-empty")).FillWidth().Shrink(0).Padding(theme.Space6).Children(func() {
		label := m.EnvChooseSections()
		btn := ui.ButtonBase(c.Key("env-card-choose-sections")).FillWidth().MinHeight(theme.HeightForm).
			Padding(0, theme.Space10).Radius(p.RBtn).Cursor(ui.CursorPointer).
			Label(label).Bind(&st.SectionsAnchor)
		bg := ui.Transparent
		fg := p.InkFaint
		switch {
		case btn.Pressed():
			bg = p.Elevated
			fg = p.InkMuted
		case btn.Hovered():
			bg = p.CardHover
			fg = p.InkMuted
		}
		p.Hover(btn.Background(bg))
		btn.OnClick(func() {
			wasOpen := st.SectionsMenu && !st.UsePointAnchor
			st.CloseMenus()
			if !wasOpen {
				st.SectionsMenu = true
				st.UsePointAnchor = false
			}
		})
		btn.Children(func() {
			ui.Row(c).FillWidth().MinHeight(theme.HeightForm).Gap(theme.Space10).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, icons.Settings2).Size(14, 14).TextColor(fg).Shrink(0)
				ui.Text(c, label).FontSize(theme.FontCaption).TextColor(fg).SingleLine()
			})
		})
	})
}
