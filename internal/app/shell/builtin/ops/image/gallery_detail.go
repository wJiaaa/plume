// gallery_detail.go 实现画廊全页作品详情舞台与右侧可拖拽调宽（窄屏折叠到底部）信息栏：
// 对齐旧版 Electron GalleryDetail.tsx：Esc/←/→ 键控、双层缩略图+原图无缝大图舞台、
// 4 分区信息栏（会话与操作 / 生成链路 / 提示词复制 / 参数）与底部改图条。
package image

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/image"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) buildGalleryDetail(
	pal theme.Palette,
	m locales.Messages,
	entry domain.GalleryEntry,
	idx domain.GalleryIndex,
	shownMemo *ui.Memo[*[]domain.GalleryEntry],
	narrow bool,
	viewDims func() (float32, float32),
	reduced bool,
	leaving bool,
) {
	step := func(delta int) {
		if leaving {
			return
		}
		order := *shownMemo.Peek()
		at := -1
		for i, item := range order {
			if item.Record.MediaPath == entry.Record.MediaPath {
				at = i
				break
			}
		}
		if at < 0 || len(order) < 2 {
			return
		}
		p.openGalleryMedia(order[(at+delta+len(order))%len(order)].Record.MediaPath)
	}
	c := ui.Current()
	closeAnimated := func() {
		if leaving {
			return
		}
		p.closeGalleryDetailAnimated(entry, c.Now(), pal.RBtn, pal.RCard, p.reduceMotion())
	}
	canHandleNav := func() bool {
		if leaving || (p.editEl.Valid() && ui.Untrack(p.editEl.Focused)) {
			return false
		}
		if p.app != nil && p.app.Overlays.Lightbox != nil {
			return false
		}
		if p.shellHost.HasAnnotateOpen != nil && p.shellHost.HasAnnotateOpen() {
			return false
		}
		return true
	}

	var detail ui.Element
	detail = ui.Box().Key("gallery-detail").Ref(&detail).Style(
		s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
		s.ZIndex(30),
	)
	detail.Draw(func(painter *ui.Painter, r ui.Rect) {
		p.paintGalleryBackdrop(painter, r, pal)
	})
	if leaving {
		detail.IgnoreInput(true).AccessHidden(true)
	} else {
		detail.OnClick(func() {}) // 阻断点击穿透到底层相册
		ui.Shortcut(0, ui.KeyEscape, func() {
			if canHandleNav() {
				closeAnimated()
			}
		})
		ui.Shortcut(0, ui.KeyLeft, func() {
			if canHandleNav() {
				step(-1)
			}
		})
		ui.Shortcut(0, ui.KeyRight, func() {
			if canHandleNav() {
				step(1)
			}
		})
	}

	availDims := func() (float32, float32) {
		w, h := viewDims()
		if w <= 0 {
			w = max(float32(960), detail.Bounds().W)
		}
		if h <= 0 {
			h = max(float32(640), detail.Bounds().H)
		}
		return w, h
	}
	initW := ui.Untrack(func() float32 { w, _ := availDims(); return w })
	curPanelW, panelMaxW := p.resolvedPanelWidth(initW)

	detail.Children(func() {
		persistWidth := func() { _ = p.Store().SetPanelWidth(p.panelWidth) }
		if !leaving && !narrow {
			layout.EdgeResizer(&p.panelResizer, layout.EdgeResizerSpec{
				Key:          "gallery-panel-resizer",
				Label:        m.GalleryResizePanel(),
				Enabled:      true,
				CurWidth:     curPanelW,
				MinWidth:     galleryPanelMinW,
				MaxWidth:     panelMaxW,
				DefaultWidth: galleryPanelDefaultW,
				Width:        p.panelWidthSig,
				PrefWidth:    &p.panelWidth,
				InvertDelta:  true,
				LeftX: func(w float32) float32 {
					avW, _ := availDims()
					return avW - w - 4
				},
				Recompute: func() float32 {
					avW := ui.Untrack(func() float32 { w, _ := availDims(); return w })
					cur, _ := p.resolvedPanelWidth(avW)
					return cur
				},
				OnReset:  persistWidth,
				OnCommit: persistWidth,
			})
		} else {
			p.panelResizer.Finish(persistWidth)
		}

		var body ui.Element
		if narrow {
			body = ui.Column().Key("gallery-detail-layout").Style(
				s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch),
			)
		} else {
			body = ui.Row().Key("gallery-detail-layout").Style(
				s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch),
			)
		}
		body.Children(func() {
			p.buildGalleryDetailMain(pal, m, entry, shownMemo, step, closeAnimated, narrow, availDims, reduced, leaving)
			p.buildGalleryDetailPanel(pal, m, entry, idx, narrow, availDims, reduced, leaving)
		})

		p.buildGalleryFlightLayer(entry.Record.MediaPath)
	})

	if p.pendingDetailBack {
		p.pendingDetailBack = false
		c := ui.Current()
		cancel := c.After(0, func() {
			if p.detailBackEl.Valid() {
				p.detailBackEl.Focus()
			}
		})
		ui.OnCleanup(cancel)
	}
}

