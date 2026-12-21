// delivery_popover.go 通过 MyGo 原生 ui.PreviewCardBase 实现文件交付卡的 700ms 悬停 / 160ms 移出 Diff 预览弹层、右键菜单与紧凑 Diff 构建。
package cards

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/infra/locales"
	uiaction "plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

const (
	deliveryHoverOpenDelay = 700 * time.Millisecond
	deliveryHoverHideDelay = 160 * time.Millisecond
)

type deliveryHoverCtrl struct {
	c              *ui.Context
	entry          *statewf.DeliveryEntry
	openSigs       map[string]*ui.Signal[bool]
	diffCacheKey   string
	focusPath      string
	suppressedPath string
	disposed       bool
	ctxMenu        *overlay.PointMenuController[filechanges.ChangedFile]
}

func newDeliveryHoverCtrl(c *ui.Context, entry *statewf.DeliveryEntry) *deliveryHoverCtrl {
	return &deliveryHoverCtrl{
		c:        c,
		entry:    entry,
		openSigs: map[string]*ui.Signal[bool]{},
		ctxMenu:  overlay.NewPointMenuController[filechanges.ChangedFile](),
	}
}

// cancelFn 安全调用并置空一次性的定时器/回调取消函数（供同包其他交互行复用）。
func cancelFn(fn *func()) {
	if *fn != nil {
		(*fn)()
		*fn = nil
	}
}

func (d *deliveryHoverCtrl) dispose() {
	d.disposed = true
	clear(d.openSigs)
	d.diffCacheKey = ""
	d.focusPath = ""
	d.suppressedPath = ""
	// 因为 dispose 运行在 ui.OnCleanup 卸载阶段，只清理普通状态字段而不写 Signal，避免触发 OwnedWrites。
	if d.entry != nil {
		d.entry.PreviewPath = ""
		d.entry.PreviewFocus = false
		d.entry.PreviewDiff = nil
	}
}

func (d *deliveryHoverCtrl) registerRow(path string) *ui.Signal[bool] {
	initOpen := d.entry != nil && d.entry.PreviewPath == path && !d.isBlocked(path)
	openSig := ui.NewSignal(initOpen)
	d.openSigs[path] = openSig
	return openSig
}

func (d *deliveryHoverCtrl) unregisterRow(path string, sig *ui.Signal[bool]) {
	if d.openSigs[path] == sig {
		delete(d.openSigs, path)
	}
}

func (d *deliveryHoverCtrl) isBlocked(path string) bool {
	return d.disposed || d.ctxMenu.IsOpen() || (path != "" && d.suppressedPath == path)
}

func (d *deliveryHoverCtrl) trackRowHover(path string, in bool) {
	if in {
		if d.suppressedPath != "" && d.suppressedPath != path {
			d.suppressedPath = ""
		}
		return
	}
	if d.suppressedPath == path {
		d.suppressedPath = ""
	}
}

func (d *deliveryHoverCtrl) closeOthers(keepPath string) {
	for p, sig := range d.openSigs {
		if p != keepPath && sig != nil && sig.Peek() {
			sig.Set(false)
		}
	}
}

func (d *deliveryHoverCtrl) clear() {
	d.focusPath = ""
	if d.entry != nil {
		d.entry.PreviewPath = ""
		d.entry.PreviewFocus = false
	}
	for _, sig := range d.openSigs {
		if sig != nil && sig.Peek() {
			sig.Set(false)
		}
	}
}

func (d *deliveryHoverCtrl) suppressAndClear(path string) {
	d.suppressedPath = path
	d.clear()
}

func (d *deliveryHoverCtrl) onRowOpenChanged(path string, openSig *ui.Signal[bool], on bool) {
	if on {
		if d.isBlocked(path) {
			openSig.Set(false)
			return
		}
		if d.entry != nil {
			d.entry.PreviewPath = path
			if d.focusPath != path {
				d.focusPath = ""
				d.entry.PreviewFocus = false
			}
		}
		d.closeOthers(path)
		return
	}
	if d.entry != nil && d.entry.PreviewPath == path {
		d.entry.PreviewPath = ""
		d.entry.PreviewFocus = false
	}
	if d.focusPath == path {
		d.focusPath = ""
	}
}

