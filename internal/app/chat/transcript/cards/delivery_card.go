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
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/diffstream"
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

// BuildDeliveryCard 在最末已完成回合底部渲染「文件交付卡」，支持默认 3 行折叠、700ms 悬停 Diff 预览与整轮/单文件撤销。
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
	if len(sum.Files) == 0 && len(sum.Warnings) == 0 {
		return
	}

	m := locales.In(c.Locale())
	now := c.Now()
	var undoableIDs []string
	firstBlockReason := ""
	for _, f := range sum.Files {
		if f.CanUndo {
			undoableIDs = append(undoableIDs, f.ChangeIDs...)
		} else if firstBlockReason == "" && f.UndoReason != "" {
			firstBlockReason = f.UndoReason
		}
	}

	card := ui.Column(c.Key("delivery-card-"+cacheKey)).FillWidth().
		Radius(p.RCard).Background(p.Card).Border(1, p.Line).Clip()
	ctxMenu := ui.Local(card, "ctx-menu", func() deliveryCtxMenuState { return deliveryCtxMenuState{} })
	diffCacheKey := ui.Local(card, "diff-cache-key", func() string { return "" })

	var hoveredFile string
	var focusedFile string
	card.Children(func() {
		buildDeliveryHeader(a, host, c, entry, sum, undoableIDs, firstBlockReason, p, m)

		if len(sum.Warnings) > 0 {
			ui.Row(c).FillWidth().Padding(5, 12).Gap(6).AlignItems(ui.Center).
				Background(p.Warning.Alpha(0.08)).BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Children(func() {
				ui.Icon(c, icons.TriangleAlert).Size(12.5, 12.5).TextColor(p.Warning).Shrink(0)
				ui.Text(c, strings.Join(sum.Warnings, "；")).FontSize(11.5).TextColor(p.InkMuted).Grow(1).MinWidth(0)
			})
		}

		baseCount := min(len(sum.Files), deliveryDefaultRows)
		for idx, item := range sum.Files[:baseCount] {
			f := item
			hov, foc := buildDeliveryFileRow(a, host, c, entry, cacheKey, idx, f, ctxMenu, p, m)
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
					hov, foc := buildDeliveryFileRow(a, host, c, entry, cacheKey, deliveryDefaultRows+idx, f, ctxMenu, p, m)
					if hov {
						hoveredFile = f.Path
					}
					if foc {
						focusedFile = f.Path
					}
				}
			})
			buildDeliveryExpandFooter(a, c, view, entry, cacheKey, len(sum.Files)-deliveryDefaultRows, extraShown, reduced, p, m)
		}
	})

	updateDeliveryHoverState(c, entry, hoveredFile, focusedFile, now)
	if entry.PreviewPath != "" {
		if target, ok := findChangedFile(sum.Files, entry.PreviewPath); ok {
			buildDeliveryDiffPopover(a, host, c, entry, target, diffCacheKey, now, p, m)
		} else {
			entry.PreviewPath = ""
		}
	}
	if ctxMenu.Open {
		buildDeliveryContextMenu(a, host, c, cacheKey, ctxMenu, p, m)
	}
}

func buildDeliveryHeader(a *state.App, h *Host, c *ui.Context, entry *statewf.DeliveryEntry, sum filechanges.Summary, undoableIDs []string, blockReason string, p theme.Palette, m locales.Messages) {
	popoutPane := activePopoutPane(c)
	ui.Row(c.Key("delivery-hd-"+entry.TurnKey)).FillWidth().Height(36).Padding(0, 10, 0, 12).
		Gap(8).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Children(func() {
		ui.Icon(c, icons.FileCode).Size(13.5, 13.5).TextColor(p.InkMuted).Shrink(0)
		ui.Text(c, m.DeliveryCardTitle(len(sum.Files))).FontSize(12.5).FontWeight(500).
			TextColor(p.Ink).SingleLine().Shrink(0)
		diffstream.StatRow(c, p, sum.TotalAdded, sum.TotalRemoved, false)
		ui.Spacer(c).MinWidth(4)
		if len(sum.Files) > 0 && h.OpenReviewPanel != nil {
			action.Button(c, p, action.ButtonSpec{
				Key:      "delivery-review-" + entry.TurnKey,
				Label:    m.DeliveryReviewButton(),
				Icon:     icons.Eye,
				IconSize: 12,
				Tone:     action.ToneGhost,
				Size:     action.SizeSM,
				OnClick: func() {
					h.OpenReviewPanel(c, entry.SessionID, entry.CWD, entry.TurnKey, m.DeliveryReviewTab(), "", sum)
					focusMainFromPopoutPane(a, popoutPane)
				},
			})
		}
		if len(sum.Files) > 0 && h.RequestDeliveryUndo != nil {
			disabled := entry.Undoing || len(undoableIDs) == 0
			tip := m.DeliveryUndoAllTip()
			if len(undoableIDs) == 0 {
				if blockReason != "" {
					tip = blockReason
				} else if sum.Unrecorded {
					tip = m.RevertFilesUnrecordedHint()
				}
			} else if sum.Unrecorded {
				tip = m.DeliveryUndoAllTip() + "（" + m.RevertFilesUnrecordedHint() + "）"
			}
			action.Button(c, p, action.ButtonSpec{
				Key:      "delivery-undo-all-" + entry.TurnKey,
				Label:    m.DeliveryUndoButton(),
				Tooltip:  tip,
				Icon:     icons.Undo,
				IconSize: 12,
				Tone:     action.ToneGhost,
				Size:     action.SizeSM,
				Disabled: disabled,
				OnClick: func() {
					markConfirmTargetForPane(a, popoutPane, entry.SessionID)
					h.RequestDeliveryUndo(entry.SessionID, entry.CWD, entry.TurnKey, "", undoableIDs)
				},
			})
		}
	})
}

