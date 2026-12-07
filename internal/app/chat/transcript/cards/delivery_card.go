// Package cards 承载对话流内的结构化交付卡片（文件交付卡、待办浮卡与计划审批卡）。
package cards

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	deliveryDefaultRows    = 3
	deliveryHoverOpenDelay = 700 * time.Millisecond
	deliveryHoverHideDelay = 160 * time.Millisecond
)

type deliveryCtxMenuState struct {
	Open        bool
	Path        string
	DisplayPath string
	IsDeleted   bool
	Point       ui.Point
}

// BuildDeliveryCard 在最末已结算回合底部渲染「文件交付卡」（样式与交互对齐旧版 plume.delivery）。
func BuildDeliveryCard(a *state.App, h *Host, c *ui.Context, view *state.SessionView, turnKey string, turnMsgs []*state.ChatMessage, p theme.Palette) {
	host := h.orEmpty()
	if a == nil || view == nil || len(turnMsgs) == 0 {
		return
	}
	a.AgentRuntime.Workflow.EnsureInit()
	mgr := a.AgentRuntime.Workflow.FileChanges
	if mgr == nil {
		return
	}
	refs, rawSig := collectTurnChangeRefs(turnMsgs, a.AgentRuntime.Workflow.Delivery.Revision)
	if len(refs) == 0 {
		return
	}
	cwd := a.SessionCWD(view.Id)
	sig := view.Id + "|" + cwd + "|" + rawSig
	cacheKey := view.UiKey() + ":" + turnKey
	entry := a.AgentRuntime.Workflow.Delivery.Entry(cacheKey)
	if entry.Signature != sig {
		if !a.RT.HasDispatch() {
			entry.Summary = mgr.CollectTurnSummary(view.Id, cwd, refs)
			entry.Signature = sig
			entry.PendingSig = ""
			entry.SessionID = view.Id
			entry.CWD = cwd
			entry.PreviewDiff = nil
		} else if entry.PendingSig != sig {
			// 在后台协程异步采集文件快照摘要，严禁在 UI 渲染主线程同步读盘。
			entry.PendingSig = sig
			entry.SessionID = view.Id
			entry.CWD = cwd
			sid := view.Id
			refsCopy := append([]*llm.FileChangeRef(nil), refs...)
			rt := a.RT
			rt.Spawn(func() {
				collected := mgr.CollectTurnSummary(sid, cwd, refsCopy)
				rt.Dispatch(func() {
					if entry.PendingSig != sig {
						return
					}
					entry.Summary = collected
					entry.Signature = sig
					entry.PendingSig = ""
					entry.SessionID = sid
					entry.CWD = cwd
					entry.PreviewDiff = nil
				})
			})
		}
	}
	sum := entry.Summary
	if len(sum.Files) == 0 {
		return
	}

	m := locales.In(c.Locale())
	now := c.Now()
	uiSize := a.Prefs.FontSizeValue()
	detailSize := max(float32(11.5), uiSize-1)
	captionSize := max(float32(10.5), uiSize-2)

	var undoableIDs []string
	allCanUndo := true
	for _, f := range sum.Files {
		if f.CanUndo {
			undoableIDs = append(undoableIDs, f.ChangeIDs...)
		} else {
			allCanUndo = false
		}
	}

	card := ui.Column(c.Key("delivery-card-"+cacheKey)).FillWidth().
		Radius(p.RCard).Background(p.Card.Alpha(0.30)).Border(1, p.Line).Clip()
	ctxMenu := ui.Local(card, "ctx-menu", func() deliveryCtxMenuState { return deliveryCtxMenuState{} })
	diffCacheKey := ui.Local(card, "diff-cache-key", func() string { return "" })

	var hoveredFile string
	var focusedFile string
	card.Children(func() {
		buildDeliveryHeader(a, host, c, entry, sum, allCanUndo, undoableIDs, detailSize, captionSize, p, m)

		ui.Column(c).FillWidth().Padding(3).Children(func() {
			baseCount := min(len(sum.Files), deliveryDefaultRows)
			for idx, item := range sum.Files[:baseCount] {
				f := item
				hov, foc := buildDeliveryFileRow(a, host, c, entry, cacheKey, idx, f, ctxMenu, detailSize, captionSize, p)
				if hov {
					hoveredFile = f.Path
				}
				if foc {
					focusedFile = f.Path
				}
			}
			if len(sum.Files) > deliveryDefaultRows {
				reduced := a.ReduceMotion(c)
				extraShown := anim.PlumeCollapse(c, "delivery-extra-"+cacheKey, entry.Expanded, reduced, func() {
					for idx, item := range sum.Files[deliveryDefaultRows:] {
						f := item
						hov, foc := buildDeliveryFileRow(a, host, c, entry, cacheKey, deliveryDefaultRows+idx, f, ctxMenu, detailSize, captionSize, p)
						if hov {
							hoveredFile = f.Path
						}
						if foc {
							focusedFile = f.Path
						}
					}
				})
				buildDeliveryExpandFooter(a, c, view, entry, cacheKey, len(sum.Files)-deliveryDefaultRows, extraShown, captionSize, reduced, p, m)
			}
		})
	})

	if ctxMenu.Open {
		clearDeliveryHover(entry)
	} else {
		updateDeliveryHoverState(c, entry, hoveredFile, focusedFile, now)
	}
	if entry.PreviewPath != "" {
		if target, ok := findChangedFile(sum.Files, entry.PreviewPath); ok {
			buildDeliveryDiffPopover(a, host, c, entry, target, diffCacheKey, now, detailSize, captionSize, p, m)
		} else {
			entry.PreviewPath = ""
		}
	}
	if ctxMenu.Open {
		buildDeliveryContextMenu(a, host, c, cacheKey, ctxMenu, p, m)
	}
}