func (d *deliveryHoverCtrl) setRowFocus(path string, openSig *ui.Signal[bool], in, visible bool) {
	if d.disposed || d.entry == nil {
		return
	}
	if in {
		if !visible || d.ctxMenu.IsOpen() || path == d.entry.DismissedFocusPath {
			return
		}
		d.entry.DismissedFocusPath = ""
		d.suppressedPath = ""
		d.focusPath = path
		d.entry.PreviewFocus = true
		d.entry.PreviewPath = path
		d.closeOthers(path)
		openSig.Set(true)
		return
	}
	if d.entry.DismissedFocusPath == path {
		d.entry.DismissedFocusPath = ""
	}
	if d.focusPath == path {
		d.focusPath = ""
		d.entry.PreviewFocus = false
	}
}

func (d *deliveryHoverCtrl) dismissEscape(path string, openSig *ui.Signal[bool]) {
	if d.entry != nil {
		if d.entry.PreviewFocus {
			d.entry.DismissedFocusPath = path
		}
		d.entry.PreviewPath = ""
		d.entry.PreviewFocus = false
	}
	d.focusPath = ""
	if openSig != nil {
		openSig.Set(false)
	}
}

func attachDeliveryPreviewCard(
	ctx *deliveryCardCtx,
	row ui.Element,
	idx int,
	f filechanges.ChangedFile,
	openSig *ui.Signal[bool],
) {
	ctrl := ctx.ctrl
	// 因为 ui.Watch 挂载期会同步触发首帧，所以用 firstOpen 跳过以免初始化阶段重复写状态或关闭其它预览卡。
	firstOpen := true
	ui.Watch(openSig.Get, func(on, _ bool) {
		if firstOpen {
			firstOpen = false
			return
		}
		ctrl.onRowOpenChanged(f.Path, openSig, on)
	})

	row.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods == 0 && k.Key == ui.KeyEscape && openSig.Peek() {
			ctrl.dismissEscape(f.Path, openSig)
			return true
		}
		return false
	})

	ui.PreviewCardBase(row, func(panel ui.Element) {
		if ctrl.isBlocked(f.Path) {
			return
		}
		// 因为 PreviewCardBase 回调在弹层展开时延迟执行，所以通过 ctx.inScope 重入挂载期的局部 theme.With 作用域。
		ctx.inScope(func() {
			buildDeliveryDiffPopoverPanel(ctx, panel, row, idx, f, openSig)
		})
	}, ui.PreviewCardOptions{
		Placement: ui.Placement{
			Side:       ui.SideTop,
			Align:      s.Start,
			Offset:     6,
			EdgeMargin: overlay.PopoverEdgeMargin,
		},
		Delay:      deliveryHoverOpenDelay,
		CloseDelay: deliveryHoverHideDelay,
		Open:       openSig,
	})
}

