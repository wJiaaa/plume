// delivery_popover.go 实现文件交付卡的 700ms 悬停 Diff 预览弹层、右键菜单与紧凑 Diff 构建。
package cards

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func updateDeliveryHoverState(c *ui.Context, entry *statewf.DeliveryEntry, hoveredFile, focusedFile string, now time.Time) {
	if focusedFile == "" || focusedFile != entry.DismissedFocusPath {
		entry.DismissedFocusPath = ""
	}
	if focusedFile != "" {
		if focusedFile != entry.DismissedFocusPath {
			entry.PreviewPath = focusedFile
			entry.PreviewFocus = true
			entry.LeaveSince = time.Time{}
		}
		return
	}
	if entry.PreviewFocus {
		entry.PreviewFocus = false
		entry.PreviewPath = ""
	}
	if hoveredFile != "" {
		entry.LeaveSince = time.Time{}
		if entry.HoverPath != hoveredFile {
			entry.HoverPath = hoveredFile
			entry.HoverSince = now
		}
		if entry.PreviewPath != hoveredFile {
			elapsed := now.Sub(entry.HoverSince)
			if elapsed >= deliveryHoverOpenDelay {
				entry.PreviewPath = hoveredFile
			} else {
				c.After(deliveryHoverOpenDelay - elapsed)
			}
		}
		return
	}
	entry.HoverPath = ""
	entry.HoverSince = time.Time{}
}

func buildDeliveryDiffPopover(a *state.App, h *Host, c *ui.Context, entry *statewf.DeliveryEntry, f filechanges.ChangedFile, diffCacheKey *string, now time.Time, detailSize, captionSize float32, p theme.Palette, m locales.Messages) {
	anchor := entry.RowHandles[f.Path]
	if anchor == nil {
		return
	}
	anchorEl := c.Resolve(*anchor)
	if !anchorEl.Valid() {
		return
	}
	wantKey := f.Path + ":" + entry.Signature
	if entry.PreviewDiff == nil || *diffCacheKey != wantKey {
		entry.PreviewDiff = buildCompactDiffState(f)
		*diffCacheKey = wantKey
	}
	ds := entry.PreviewDiff
	if h.PlumeEditorTheme != nil {
		ds.Theme = h.PlumeEditorTheme(p, p.Float)
	}
	ds.Font = ui.Font{Family: a.ResolvedCodeFont(), Size: max(float32(11), a.Prefs.CodeFontSizeValue()-1.5)}
	ds.LineHeight = a.Prefs.CodeLineHeightValue()
	ds.Indicators = a.Prefs.DiffIndicators()
	ds.Wrap = a.Prefs.DiffWrapEnabled()

	popW := anchorEl.Bounds().W
	if popW <= 0 {
		popW = 480
	}

	ui.Overlay(c, func() {
		pop := ui.Column(c.Key("delivery-pop-"+entry.TurnKey)).Width(popW).MaxHeight(420).
			Radius(p.RCard).Background(p.Float).Border(1, p.LineFloat).Clip().
			AttachTo(anchorEl, ui.AnchorTopStart, ui.AnchorBottomStart).
			AttachEdgeMargin(kit.PopoverEdgeMargin).AttachedOrigin().Margin(0, 0, 6, 0)
		p.Motion(pop, kit.PopoverMotion(kit.PopoverTop))
		kit.ApplyPopoverShadow(pop, p)

		popHovered := pop.Hovered()
		if pop.OverlayShortcut(0, ui.KeyEscape) {
			if entry.PreviewFocus {
				entry.DismissedFocusPath = f.Path
			}
			entry.PreviewPath = ""
			entry.PreviewFocus = false
			return
		}
		if !popHovered && entry.HoverPath != f.Path && !entry.PreviewFocus {
			if entry.LeaveSince.IsZero() {
				entry.LeaveSince = now
			}
			elapsed := now.Sub(entry.LeaveSince)
			if elapsed >= deliveryHoverHideDelay {
				entry.PreviewPath = ""
				entry.LeaveSince = time.Time{}
				return
			}
			c.After(deliveryHoverHideDelay - elapsed)
		} else {
			entry.LeaveSince = time.Time{}
		}

		pop.Children(func() {
			ui.Row(c).Shrink(0).FillWidth().Padding(8, 12).Gap(12).AlignItems(ui.Center).
				BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Children(func() {
				buildDeliveryFileName(c, f.DisplayPath, detailSize, p)
				buildDeliveryCounts(c, p, f.Added, f.Removed, captionSize)
				if h.RequestDeliveryUndo != nil {
					tip := m.DeliveryUndoFileTip()
					if !f.CanUndo && f.UndoReason != "" {
						tip = f.UndoReason
					}
					action.IconButton(c, p, action.IconSpec{
						Key:        "delivery-pop-undo-" + entry.TurnKey,
						Icon:       icons.Undo2,
						Label:      m.DeliveryUndoButton(),
						Tooltip:    tip,
						Size:       22,
						IconSize:   14,
						Radius:     p.RBtn,
						Disabled:   entry.Undoing || !f.CanUndo,
						ShrinkZero: true,
						OnClick: func() {
							clearDeliveryHover(entry)
							h.RequestDeliveryUndo(entry.SessionID, entry.CWD, entry.TurnKey, f.DisplayPath, f.ChangeIDs)
						},
					})
				}
			})
			layout.NativeScroll(c, p, "delivery-pop-scroll-"+entry.TurnKey, nil, layout.NativeScrollOptions{
				MaxHeight:   372,
				GuardNested: true,
				TopInset:    4,
				BottomInset: 4,
			}, func() {
				editor.DiffView(c.Key("delivery-pop-diff-"+entry.TurnKey), ds).FillWidth()
			})
		})
	})
}

