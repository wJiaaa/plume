// panel_preview_media_view.go 渲染视频/纯音频播放控制条与全平台多页 PDF（WebView / 首帧降级）预览界面。
package main

import (
	"fmt"
	"path/filepath"
	"strconv"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/ui/form"
)

type mediaControlState struct {
	playing  bool
	pos      time.Duration
	dur      time.Duration
	muted    bool
	loop     bool
	rate     float64
	onToggle func()
	onSeek   func(time.Duration)
	onMute   func()
	onLoop   func()
	onRate   func(float64)
}

func (a *app) buildVideoPreviewPane(c *ui.Context, tab *panelTab, st *previewPanelState, p palette) {
	m := locales.In(c.Locale())
	vp := st.videoPlayer
	if vp == nil {
		a.buildMediaFallbackPane(c, tab, st, iconFilm, p)
		return
	}
	if vp.Playing() {
		c.After(100 * time.Millisecond)
	}
	ui.Column(c.Key(fmt.Sprintf("prev-video-wrap-%d", tab.id))).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Box(c.Key(fmt.Sprintf("prev-video-stage-%d", tab.id))).Grow(1).MinHeight(0).FillWidth().
			Background(ui.RGB(10, 10, 12)).Center().Children(func() {
			ui.Video(c, vp).Fill().Fit(ui.Contain)
			if !vp.Ready() && vp.Err() == nil {
				ui.Box(c).Absolute().Fill().Center().IgnoreInput(true).Children(func() {
					ui.Text(c, m.PreviewVideoLoading()).FontSize(12.5).TextColor(ui.RGB(210, 210, 214))
				})
			}
		})
		a.buildMediaControlBar(c, fmt.Sprintf("vctrl-%d", tab.id), mediaControlState{
			playing: vp.Playing(),
			pos:     vp.Position(),
			dur:     vp.Duration(),
			muted:   vp.Muted(),
			loop:    vp.Loop(),
			rate:    vp.Rate(),
			onToggle: func() {
				if vp.Playing() {
					vp.Pause()
				} else {
					if vp.Ended() {
						vp.Seek(0)
					}
					vp.Play()
				}
			},
			onSeek: func(d time.Duration) { vp.Seek(d) },
			onMute: func() { vp.SetMuted(!vp.Muted()) },
			onLoop: func() { vp.SetLoop(!vp.Loop()) },
			onRate: func(r float64) { vp.SetRate(r) },
		}, p)
	})
}

func (a *app) buildAudioPreviewPane(c *ui.Context, tab *panelTab, st *previewPanelState, p palette) {
	m := locales.In(c.Locale())
	ap := st.audioPlayer
	if ap == nil {
		a.buildMediaFallbackPane(c, tab, st, iconMusic, p)
		return
	}
	if ap.Playing() {
		c.After(120 * time.Millisecond)
	}
	ui.Column(c.Key(fmt.Sprintf("prev-audio-wrap-%d", tab.id))).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Column(c).Grow(1).MinHeight(0).FillWidth().Center().Padding(24).Gap(10).Children(func() {
			ui.Box(c).Size(64, 64).Radius(16).Background(p.card).Border(1, p.lineSoft).Center().Children(func() {
				ui.Icon(c, iconMusic).Size(28, 28).TextColor(p.accent)
			})
			ui.Text(c, filepath.Base(st.path)).FontSize(14).FontWeight(600).TextColor(p.ink).SingleLine()
			ui.Text(c, fmt.Sprintf("%s · %s", m.PreviewAudioTitle(), formatByteSize(st.sizeBytes))).
				FontSize(12).TextColor(p.inkFaint).FontFeatures("tnum")
		})
		a.buildMediaControlBar(c, fmt.Sprintf("actrl-%d", tab.id), mediaControlState{
			playing: ap.Playing(),
			pos:     ap.Position(),
			dur:     ap.Duration(),
			muted:   ap.Volume() <= 0.001,
			loop:    ap.Loop(),
			rate:    ap.Speed(),
			onToggle: func() {
				if ap.Playing() {
					ap.Pause()
				} else {
					if d := ap.Duration(); d > 0 && ap.Position() >= d-100*time.Millisecond {
						ap.Seek(0)
					}
					ap.Play()
				}
			},
			onSeek: func(d time.Duration) { ap.Seek(d) },
			onMute: func() {
				if ap.Volume() <= 0.001 {
					ap.SetVolume(1.0)
				} else {
					ap.SetVolume(0)
				}
			},
			onLoop: func() { ap.SetLoop(!ap.Loop()) },
			onRate: func(r float64) { ap.SetSpeed(r) },
		}, p)
	})
}