func prepareDeliveryDiffPayload(
	ctx *deliveryCardCtx,
	idx int,
	f filechanges.ChangedFile,
	curP theme.Palette,
) (ds, mountedDS *editor.DiffState, imgDiff *statewf.ReviewImageDiff) {
	entry := ctx.entry
	wantKey := f.Path + ":" + entry.Signature
	if f.IsImage {
		if entry.PreviewImages == nil {
			entry.PreviewImages = map[string]*statewf.ReviewImageDiff{}
		}
		imgDiff = entry.PreviewImages[wantKey]
		if imgDiff == nil {
			oldBmp, oldW, oldH := kit.DecodeDiffImageBitmap(f.BeforeBytes)
			newBmp, newW, newH := kit.DecodeDiffImageBitmap(f.AfterBytes)
			imgDiff = &statewf.ReviewImageDiff{
				OldBmp:       oldBmp,
				OldW:         oldW,
				OldH:         oldH,
				OldSizeBytes: int64(len(f.BeforeBytes)),
				NewBmp:       newBmp,
				NewW:         newW,
				NewH:         newH,
				NewSizeBytes: int64(len(f.AfterBytes)),
			}
			entry.PreviewImages[wantKey] = imgDiff
		}
		return nil, nil, imgDiff
	}

	if entry.PreviewDiff == nil || ctx.ctrl.diffCacheKey != wantKey {
		entry.PreviewDiff = buildCompactDiffState(f)
		ctx.ctrl.diffCacheKey = wantKey
	}
	ds = entry.PreviewDiff
	if ctx.host.PlumeEditorTheme != nil {
		ds.Theme = ctx.host.PlumeEditorTheme(curP, curP.Float)
	}
	ds.Font = editor.Font{
		Family: ctx.resolvedCodeFont(),
		Size:   max(float32(11), ctx.prefs.CodeFontSizeValue()-1.5),
	}
	ds.LineHeight = ctx.prefs.CodeLineHeightValue()
	ds.Indicators = ctx.prefs.DiffIndicators()
	ds.Wrap = ctx.prefs.DiffWrapEnabled()

	paneID := ""
	if pp := ctx.windowPopoutPane(); pp != nil {
		paneID = pp.ID
	} else if curWin := ctx.currentWindow(); curWin != nil && curWin.RenderPane != nil {
		paneID = curWin.RenderPane.ID
	}
	mountedDS = kit.AcquireDiffState(fmt.Sprintf("delivery-pop-%s-%s-%d", paneID, entry.TurnKey, idx), ds)
	return ds, mountedDS, nil
}

func appendDeliveryMotionAttr(attrs []s.Attr, spec motion.Spec, reducedFn func() bool, dynamic bool) []s.Attr {
	if dynamic {
		return append(attrs, s.Dynamic(func() s.Attr {
			if reducedFn() {
				return ui.Animate(nil)
			}
			return theme.MotionAttr(spec)
		}))
	}
	if !ui.Untrack(reducedFn) {
		return append(attrs, theme.MotionAttr(spec))
	}
	return attrs
}