func (p *Plugin) buildGalleryDetailMain(
	pal theme.Palette,
	m locales.Messages,
	entry domain.GalleryEntry,
	shownMemo *ui.Memo[*[]domain.GalleryEntry],
	step func(int),
	onClose func(),
	narrow bool,
	availDims func() (float32, float32),
	reduced bool,
	leaving bool,
) {
	mainAttrs := []s.Attr{s.Grow(1), s.MinWidth(0), s.MinHeight(0)}
	if narrow {
		mainAttrs = append(mainAttrs, s.Width(s.Fill))
	} else {
		mainAttrs = append(mainAttrs, s.Height(s.Fill))
	}
	ui.Column().Key("gallery-detail-main").Style(mainAttrs...).Children(func() {
		p.buildGalleryDetailTopBar(pal, m, entry.Record.MediaPath, shownMemo, step, onClose, leaving)
		p.buildGalleryDetailStage(pal, m, entry, narrow, availDims, leaving)

		editPad := s.Padding(16, 32, 24, 32)
		if narrow {
			editPad = s.Padding(12)
		}
		editRow := ui.Column().Key("gallery-edit-row").Style(
			s.Width(s.Fill), s.Align(s.Center), s.NoShrink(true), editPad, p.galleryChromeAttr(),
		)
		if leaving {
			editRow.IgnoreInput(true).AccessHidden(true)
		}
		editRow.Children(func() {
			p.buildGalleryEditBar(pal, m, entry, reduced)
		})
	})
}

func (p *Plugin) buildGalleryDetailTopBar(
	pal theme.Palette,
	m locales.Messages,
	curMedia string,
	shownMemo *ui.Memo[*[]domain.GalleryEntry],
	step func(int),
	onClose func(),
	leaving bool,
) {
	bar := ui.Row().Key("gallery-detail-bar").Style(
		s.Width(s.Fill), s.Height(44), s.NoShrink(true),
		s.Padding(0, 14), s.Align(s.Center), s.Gap(4), p.galleryChromeAttr(),
	)
	if leaving {
		bar.IgnoreInput(true).AccessHidden(true)
	}
	bar.Children(func() {
		action.IconButton(pal, action.IconSpec{
			Key: "gallery-detail-back", Icon: icons.ArrowLeft, Label: m.GalleryCloseDetail(),
			NoTooltip: true, Size: theme.HeightMD, IconSize: 16, Tone: action.IconToneMuted,
			Ref: &p.detailBackEl, OnClick: onClose,
		})
		ui.Spacer()
		posMemo := ui.NewMemo(func() [2]int {
			order := *shownMemo.Get()
			at := -1
			for i, item := range order {
				if item.Record.MediaPath == curMedia {
					at = i
					break
				}
			}
			return [2]int{at, len(order)}
		})
		ui.Show(func() bool {
			pos := posMemo.Get()
			return pos[0] >= 0 && pos[1] > 1
		}, func() {
			ui.Row().Key("gallery-detail-steps").Style(s.Align(s.Center), s.Gap(4)).Children(func() {
				ui.Text(func() string {
					pos := posMemo.Get()
					return fmt.Sprintf("%d / %d", pos[0]+1, pos[1])
				}).Style(
					s.Margin(0, 4, 0, 0), s.FontSize(theme.FontCaption),
					s.TextColor(pal.InkFaint), s.FontFeatures("tnum"), s.SingleLine(true),
				)
				action.IconButton(pal, action.IconSpec{
					Key: "gallery-detail-prev", Icon: icons.ChevronLeft, Label: m.GalleryPrevious(),
					Size: theme.HeightMD, IconSize: 16, Tone: action.IconToneMuted, OnClick: func() { step(-1) },
				})
				action.IconButton(pal, action.IconSpec{
					Key: "gallery-detail-next", Icon: icons.Chevron, Label: m.GalleryNext(),
					Size: theme.HeightMD, IconSize: 16, Tone: action.IconToneMuted, OnClick: func() { step(1) },
				})
			})
		})
	})
}