func (a *app) buildMediaControlBar(c *ui.Context, key string, ms mediaControlState, p palette) {
	m := locales.In(c.Locale())
	playIcon, playLabel := iconPlay, m.PreviewMediaPlay()
	if ms.playing {
		playIcon, playLabel = iconPause, m.PreviewMediaPause()
	}
	muteIcon, muteLabel := iconVolume2, m.PreviewMediaMute()
	if ms.muted {
		muteIcon, muteLabel = iconVolumeX, m.PreviewMediaUnmute()
	}
	rate := ms.rate
	if rate <= 0 {
		rate = 1
	}
	nextRate := 1.0
	switch {
	case rate < 1.25:
		nextRate = 1.5
	case rate < 1.75:
		nextRate = 2.0
	default:
		nextRate = 1.0
	}

	ui.Row(c.Key(key)).Shrink(0).FillWidth().Padding(8, 12).Gap(8).AlignItems(ui.Center).
		Background(p.card).BorderWidth(1, 0, 0, 0).BorderColor(p.lineSoft).Children(func() {
		a.panelHeaderIconButton(c, key+"-play", playLabel, playLabel, playIcon, p, ms.onToggle)
		ui.Text(c, formatMediaDuration(ms.pos)).FontSize(11).TextColor(p.inkMuted).FontFeatures("tnum").Shrink(0)
		maxSec := ms.dur.Seconds()
		if maxSec <= 0 {
			maxSec = 1
		}
		curSec := ms.pos.Seconds()
		if curSec > maxSec {
			curSec = maxSec
		}
		ui.Box(c).Grow(1).MinWidth(40).Children(func() {
			form.Slider(c, p.core, form.SliderSpec{
				Key:   key + "-seek",
				Label: m.MediaSeekSliderLabel(),
				Value: curSec,
				Min:   0,
				Max:   maxSec,
				OnChange: func(v float64) {
					if ms.dur > 0 {
						ms.onSeek(time.Duration(v * float64(time.Second)))
					}
				},
			}).FillWidth()
		})
		ui.Text(c, formatMediaDuration(ms.dur)).FontSize(11).TextColor(p.inkFaint).FontFeatures("tnum").Shrink(0)
		a.panelHeaderIconButton(c, key+"-mute", muteLabel, muteLabel, muteIcon, p, ms.onMute)
		rateBtn := ui.ButtonBase(c.Key(key+"-rate")).Height(24).Padding(0, 6).Radius(p.rSM).Center().
			Cursor(ui.CursorPointer).Label(m.PreviewMediaSpeed()).Tooltip(m.PreviewMediaSpeed())
		if rateBtn.Hovered() {
			rateBtn.Background(p.cardHover)
		}
		p.hover(rateBtn).Children(func() {
			ui.Text(c, strconv.FormatFloat(rate, 'f', -1, 64)+"x").FontSize(11).FontFeatures("tnum").TextColor(p.inkMuted)
		})
		rateBtn.OnClick(func() { ms.onRate(nextRate) })

		iconButton(c, p, iconButtonSpec{
			key:      key + "-loop",
			icon:     iconRepeat,
			label:    m.PreviewMediaLoop(),
			tooltip:  m.PreviewMediaLoop(),
			size:     24,
			iconSize: 13,
			radius:   p.rSM,
			active:   ms.loop,
			onClick:  ms.onLoop,
		})
	})
}

func (a *app) buildMediaFallbackPane(c *ui.Context, tab *panelTab, st *previewPanelState, ic *ui.SVG, p palette) {
	m := locales.In(c.Locale())
	panelPlaceholder(c, p, placeholderSpec{
		key:      fmt.Sprintf("prev-media-fb-%d", tab.id),
		icon:     ic,
		title:    filepath.Base(st.path),
		subtitle: m.PreviewMediaUnsupported(),
		actions: func() {
			ui.Row(c).Gap(8).Children(func() {
				a.panelActionButton(c, fmt.Sprintf("prev-mf-open-%d", tab.id), m.PreviewOpenDefault(), p, func() {
					if err := mygo.Shell.OpenPath(st.path); err != nil {
						a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
					}
				})
				a.panelActionButton(c, fmt.Sprintf("prev-mf-show-%d", tab.id), m.SettingsRevealInFinder(), p, func() {
					mygo.Shell.ShowItemInFolder(st.path)
				})
			})
		},
	})
}

func (a *app) buildPDFPreviewPane(c *ui.Context, tab *panelTab, st *previewPanelState, p palette) {
	m := locales.In(c.Locale())
	a.ensurePDFWebView(st)
	if st.pdfWebView != nil && !st.pdfWebView.IsDestroyed() {
		ui.WebView(c.Key(fmt.Sprintf("prev-pdf-wv-%d", tab.id)), st.pdfWebView).Grow(1).MinHeight(0).FillWidth()
		return
	}
	ui.Scroll(c.Key(fmt.Sprintf("prev-pdf-scroll-%d", tab.id))).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(16).Gap(12).Children(func() {
			if st.bitmap != nil {
				ui.Box(c).FillWidth().Radius(p.rBtn).Border(1, p.lineSoft).Background(p.card).Padding(8).Center().Children(func() {
					ui.Image(c, st.bitmap).MaxWidthPercent(100).Fit(ui.Contain)
				})
				ui.Text(c, m.PreviewPdfFirstPageNote()).FontSize(12).TextColor(p.inkFaint)
			} else {
				ui.Icon(c, iconFileText).Size(32, 32).TextColor(p.inkFaint)
				ui.Text(c, filepath.Base(st.path)).FontSize(14).FontWeight(500).TextColor(p.ink)
				ui.Text(c, m.PreviewPdfMeta(formatByteSize(st.sizeBytes))).FontSize(12.5).TextColor(p.inkMuted)
			}
			ui.Row(c).Gap(8).Children(func() {
				a.panelActionButton(c, fmt.Sprintf("prev-pdf-open-%d", tab.id), m.PreviewOpenDefault(), p, func() {
					if err := mygo.Shell.OpenPath(st.path); err != nil {
						a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
					}
				})
				a.panelActionButton(c, fmt.Sprintf("prev-pdf-show-%d", tab.id), m.SettingsRevealInFinder(), p, func() {
					mygo.Shell.ShowItemInFolder(st.path)
				})
			})
		})
	})
}
