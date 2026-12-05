// delivery_popover.go 实现文件交付卡的 700ms 悬停 Diff 预览弹层、右键菜单与紧凑 Diff 构建。
package cards

import (
	"path/filepath"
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
	"plume/internal/ui/molecules/diffstream"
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

func buildDeliveryDiffPopover(a *state.App, c *ui.Context, entry *statewf.DeliveryEntry, f filechanges.ChangedFile, diffCacheKey *string, now time.Time, p theme.Palette, m locales.Messages) {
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
	if a.Bus.PlumeEditorTheme != nil {
		ds.Theme = a.Bus.PlumeEditorTheme(p, p.Float)
	}
	ds.Font = ui.Font{Family: a.ResolvedCodeFont(), Size: max(float32(11), a.Prefs.CodeFontSizeValue()-1.5)}
	ds.LineHeight = a.Prefs.CodeLineHeightValue()
	ds.Indicators = a.Prefs.DiffIndicators()
	ds.Wrap = a.Prefs.DiffWrapEnabled()

	ui.Overlay(c, func() {
		pop := ui.Column(c.Key("delivery-pop-"+entry.TurnKey)).Width(480).MaxHeight(360).
			Radius(p.RCard).Background(p.Float).Border(1, p.LineFloat).Clip().
			AttachTo(anchorEl, ui.AnchorTopEnd, ui.AnchorTopStart).
			AttachEdgeMargin(kit.PopoverEdgeMargin).AttachedOrigin().Margin(0, 0, 0, 8)
		p.Motion(pop, kit.PopoverMotion(kit.PopoverRight))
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
			ui.Row(c).Shrink(0).FillWidth().Height(32).Padding(0, 8, 0, 10).Gap(6).AlignItems(ui.Center).
				BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Children(func() {
				ui.Text(c, f.DisplayPath).FontSize(12).FontWeight(500).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
				diffstream.StatRow(c, p, f.Added, f.Removed, false)
				if f.CanUndo && a.Bus.RequestDeliveryUndo != nil {
					action.IconButton(c, p, action.IconSpec{
						Key:        "delivery-pop-undo-" + entry.TurnKey,
						Icon:       icons.Undo,
						Label:      m.DeliveryUndoButton(),
						Tooltip:    m.DeliveryUndoFileTip(),
						Size:       22,
						IconSize:   12,
						Radius:     p.RBtn,
						Disabled:   entry.Undoing,
						ShrinkZero: true,
						OnClick: func() {
							entry.PreviewPath = ""
							a.Bus.RequestDeliveryUndo(entry.SessionID, entry.CWD, entry.TurnKey, f.DisplayPath, f.ChangeIDs)
						},
					})
				}
			})
			layout.NativeScroll(c, p, "delivery-pop-scroll-"+entry.TurnKey, nil, layout.NativeScrollOptions{
				MaxHeight:   318,
				GuardNested: true,
				TopInset:    4,
				BottomInset: 4,
			}, func() {
				editor.DiffView(c.Key("delivery-pop-diff-"+entry.TurnKey), ds).FillWidth()
			})
		})
	})
}

func buildDeliveryContextMenu(a *state.App, c *ui.Context, cacheKey string, st *deliveryCtxMenuState, p theme.Palette, m locales.Messages) {
	overlay.ContextMenu(c, p, overlay.ContextMenuSpec{
		Key:     "delivery-ctx-" + cacheKey,
		Point:   st.Point,
		Label:   st.DisplayPath,
		OnClose: func() { st.Open = false },
		Body: func() {
			if a.Bus.OpenFilePreview != nil && !st.IsDeleted {
				kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
					Key:   "dctx-open",
					Icon:  icons.ExternalLink,
					Label: m.MdContextOpenInFiles(),
					OnClick: func() {
						st.Open = false
						a.Bus.OpenFilePreview(c, st.Path)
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