func (p *Plugin) buildGalleryDetailStage(
	pal theme.Palette,
	m locales.Messages,
	entry domain.GalleryEntry,
	narrow bool,
	availDims func() (float32, float32),
	leaving bool,
) {
	var stage ui.Element
	stage = ui.Box().Key("gallery-detail-stage").Ref(&stage).Style(
		s.Grow(1), s.Width(s.Fill), s.MinHeight(0),
		s.Align(s.Center), s.Justify(s.Center),
	)
	stageSize := stage.Size()

	padX := float32(40)
	if narrow {
		padX = 16
	}
	aspect := float32(1.0)
	if entry.IsDrawn() {
		aspect = domain.AspectOf(entry.Record.Width, entry.Record.Height, entry.Record.AspectRatio)
	} else if entry.Record.Width > 0 && entry.Record.Height > 0 {
		aspect = domain.AspectOf(entry.Record.Width, entry.Record.Height, "")
	}

	boxDims := ui.NewMemo(func() [2]float32 {
		availW, availH := availDims()
		panelW := p.panelWidthSig.Get()
		estW := availW
		if !narrow {
			estW = max(float32(0), availW-panelW)
		}
		estH := stageSize.Get().Height
		if estH <= 0 {
			if narrow {
				estH = max(float32(120), availH-max(float32(180), availH*0.46)-44-68)
			} else {
				estH = max(float32(120), availH-44-84)
			}
		}
		bw, bh := containStageBox(max(float32(0), estW-2*padX), max(float32(0), estH-24), aspect, entry.Record.Width)
		return [2]float32{bw, bh}
	})

	stage.Children(func() {
		ui.Show(func() bool {
			d := boxDims.Get()
			return d[0] > 0 && d[1] > 0
		}, func() {
			c := ui.Current()
			hideStatic := func() bool {
				_ = p.motionRev.Get()
				return leaving || p.detailMotion.flyingOpen() || anim.LightboxOwnsSource(c, entry.Record.MediaPath)
			}
			var frame ui.Element
			frame = ui.ButtonBase().Key("gallery-stage-frame-"+entry.Record.MediaPath).Ref(&frame).
				Label(m.GalleryZoom()).
				Style(
					s.Width(func() s.Length { return s.Px(boxDims.Get()[0]) }),
					s.Height(func() s.Length { return s.Px(boxDims.Get()[1]) }),
					s.Radius(pal.RCard), s.Overflow(s.Clip), s.Cursor(s.CursorZoomIn),
					s.Background(func() s.Color {
						if hideStatic() {
							return s.Transparent
						}
						return pal.Card
					}),
				)
			if !leaving {
				frame.Draw(func(_ *ui.Painter, r ui.Rect) {
					p.detailMotion.stageRect = r
					if p.detailMotion.flyingOpen() {
						p.detailMotion.track.SetTarget(r, pal.RCard)
					}
				})
			}
			frame.Children(func() {
				ui.Show(func() bool { return !hideStatic() }, func() {
					thumbBmp, _ := p.thumbBitmapState(entry.Record.MediaPath, galleryTileThumb)
					fullBmp, _ := p.fullBitmapState(entry.Record.MediaPath)
					if thumbBmp != nil {
						ui.Image(thumbBmp).Fit(ui.Cover).Style(
							s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
						)
					}
					if fullBmp != nil {
						ui.Image(fullBmp).Fit(ui.Cover).Style(
							s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
						)
					}
					if thumbBmp == nil && fullBmp == nil {
						ui.Box().Style(
							s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
							s.Align(s.Center), s.Justify(s.Center),
						).Children(func() {
							ui.Icon(icons.Images).Style(s.Width(28), s.Height(28), s.TextColor(pal.InkFaint))
						})
					}
				})
			})
			if !leaving {
				frame.OnClick(func() {
					rect := frame.Bounds()
					if rect.W <= 0 || rect.H <= 0 {
						rect = p.detailMotion.stageRect
					}
					p.openGalleryLightboxFrom(entry, rect, pal.RCard)
				})
			}
		})
	})
}
