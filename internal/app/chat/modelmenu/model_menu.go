// model_menu.go 管理模型元数据分组、收藏过滤、检索逻辑以及输入框/设置页模型触发器。
package modelmenu

import (
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// 对齐 Plume ModelMenu.tsx + Popover.tsx + theme.css 的常量。
const (
	modelMenuWideWidth          = kit.PopoverWidthWide // MENU_WIDTH.wide
	modelMenuRailWidth  float32 = 380                  // MODEL_MENU_RAIL_WIDTH
	modelMenuMaxHeight  float32 = 420                  // MODEL_MENU_MAX_HEIGHT
	modelMenuSearchFrom         = 8                    // SEARCH_FROM
	modelMenuShortcuts          = 4                    // SHORTCUTS
	modelMenuInset              = kit.PopoverMenuInset
	modelMenuRowHeight          = kit.PopoverMenuRowH
)

// modelMenuSection 是菜单里画出来的一块：收藏列表，或一个供应商。
type modelMenuSection struct {
	key      string
	title    string
	models   []int // a.models 的下标
	foldable bool  // 收藏列表不能折：它已经是短的那版了
}

// toggleModelStar 对齐 Plume toggleFavourite：加在末尾、取消保序，避免重排常用列表。
func (a *view) toggleModelStar(id string) {
	for i, s := range a.Prefs.StarredModels {
		if s == id {
			a.Prefs.StarredModels = append(a.Prefs.StarredModels[:i], a.Prefs.StarredModels[i+1:]...)
			a.SavePreferences()
			return
		}
	}
	a.Prefs.StarredModels = append(a.Prefs.StarredModels, id)
	a.SavePreferences()
}

func normalizeModelSearch(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '_' || r == '-' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// filterModelGroups 对齐 Plume model-grouping.ts filterGroups：
// 不分大小写、忽略空格/下划线/连字符；供应商名命中保留整组，否则匹配模型显示名或 modelID。
func (a *view) filterModelGroups(groups []state.ModelGroup, query string) []state.ModelGroup {
	needle := normalizeModelSearch(query)
	if needle == "" {
		return groups
	}
	var out []state.ModelGroup
	for _, g := range groups {
		normProv := g.NormProvider
		if normProv == "" && g.Provider != "" {
			normProv = normalizeModelSearch(g.Provider)
		}
		if strings.Contains(normProv, needle) {
			out = append(out, g)
			continue
		}
		var matched []int
		for _, idx := range g.Models {
			m := a.Models[idx]
			normName := m.NormName
			if normName == "" && m.Name != "" {
				normName = normalizeModelSearch(m.Name)
			}
			normID := m.NormModelID
			if normID == "" && m.ModelID != "" {
				normID = normalizeModelSearch(m.ModelID)
			}
			if strings.Contains(normName, needle) || strings.Contains(normID, needle) {
				matched = append(matched, idx)
			}
		}
		if len(matched) > 0 {
			out = append(out, state.ModelGroup{Provider: g.Provider, NormProvider: normProv, Models: matched})
		}
	}
	return out
}

func (a *view) favouriteIndices(groups []state.ModelGroup, starred []string) []int {
	if len(starred) == 0 {
		return nil
	}
	inGroups := map[string]int{}
	for _, g := range groups {
		for _, idx := range g.Models {
			inGroups[a.Models[idx].Id] = idx
		}
	}
	var rows []int
	for _, id := range starred {
		if idx, ok := inGroups[id]; ok {
			rows = append(rows, idx)
		}
	}
	return rows
}

func (a *view) openModelMenuFor(c *ui.Context, cp *state.ChatPane) {
	a.CloseTransientPopovers()
	a.Overlays.ModelMenuOpen = true
	a.SetAnchorPane(cp)
	a.Overlays.ModelMenuQuery = ""
	a.Overlays.ModelMenuPrevQuery = ""
	a.Overlays.ModelMenuPick = state.RailPickAll
	a.Overlays.ModelMenuActive = 0
	a.Overlays.ModelMenuKeyed = false
	a.Overlays.ModelMenuScroll = ui.ScrollState{}
	a.Overlays.ModelMenuPtrInit = false
	a.Overlays.ModelMenuLastPtr = ui.Point{X: -1, Y: -1}
	if len(a.Models) >= modelMenuSearchFrom {
		a.Overlays.ModelSearchHandle.Focus(c)
	}
	c.Invalidate()
}

func (a *view) closeModelMenu(c *ui.Context) {
	if !a.Overlays.ModelMenuOpen {
		return
	}
	a.Overlays.ModelMenuOpen = false
	a.ClearAnchorPane()
	if c != nil {
		a.Overlays.ModelSearchHandle.CancelFocus(c)
		c.Invalidate()
	}
}

// composerModelTriggerLabel 返回当前激活窗格生效模型及其展示名称（重名时带供应商前缀）。
func (a *view) composerModelTriggerLabel() (state.ComposerModel, string) {
	return a.composerModelTriggerLabelFor(a.ActivePane())
}

// composerModelTriggerLabelFor 返回目标 ChatPane 生效模型及其展示名称（重名时带供应商前缀）。
func (a *view) composerModelTriggerLabelFor(cp *state.ChatPane) (state.ComposerModel, string) {
	cache := a.ensureModelMenuCache()
	model, ok := a.modelForPane(cp)
	if !ok {
		model = a.CurrentComposerModel(a.ModelIdx)
	}
	label := model.Name
	if cache.Clashes[modelLowerName(model)] {
		label = model.Provider + " · " + model.Name
	}
	return model, label
}

func modelTriggerTooltip(m locales.Messages, model state.ComposerModel) string {
	if strings.TrimSpace(model.Window) != "" {
		return m.ModelTooltipWithWindow(model.Provider, model.Name, model.Window)
	}
	if strings.TrimSpace(model.Provider) != "" {
		return model.Provider + " · " + model.Name
	}
	return model.Name
}

// sessionMotionScopeFor 返回触发器槽位的会话隔离键：切换会话或切换空白页项目时换新槽位跳过翻落与宽度弹簧，
// 同会话内手动切换模型时保持不变以保留原有切换动效。
func (a *view) sessionMotionScopeFor(cp *state.ChatPane) string {
	if sid := a.paneSessionID(cp); sid != "" {
		return sid
	}
	return "blank:" + a.Prefs.SelectedProjectID
}

// buildModelTriggerFor 为指定 ChatPane 画模型切换触发器并隔离按钮 Key 与锚点句柄。
func (a *view) buildModelTriggerFor(c *ui.Context, p theme.Palette, compact bool, cp *state.ChatPane) {
	m := locales.In(c.Locale())
	model, label := a.composerModelTriggerLabelFor(cp)
	brand := modelBrandOf(model)
	tip := modelTriggerTooltip(m, model)
	keyCtx := func(name string) *ui.Context {
		if cp != nil {
			return cp.Key(c, name)
		}
		return c.Key(name)
	}

	// ButtonBase 默认 Shrink(0)；输入框变窄时由模型名先截断让位，并设 MinWidth(0)+Clip() 防止极窄时挤出发送按钮或图标叠绘。
	btn := ui.ButtonBase(keyCtx("composer-model-btn")).Height(28).Shrink(1).MinWidth(0).MaxWidth(260).Clip().Radius(p.RBtn).
		AlignItems(ui.Center).Cursor(ui.CursorPointer).Tooltip(tip)
	if cp != nil {
		btn.Bind(&cp.ModelBtnHandle)
	}
	if cp == nil || a.IsLegacyPrimaryPane(cp) {
		btn.Bind(&a.Overlays.ModelBtnHandle)
	}
	if compact {
		btn.Padding(0, 4, 0, 4).Gap(3)
	} else {
		btn.Padding(0, 6, 0, 7).Gap(4)
	}
	menuOpenHere := a.Overlays.ModelMenuOpen && (a.Overlays.AnchorPaneID == "" || cp == nil || a.Overlays.AnchorPaneID == cp.ID)
	background := ui.Transparent
	if menuOpenHere || btn.Hovered() {
		background = p.CardHover
	}
	p.Hover(btn.Background(background))

	// 厂商标和名字按模型换 key：外层宽度以无过冲临界阻尼弹簧平滑伸缩，内部先轻快退旧再接力落新，丝滑高级且零重影。
	roll := anim.VerticalRollTransition()
	innerGap := float32(5)
	padH := float32(13) // PaddingLeft(7) + PaddingRight(6)
	outerGap := float32(4)
	if compact {
		innerGap = 3
		padH = 8
		outerGap = 3
	}
	chevKey := "composer-model-chev"
	if cp != nil && cp.ID != "" {
		chevKey = cp.ID + ":" + chevKey
	}
	reduced := a.ReduceMotion(c)
	textW, _ := c.MeasureText(0, ui.Span{Text: label, Size: theme.FontControl, Weight: theme.WeightMedium})
	maxSlotW := float32(260) - padH - outerGap - 12
	targetSlotW := min(maxSlotW, 14+innerGap+textW+2)
	slotKey := "composer-model-slot:" + a.sessionMotionScopeFor(cp)
	btn.Children(func() {
		slot := ui.Box(keyCtx(slotKey)).Height(24).Shrink(1).MinWidth(0).Justify(ui.Center).AlignItems(ui.Start).Clip()
		animW := anim.AnimateToOrJump(slot, "model-slot-w", targetSlotW, ui.Animation{
			Spring: ui.SpringOptions{Duration: 240 * time.Millisecond, Bounce: 0},
		}, reduced)
		slot.Width(animW)
		movingW := !reduced && math.Abs(float64(animW-targetSlotW)) > 0.5
		slot.Children(func() {
			row := ui.Row(keyCtx("composer-model-" + model.Id)).FillWidth().Height(24).Gap(innerGap).AlignItems(ui.Center)
			if !reduced {
				p.Motion(row, roll)
			}
			row.Children(func() {
				kit.BuildModelBrandIcon(c, brand, 14, p)
				txt := ui.Text(c, label).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
				if movingW {
					txt.NoWrap()
				} else {
					txt.SingleLine().Shrink(1).MinWidth(0)
				}
			})
		})
		kit.AnimatedIcon(c, chevKey, icons.ChevronDown, 12, p.IconMuted, menuOpenHere || btn.Hovered(), reduced)
	})
	if btn.Clicked() {
		if menuOpenHere {
			a.closeModelMenu(c)
		} else {
			a.openModelMenuFor(c, cp)
		}
	}
}

// buildReadOnlyModelBadgeFor 渲染子智能体插话输入框右下角的只读模型徽章（对齐 Electron ChildComposer ModelBadge）。
func (a *view) buildReadOnlyModelBadgeFor(c *ui.Context, p theme.Palette, cp *state.ChatPane, tip string) {
	m := locales.In(c.Locale())
	model, label := a.composerModelTriggerLabelFor(cp)
	if strings.TrimSpace(label) == "" {
		return
	}
	brand := modelBrandOf(model)
	if strings.TrimSpace(tip) == "" {
		tip = modelTriggerTooltip(m, model)
	}
	keyCtx := func(name string) *ui.Context {
		if cp != nil {
			return cp.Key(c, name)
		}
		return c.Key(name)
	}
	var thinkLabel string
	if model.SupportsThinking {
		effort := a.thinkingEffortForPane(cp)
		options := kit.ThinkingOptionsForModel(model.SupportsThinking, model.ThinkingOptions)
		if idx := kit.ThinkingOptionIndex(effort, options); idx >= 0 && idx < len(options) && effort != "" && effort != "off" {
			thinkLabel = options[idx].Label(m)
		}
	}
	row := ui.Row(keyCtx("composer-model-readonly")).Height(28).Shrink(1).MinWidth(0).MaxWidth(240).
		Padding(0, 8, 0, 8).Gap(5).AlignItems(ui.Center).Clip().Tooltip(tip)
	if cp != nil && cp.Child.ComposerDisabled {
		row.Opacity(0.55)
	}
	row.Children(func() {
		kit.BuildModelBrandIcon(c, brand, 13, p)
		ui.Text(c, label).FontSize(13).FontWeight(400).TextColor(p.InkMuted).SingleLine().Shrink(1).MinWidth(0)
		if thinkLabel != "" {
			ui.Text(c, "·").FontSize(12).TextColor(p.InkFaint).SingleLine().Shrink(0)
			ui.Text(c, thinkLabel).FontSize(12).TextColor(p.InkFaint).SingleLine().Shrink(0)
		}
	})
}