func buildDeliveryDiffPopoverPanel(
	ctx *deliveryCardCtx,
	panel ui.Element,
	row ui.Element,
	idx int,
	f filechanges.ChangedFile,
	openSig *ui.Signal[bool],
) {
	winSize := ui.Current().Size()
	pal := ctx.pal
	curP := pal.Peek()
	entry := ctx.entry
	popKey := fmt.Sprintf("delivery-pop-%s-%d", entry.TurnKey, idx)
	ds, mountedDS, imgDiff := prepareDeliveryDiffPayload(ctx, idx, f, curP)

	// PreviewCardBase 默认对面板标记 AccessHidden(true)；交付 Diff 预览卡包含可点击的撤销按钮，须恢复无障碍树可见。
	panel.AccessHidden(false)
	panel.OverlayShortcut(0, ui.KeyEscape, func() { ctx.ctrl.dismissEscape(f.Path, openSig) })

	enterSpec := motion.OverlayMenu(motion.AnchorTop)
	enterSpec.HasBase = false
	enterSpec.HasExit = false
	enterSpec.Exit = s.Attr{}
	enterSpec.Transition.ExitDuration = -1

	ox, oy := motion.AnchorOriginAligned(motion.AnchorTop, 0)
	exitSpec := motion.OverlayMenu(motion.AnchorTop)
	exitSpec.Base = s.Origin(ox, oy)
	exitSpec.HasBase = true
	exitSpec.HasEnter = false
	exitSpec.Enter = s.Attr{}
	exitSpec.Transition.Animation = ui.Animation{
		Duration: exitSpec.Transition.ExitDuration,
		Ease:     exitSpec.Transition.ExitEase,
	}
	exitSpec.Exit = s.Of(s.Origin(ox, oy), s.Scale(motion.OverlayMenuScaleOut), s.Opacity(0))

	anchorW := ui.Untrack(row.Bounds).W
	if anchorW <= 0 {
		anchorW = 480
	}
	widthFn := func() s.Length {
		availW := max(float32(160), winSize.Get().Width-overlay.PopoverEdgeMargin*2)
		return s.Px(min(anchorW, availW))
	}
	maxHFn := func() s.Length {
		availH := max(float32(120), winSize.Get().Height-overlay.PopoverEdgeMargin*2)
		return s.Px(min(float32(420), availH))
	}

	// 三层零 ClipMask 结构：panel 承接入场，motionWrap 承接退场（保留完整卡片零空壳），pop 承载圆角描边阴影与内容。
	_, isStaticScope := theme.Scoped()
	dynamicMotion := !isStaticScope && theme.IsBound()
	panelAttrs := appendDeliveryMotionAttr(
		[]s.Attr{s.Direction(s.Vertical), s.Align(s.Stretch), s.Overflow(s.Visible)},
		enterSpec, ctx.readRed, dynamicMotion,
	)
	wrapAttrs := appendDeliveryMotionAttr(
		[]s.Attr{
			s.Direction(s.Vertical), s.Align(s.Stretch), s.Shrink(1), s.MinHeight(0),
			s.Overflow(s.Visible), s.Width(widthFn), s.MaxHeight(maxHFn),
		},
		exitSpec, ctx.readRed, dynamicMotion,
	)

	panel.Key(popKey + "-layer").Style(panelAttrs...)
	motionWrap := ui.Column().Key(popKey + "-motion").Style(wrapAttrs...)
	motionWrap.Children(func() {
		pop := ui.Column().Key(popKey).Style(
			s.Width(s.Fill), s.Shrink(1), s.MinHeight(0), s.MaxHeight(maxHFn),
			s.BorderWidth(1), s.Overflow(s.Clip),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				return s.Of(
					s.Radius(cur.RCard),
					s.Background(cur.Float),
					s.BorderColor(cur.LineFloat),
					theme.PopoverShadowAttr(cur.DarkMix),
				)
			}),
		)
		pop.Children(func() {
			ui.Row().Style(
				s.Shrink(0), s.Width(s.Fill), s.Padding(8, 12), s.Gap(12), s.Align(s.Center),
				s.BorderWidth(0, 0, 1, 0), s.BorderColor(palLineSoft(pal)),
			).Children(func() {
				buildDeliveryFileName(pal, f.DisplayPath, ctx.detailSize)
				buildDeliveryCounts(pal, f.Added, f.Removed, ctx.captionSize)
				if ctx.host.RequestDeliveryUndo != nil {
					tipFn := func() string {
						if !f.CanUndo && f.UndoReason != "" {
							return f.UndoReason
						}
						return locales.DeliveryUndoFileTip()
					}
					uiaction.IconButton(uiaction.IconSpec{
						Key:      popKey + "-undo",
						Icon:     icons.Undo2,
						Label:    locales.DeliveryUndoButton,
						Tooltip:  tipFn,
						Size:     22,
						IconSize: 14,
						Radius:   curP.RBtn,
						Disabled: func() bool { return entry.Undoing || !f.CanUndo },
						OnClick: func() {
							ctx.ctrl.clear()
							ctx.host.RequestDeliveryUndo(entry.SessionID, entry.CWD, entry.TurnKey, f.DisplayPath, f.ChangeIDs)
						},
					})
				}
			})
			layout.NativeScroll(popKey+"-scroll", nil, layout.NativeScrollOptions{
				MaxHeight: 372, GuardNested: true, TopInset: 4, BottomInset: func() float32 { return 4 },
			}, func() {
				if f.IsImage && imgDiff != nil {
					buildDeliveryImagePreview(popKey, f, imgDiff)
					return
				}
				diffEl := kit.DiffView(mountedDS).Key(popKey + "-diff").Style(s.Width(s.Fill))
				if ctx.host.PlumeEditorTheme != nil {
					firstThemeSync := true
					theme.WatchOn(pal, func(next, _ theme.Palette) {
						if firstThemeSync {
							firstThemeSync = false
							return
						}
						nextTheme := ctx.host.PlumeEditorTheme(next, next.Float)
						ds.Theme = nextTheme
						mountedDS.Theme = nextTheme
						mountedDS.Refresh()
						kit.SyncDiffClones(ds)
						diffEl.Repaint()
					})
				}
			})
		})
	})
}