func buildDeliveryFileRow(a *state.App, h *Host, c *ui.Context, entry *statewf.DeliveryEntry, cacheKey string, idx int, f filechanges.ChangedFile, ctxMenu *deliveryCtxMenuState, p theme.Palette, m locales.Messages) (hovered, focused bool) {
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
	row := ui.Row(c.Key(rowKey)).Bind(handle).FillWidth().Height(32).Padding(0, 10, 0, 12).
		Gap(8).AlignItems(ui.Center).Focusable().Cursor(ui.CursorPointer)
	hovered = row.Hovered()
	focused = row.Focused()
	bg := ui.Transparent
	if hovered || focused || entry.PreviewPath == f.Path {
		bg = p.CardHover
	}
	p.Hover(row.Background(bg))
	if row.RightClicked() {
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
		h.OpenReviewPanel(c, entry.SessionID, entry.CWD, entry.TurnKey, filepath.Base(f.DisplayPath), f.Path, entry.Summary)
		focusMainFromPopoutPane(a, popoutPane)
	}

	dir, name := splitFileDisplay(f.DisplayPath)
	badge, badgeCol := fileStatusBadge(f, p)
	row.Children(func() {
		ui.Text(c, badge).Font("monospace").FontSize(11).FontWeight(600).
			TextColor(badgeCol).SingleLine().Shrink(0)
		nameCol := p.Ink
		if f.IsDeleted {
			nameCol = p.InkMuted
		}
		nameEl := ui.Text(c, name).FontSize(12.5).FontWeight(500).TextColor(nameCol).SingleLine().Shrink(0)
		if f.IsDeleted {
			nameEl.Strikethrough()
		}
		if dir != "" {
			ui.Text(c, dir).FontSize(11.5).TextColor(p.InkFaint).SingleLine().Grow(1).MinWidth(0)
		} else {
			ui.Spacer(c).MinWidth(4)
		}
		if hovered || focused {
			ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(3).Children(func() {
				if h.OpenFilePreview != nil && !f.IsDeleted {
					action.IconButton(c, p, action.IconSpec{
						Key:        rowKey + "-open",
						Icon:       icons.ExternalLink,
						Label:      m.MdContextOpenInFiles(),
						Tooltip:    m.MdContextOpenInFiles(),
						Size:       22,
						IconSize:   12,
						Radius:     p.RBtn,
						ShrinkZero: true,
						OnClick: func() {
							h.OpenFilePreview(c, f.Path)
							focusMainFromPopoutPane(a, popoutPane)
						},
					})
				}
				if h.RequestDeliveryUndo != nil {
					tip := m.DeliveryUndoFileTip()
					if !f.CanUndo && f.UndoReason != "" {
						tip = f.UndoReason
					}
					action.IconButton(c, p, action.IconSpec{
						Key:        rowKey + "-undo",
						Icon:       icons.Undo,
						Label:      m.DeliveryUndoButton(),
						Tooltip:    tip,
						Size:       22,
						IconSize:   12,
						Radius:     p.RBtn,
						Disabled:   entry.Undoing || !f.CanUndo,
						ShrinkZero: true,
						OnClick: func() {
							markConfirmTargetForPane(a, popoutPane, entry.SessionID)
							h.RequestDeliveryUndo(entry.SessionID, entry.CWD, entry.TurnKey, f.DisplayPath, f.ChangeIDs)
						},
					})
				}
			})
		}
		diffstream.StatRow(c, p, f.Added, f.Removed, true)
	})
	return hovered, focused
}

func buildDeliveryExpandFooter(a *state.App, c *ui.Context, view *state.SessionView, entry *statewf.DeliveryEntry, cacheKey string, hiddenCount int, extraShown float32, reduced bool, p theme.Palette, m locales.Messages) {
	popoutPane := activePopoutPane(c)
	label := m.DeliveryCollapseFiles()
	if !entry.Expanded {
		label = m.DeliveryShowMoreFiles(hiddenCount)
	}
	btn := ui.ButtonBase(c.Key("delivery-expand-"+cacheKey)).FillWidth().Height(28).
		Padding(0, 12).Gap(5).AlignItems(ui.Center).Cursor(ui.CursorPointer).
		BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Label(label).Expanded(entry.Expanded)
	bg := ui.Transparent
	if btn.Hovered() {
		bg = p.CardHover
	}
	arrowCol := anim.ChevronHoverColor(p, btn, "delivery-chev-col", btn.Hovered(), p.InkFaint, p.InkMuted)
	p.Hover(btn.Background(bg)).Children(func() {
		anim.RotatingChevron(c, entry.Expanded, 11.5, arrowCol, 0, reduced)
		ui.Text(c, label).FontSize(12).TextColor(p.InkMuted).SingleLine()
	})
	btn.OnClick(func() {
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

func splitFileDisplay(rel string) (dir, name string) {
	slash := filepath.ToSlash(rel)
	idx := strings.LastIndex(slash, "/")
	if idx < 0 {
		return "", slash
	}
	return slash[:idx], slash[idx+1:]
}

func fileStatusBadge(f filechanges.ChangedFile, p theme.Palette) (string, ui.Color) {
	switch {
	case f.IsNew:
		return "A", p.Ok
	case f.IsDeleted:
		return "D", p.Danger
	default:
		return "M", p.Accent
	}
}