func buildDeliveryHeader(a *state.App, h *Host, c *ui.Context, entry *statewf.DeliveryEntry, sum filechanges.Summary, allCanUndo bool, undoableIDs []string, detailSize, captionSize float32, p theme.Palette, m locales.Messages) {
	popoutPane := activePopoutPane(c)
	// 左内边距 9px 配合 15px FileDiff SVG 内缩 ~1.9px，与下方文件行 3+8=11px 文字左缘严格光学齐平。
	ui.Row(c.Key("delivery-hd-"+entry.TurnKey)).FillWidth().MinHeight(36).Padding(4, 6, 4, 9).
		Gap(8).AlignItems(ui.Center).Background(p.Ink.Alpha(0.025)).
		BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Children(func() {
		ui.Icon(c, icons.FileDiff).Size(15, 15).TextColor(p.InkMuted).Shrink(0)
		ui.Row(c).Grow(1).MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, m.DeliveryCardTitle(len(sum.Files))).FontSize(detailSize).FontWeight(theme.WeightMedium).
				TextColor(p.Ink).SingleLine().Shrink(1).MinWidth(0)
			buildDeliveryCounts(c, p, sum.TotalAdded, sum.TotalRemoved, captionSize)
		})
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(4).Children(func() {
			if allCanUndo && len(undoableIDs) > 0 && h.RequestDeliveryUndo != nil {
				buildDeliveryHeadButton(c, p, deliveryHeadBtnSpec{
					Key:      "delivery-undo-all-" + entry.TurnKey,
					Label:    m.DeliveryUndoButton(),
					Tooltip:  m.DeliveryUndoAllTip(),
					Icon:     icons.Undo2,
					FontSize: captionSize,
					Soft:     false,
					Loading:  entry.Undoing,
					OnClick: func() {
						clearDeliveryHover(entry)
						markConfirmTargetForPane(a, popoutPane, entry.SessionID)
						h.RequestDeliveryUndo(entry.SessionID, entry.CWD, entry.TurnKey, "", undoableIDs)
					},
				})
			}
			if h.OpenReviewPanel != nil {
				buildDeliveryHeadButton(c, p, deliveryHeadBtnSpec{
					Key:      "delivery-review-" + entry.TurnKey,
					Label:    m.DeliveryReviewButton(),
					Tooltip:  m.DeliveryReviewTab(),
					Icon:     icons.Files,
					FontSize: captionSize,
					Soft:     true,
					OnClick: func() {
						clearDeliveryHover(entry)
						h.OpenReviewPanel(c, entry.SessionID, entry.CWD, entry.TurnKey, m.DeliveryReviewTab(), "", sum)
						focusMainFromPopoutPane(a, popoutPane)
					},
				})
			}
		})
	})
}

type deliveryHeadBtnSpec struct {
	Key      string
	Label    string
	Tooltip  string
	Icon     *ui.SVG
	FontSize float32
	Soft     bool
	Loading  bool
	OnClick  func()
}

// buildDeliveryHeadButton 对齐旧版 Electron Button size="sm"（26px 高、RBtn 圆角、12px 水平内边距、13px 图标与 caption 字号）。
func buildDeliveryHeadButton(c *ui.Context, p theme.Palette, spec deliveryHeadBtnSpec) {
	btn := ui.ButtonBase(c.Key(spec.Key)).Height(theme.HeightCompact).Padding(0, theme.Space12).
		Radius(p.RBtn).Center().Label(spec.Label).Disabled(spec.Loading)
	if !spec.Loading {
		btn.Cursor(ui.CursorPointer)
	}
	if spec.Tooltip != "" {
		btn.Tooltip(spec.Tooltip)
	}
	hovered := btn.Hovered()
	pressed := btn.Pressed()
	bg, fg := ui.Transparent, p.InkMuted
	if spec.Soft {
		bg, fg = p.Card, p.Ink
	}
	if !spec.Loading {
		if pressed {
			bg = p.Elevated
			fg = p.Ink
		} else if hovered {
			bg = p.CardHover
			fg = p.Ink
		}
	} else {
		btn.Opacity(0.6)
	}
	p.Hover(btn.Background(bg))
	btn.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
			if spec.Icon != nil {
				ui.Icon(c, spec.Icon).Size(13, 13).TextColor(fg).Shrink(0)
			}
			ui.Text(c, spec.Label).FontSize(spec.FontSize).TextColor(fg).SingleLine()
		})
	})
	if !spec.Loading && spec.OnClick != nil {
		btn.OnClick(spec.OnClick)
	}
}