func attachDeliveryRowContextMenu(ctx *deliveryCardCtx, row ui.Element, f filechanges.ChangedFile) {
	ctrl := ctx.ctrl
	openAt := func(pt ui.Point) {
		ctrl.suppressAndClear(f.Path)
		ctrl.ctxMenu.Open(pt, f.DisplayPath, f)
	}
	overlay.BindRightClick(row, openAt)
	row.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods == ui.Shift && k.Key == ui.KeyF10 {
			openAt(ui.Untrack(row.Bounds).Center())
			return true
		}
		return false
	})
}

func mountDeliveryRowContextMenu(ctx *deliveryCardCtx) {
	h := ctx.host
	ctrl := ctx.ctrl
	c := ctrl.c
	ctrl.ctxMenu.Host("delivery-ctx-"+ctx.cacheKey, overlay.PopoverWidthCompact, func(f filechanges.ChangedFile, closeMenu func()) {
		m := ui.Untrack(ctx.readMsgs)
		add := func(key, title string, run func()) {
			overlay.MenuItem(overlay.MenuItemSpec{
				Key:   key,
				Title: title,
				OnClick: func() {
					closeMenu()
					run()
				},
			})
		}
		ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
			if !f.IsDeleted {
				if h.OpenFilePreview != nil {
					add("open-preview", m.MdContextOpenInFiles(), func() {
						h.OpenFilePreview(f.Path)
					})
				}
				add("reveal", m.SettingsRevealInFinder(), func() {
					mygo.Shell.ShowItemInFolder(f.Path)
				})
				overlay.MenuSeparator()
			}
			add("copy-rel", m.MdContextCopyRelPath(), func() {
				c.WriteClipboard(f.DisplayPath)
			})
			add("copy-abs", m.MdContextCopyAbsPath(), func() {
				c.WriteClipboard(f.Path)
			})
		})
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
	oldBuf, newBuf := editor.NewBuffer(oldText), editor.NewBuffer(newText)
	if lang := editor.LanguageFor(filepath.Base(f.Path)); lang != nil {
		oldBuf.SetLanguage(lang)
		newBuf.SetLanguage(lang)
	}
	return &editor.DiffState{
		Old: oldBuf, New: newBuf, Layout: editor.DiffUnified,
		Inline: editor.DiffInlineWordAlt, ContextLines: 2, FitContent: true,
	}
}

func buildDeliveryImagePreview(turnKey string, f filechanges.ChangedFile, img *statewf.ReviewImageDiff) {
	c, pal := ui.Current(), theme.Reader()
	ui.DynamicOn(c.Locale, func(loc string) {
		lm := locales.In(loc)
		if img.OldBmp == nil && img.NewBmp == nil {
			sz := max(img.OldSizeBytes, img.NewSizeBytes)
			msg := lm.GitDiffBinary()
			if sz > 0 {
				msg = lm.GitDiffBinarySized(kit.FormatByteSize(sz))
			}
			ui.Box().Key("delivery-pop-img-bin-"+turnKey).Style(s.Width(s.Fill), s.Padding(12)).Children(func() {
				ui.Text(msg).Style(s.FontSize(theme.FontCaption), s.TextColor(palMuted(pal)))
			})
			return
		}
		renderPane := func(key, label string, bmp *ui.Bitmap, w, h int, bytes int64) {
			ui.Column().Key(key).Style(
				s.Grow(1), s.MinWidth(0), s.Gap(6), s.Padding(8), s.BorderWidth(1),
				theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
					return s.Of(s.Radius(cur.RBtn), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
				}),
			).Children(func() {
				meta := ""
				if w > 0 && h > 0 {
					meta = fmt.Sprintf("%d×%d", w, h)
				}
				if bytes > 0 {
					if meta != "" {
						meta += " · "
					}
					meta += kit.FormatByteSize(bytes)
				}
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
					ui.Text(label).Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(palInk(pal)))
					if meta != "" {
						ui.Text(meta).Style(s.FontSize(theme.FontLabel), s.TextColor(palMuted(pal)))
					}
				})
				if bmp != nil {
					src := bmp
					ui.Box().Style(s.Width(s.Fill), s.MaxHeight(220), s.Align(s.Center), s.Justify(s.Center), s.Overflow(s.Clip)).Children(func() {
						ui.Image(func() ui.ImageSource { return src }).Fit(ui.Contain).Style(s.MaxWidth(s.Fill), s.MaxHeight(216))
					})
				} else {
					ui.Text(lm.GitP8ImageEmpty()).Style(s.FontSize(theme.FontCaption), s.TextColor(palMuted(pal)))
				}
			})
		}
		ui.Row().Key("delivery-pop-img-"+turnKey).Style(s.Width(s.Fill), s.Padding(8, 12), s.Gap(10), s.Align(s.Stretch)).Children(func() {
			if !f.IsNew {
				renderPane("delivery-pop-img-old-"+turnKey, lm.GitP8ImageBefore(), img.OldBmp, img.OldW, img.OldH, img.OldSizeBytes)
			}
			if !f.IsDeleted {
				renderPane("delivery-pop-img-new-"+turnKey, lm.GitP8ImageAfter(), img.NewBmp, img.NewW, img.NewH, img.NewSizeBytes)
			}
		})
	})
}