func buildDeliveryContextMenu(a *state.App, h *Host, c *ui.Context, cacheKey string, st *deliveryCtxMenuState, p theme.Palette, m locales.Messages) {
	overlay.ContextMenu(c, p, overlay.ContextMenuSpec{
		Key:     "delivery-ctx-" + cacheKey,
		Point:   st.Point,
		Label:   st.DisplayPath,
		OnClose: func() { st.Open = false },
		Body: func() {
			if h.OpenFilePreview != nil && !st.IsDeleted {
				kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
					Key:   "dctx-open",
					Icon:  icons.ExternalLink,
					Label: m.MdContextOpenInFiles(),
					OnClick: func() {
						st.Open = false
						h.OpenFilePreview(c, st.Path)
					},
				})
			}
			if !st.IsDeleted {
				kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
					Key:   "dctx-reveal",
					Icon:  icons.FolderOpen,
					Label: m.SettingsRevealInFinder(),
					OnClick: func() {
						st.Open = false
						mygo.Shell.ShowItemInFolder(st.Path)
					},
				})
			}
			kit.PopoverMenuSeparator(c, p)
			kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
				Key:   "dctx-copy-rel",
				Icon:  icons.Copy,
				Label: m.MdContextCopyRelPath(),
				OnClick: func() {
					st.Open = false
					c.Services().WriteClipboard(st.DisplayPath)
				},
			})
			kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
				Key:   "dctx-copy-abs",
				Icon:  icons.Copy,
				Label: m.MdContextCopyAbsPath(),
				OnClick: func() {
					st.Open = false
					c.Services().WriteClipboard(st.Path)
				},
			})
		},
	})
}

func buildCompactDiffState(f filechanges.ChangedFile) *editor.DiffState {
	oldText, newText := "", ""
	if f.Before != nil {
		oldText = *f.Before
	}
	if f.After != nil {
		newText = *f.After
	}
	oldBuf := editor.NewBuffer(oldText)
	newBuf := editor.NewBuffer(newText)
	if lang := editor.LanguageFor(filepath.Base(f.Path)); lang != nil {
		oldBuf.SetLanguage(lang)
		newBuf.SetLanguage(lang)
	}
	return &editor.DiffState{
		Old:          oldBuf,
		New:          newBuf,
		Layout:       editor.DiffUnified,
		Inline:       editor.DiffInlineWordAlt,
		ContextLines: 2,
		FitContent:   true,
	}
}

func findChangedFile(files []filechanges.ChangedFile, path string) (filechanges.ChangedFile, bool) {
	for _, f := range files {
		if f.Path == path {
			return f, true
		}
	}
	return filechanges.ChangedFile{}, false
}

// buildDeliveryFileName 按旧版 FileName 渲染「dir/」(InkMuted) +「name」(Ink) 紧密拼接的单行路径。
func buildDeliveryFileName(c *ui.Context, displayPath string, fontSize float32, p theme.Palette) {
	dir, name := splitFileDisplay(displayPath)
	ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Clip().Children(func() {
		if dir != "" {
			ui.Text(c, dir+"/").FontSize(fontSize).TextColor(p.InkMuted).SingleLine().Shrink(1).MinWidth(0)
			ui.Text(c, name).FontSize(fontSize).TextColor(p.Ink).SingleLine().Shrink(0)
		} else {
			ui.Text(c, name).FontSize(fontSize).TextColor(p.Ink).SingleLine().Shrink(1).MinWidth(0)
		}
	})
}

// buildDeliveryCounts 按旧版 Counts 渲染界面字体 + tnum 的 +added / −removed 统计。
func buildDeliveryCounts(c *ui.Context, p theme.Palette, added, removed int, fontSize float32) {
	ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(5).Children(func() {
		ui.Text(c, fmt.Sprintf("+%d", added)).FontSize(fontSize).FontFeatures("tnum").TextColor(p.Ok).SingleLine()
		ui.Text(c, fmt.Sprintf("−%d", removed)).FontSize(fontSize).FontFeatures("tnum").TextColor(p.Danger).SingleLine()
	})
}

func clearDeliveryHover(entry *statewf.DeliveryEntry) {
	if entry == nil {
		return
	}
	entry.HoverPath = ""
	entry.HoverSince = time.Time{}
	entry.LeaveSince = time.Time{}
	entry.PreviewPath = ""
	entry.PreviewFocus = false
}

func splitFileDisplay(rel string) (dir, name string) {
	slash := filepath.ToSlash(rel)
	idx := strings.LastIndex(slash, "/")
	if idx < 0 {
		return "", slash
	}
	return slash[:idx], slash[idx+1:]
}

func activePopoutPane(c *ui.Context) *state.ChatPane {
	return state.WindowPopoutPane(c)
}

func focusMainFromPopoutPane(a *state.App, popoutPane *state.ChatPane) {
	if a == nil || popoutPane == nil {
		return
	}
	if a.RT.HasDispatch() {
		a.RT.Dispatch(func() {})
	}
	if a.Host.FocusMainWindow != nil {
		a.Host.FocusMainWindow()
	}
}

func markConfirmTargetForPane(a *state.App, popoutPane *state.ChatPane, sessionID string) {
	if a == nil {
		return
	}
	if popoutPane != nil {
		a.SetConfirmTarget(popoutPane.ID, sessionID)
		return
	}
	a.SetConfirmTarget("", sessionID)
}