func buildDeliveryFileRow(a *state.App, h *Host, c *ui.Context, entry *statewf.DeliveryEntry, cacheKey string, idx int, f filechanges.ChangedFile, ctxMenu *deliveryCtxMenuState, detailSize, captionSize float32, p theme.Palette) (hovered, focused bool) {
	popoutPane := activePopoutPane(c)
	if entry.RowHandles == nil {
		entry.RowHandles = map[string]*ui.Handle{}
	}
	handle := entry.RowHandles[f.Path]
	if handle == nil {
		handle = &ui.Handle{}
		entry.RowHandles[f.Path] = handle
	}
	rowKey := fmt.Sprintf("delivery-row-%s-%d", cacheKey, idx)
	row := ui.Row(c.Key(rowKey)).Bind(handle).FillWidth().Height(theme.HeightMD).Padding(0, theme.Space8).
		Gap(theme.Space10).Radius(p.RSM).AlignItems(ui.Center).Focusable().Cursor(ui.CursorPointer)
	hovered = row.Hovered()
	focused = row.Focused()
	pressed := row.Pressed()
	bg := ui.Transparent
	if pressed {
		bg = p.Elevated
	} else if hovered || focused || entry.PreviewPath == f.Path {
		bg = p.CardHover
	}
	p.Hover(row.Background(bg))
	if pressed {
		clearDeliveryHover(entry)
	}
	if row.RightClicked() {
		clearDeliveryHover(entry)
		pt := ui.Point{}
		if px, py, ok := row.PointerPosition(); ok {
			pt = ui.Point{X: px, Y: py}
		} else {
			b := row.Bounds()
			pt = ui.Point{X: b.X + 16, Y: b.Y + b.H}
		}
		*ctxMenu = deliveryCtxMenuState{Open: true, Path: f.Path, DisplayPath: f.DisplayPath, IsDeleted: f.IsDeleted, Point: pt}
	}
	if row.Clicked() && h.OpenReviewPanel != nil {
		clearDeliveryHover(entry)
		h.OpenReviewPanel(c, entry.SessionID, entry.CWD, entry.TurnKey, filepath.Base(f.DisplayPath), f.Path, entry.Summary)
		focusMainFromPopoutPane(a, popoutPane)
	}

	row.Children(func() {
		buildDeliveryFileName(c, f.DisplayPath, detailSize, p)
		buildDeliveryCounts(c, p, f.Added, f.Removed, captionSize)
	})
	return hovered, focused
}

func buildDeliveryExpandFooter(a *state.App, c *ui.Context, view *state.SessionView, entry *statewf.DeliveryEntry, cacheKey string, hiddenCount int, extraShown, captionSize float32, reduced bool, p theme.Palette, m locales.Messages) {
	popoutPane := activePopoutPane(c)
	label := m.DeliveryCollapseFiles()
	if !entry.Expanded {
		label = m.DeliveryShowMoreFiles(hiddenCount)
	}
	btn := ui.ButtonBase(c.Key("delivery-expand-"+cacheKey)).FillWidth().Height(theme.HeightSM).
		Padding(0, theme.Space8).Gap(theme.Space4).Radius(p.RSM).Justify(ui.Center).AlignItems(ui.Center).
		Cursor(ui.CursorPointer).Label(label).Expanded(entry.Expanded)
	hovered := btn.Hovered()
	pressed := btn.Pressed()
	bg := ui.Transparent
	if pressed {
		bg = p.Elevated
	} else if hovered {
		bg = p.CardHover
	}
	fg := p.InkMuted
	if hovered || pressed {
		fg = p.Ink
	}
	p.Hover(btn.Background(bg)).Children(func() {
		ui.Text(c, label).FontSize(captionSize).TextColor(fg).SingleLine()
		anim.RotatingDropdownChevron(c, entry.Expanded, 13, fg, reduced)
	})
	btn.OnClick(func() {
		clearDeliveryHover(entry)
		next := !entry.Expanded
		shrinking := float32(0)
		if !next {
			shrinking = extraShown
		}
		if view != nil {
			a.HoldTranscriptFor(popoutPane, view, c.Now(), shrinking)
		}
		entry.Expanded = next
	})
}

func collectTurnChangeRefs(turnMsgs []*state.ChatMessage, rev int) ([]*llm.FileChangeRef, string) {
	var refs []*llm.FileChangeRef
	var parts []string
	for _, m := range turnMsgs {
		if m == nil {
			continue
		}
		if m.FileChanges != nil {
			refs = append(refs, m.FileChanges)
			parts = append(parts, strings.Join(m.FileChanges.IDs, "+"), m.FileChanges.Warning)
		}
		for _, tc := range m.ToolCalls {
			if tc == nil || tc.Changes == nil {
				continue
			}
			refs = append(refs, tc.Changes)
			parts = append(parts, strings.Join(tc.Changes.IDs, "+"), tc.Changes.Warning)
		}
	}
	if len(refs) == 0 {
		return nil, ""
	}
	return refs, fmt.Sprintf("r%d:%s", rev, strings.Join(parts, "|"))
}