// buildDeliveryFileName 渲染「dir/」(InkMuted) +「name」(Ink) 紧密拼接的单行路径，
// 由调用方透传响应式色板 Reader，避免懒挂载折叠子树脱出局部 theme.With 作用域。
func buildDeliveryFileName(pal ui.Reader[theme.Palette], displayPath string, fontSize float32) {
	dir, name := splitFileDisplay(displayPath)
	ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Overflow(s.Clip)).Children(func() {
		if dir != "" {
			ui.Text(dir+"/").Style(s.FontSize(fontSize), s.TextColor(palMuted(pal)), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
			ui.Text(name).Style(s.FontSize(fontSize), s.TextColor(palInk(pal)), s.SingleLine(true), s.Shrink(0))
		} else {
			ui.Text(name).Style(s.FontSize(fontSize), s.TextColor(palInk(pal)), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
		}
	})
}

// buildDeliveryCounts 渲染界面字体 + tnum 的 +added / −removed 统计，显式沿用调用方色板 Reader，
// 并与工具胶囊保持一致：仅在数值大于 0 时显示，省略 0 值噪声。
func buildDeliveryCounts(pal ui.Reader[theme.Palette], added, removed int, fontSize float32) {
	if added <= 0 && removed <= 0 {
		return
	}
	ui.Row().Style(s.Shrink(0), s.Align(s.Center), s.Gap(5)).Children(func() {
		if added > 0 {
			ui.Text(fmt.Sprintf("+%d", added)).Style(s.FontSize(fontSize), s.FontFeatures("tnum"), s.TextColor(palOk(pal)), s.SingleLine(true))
		}
		if removed > 0 {
			ui.Text(fmt.Sprintf("−%d", removed)).Style(s.FontSize(fontSize), s.FontFeatures("tnum"), s.TextColor(palDanger(pal)), s.SingleLine(true))
		}
	})
}

func splitFileDisplay(rel string) (dir, name string) {
	slash := filepath.ToSlash(rel)
	if idx := strings.LastIndex(slash, "/"); idx >= 0 {
		return slash[:idx], slash[idx+1:]
	}
	return "", slash
}

func BuildFloatingTodoCard(a *state.App, h *Host, view *state.SessionView, colWidth, colHeight float32) {
	BuildFloatingTodoCardLive(a, h, view, func() float32 { return colWidth }, func() float32 { return colHeight })
}

func BuildInlineTodoCard(a *state.App, h *Host, view *state.SessionView, colWidth float32) {
	BuildInlineTodoCardLive(a, h, view, func() float32 { return colWidth }, nil)
}
