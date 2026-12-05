// panel_preview_media_view.go 渲染视频/纯音频播放控制条与全平台多页 PDF（WebView / 首帧降级）预览界面。
package preview

import (
	"fmt"
	"path/filepath"
	"strconv"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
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

func (a *view) buildVideoPreviewPane(c *ui.Context, tab *state.PanelTab, st *state.PreviewPanelState, p theme.Palette) {
	m := locales.In(c.Locale())
	vp := st.VideoPlayer
	if vp == nil {
		a.buildMediaFallbackPane(c, tab, st, icons.Film, p)
		return
	}
	if vp.Playing() {
		c.After(100 * time.Millisecond)
	}
	ui.Column(c.Key(fmt.Sprintf("prev-video-wrap-%d", tab.Id))).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Box(c.Key(fmt.Sprintf("prev-video-stage-%d", tab.Id))).Grow(1).MinHeight(0).FillWidth().
			Background(ui.RGB(10, 10, 12)).Center().Children(func() {
			ui.Video(c, vp).Fill().Fit(ui.Contain)
			if !vp.Ready() && vp.Err() == nil {
				ui.Box(c).Absolute().Fill().Center().IgnoreInput(true).Children(func() {
					ui.Text(c, m.PreviewVideoLoading()).FontSize(12.5).TextColor(ui.RGB(210, 210, 214))
				})
			}
		})
		a.buildMediaControlBar(c, fmt.Sprintf("vctrl-%d", tab.Id), mediaControlState{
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

func (a *view) buildAudioPreviewPane(c *ui.Context, tab *state.PanelTab, st *state.PreviewPanelState, p theme.Palette) {
	m := locales.In(c.Locale())
	ap := st.AudioPlayer
	if ap == nil {
		a.buildMediaFallbackPane(c, tab, st, icons.Music, p)
		return
	}
	if ap.Playing() {
		c.After(120 * time.Millisecond)
	}
	ui.Column(c.Key(fmt.Sprintf("prev-audio-wrap-%d", tab.Id))).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Column(c).Grow(1).MinHeight(0).FillWidth().Center().Padding(24).Gap(10).Children(func() {
			ui.Box(c).Size(64, 64).Radius(16).Background(p.Card).Border(1, p.LineSoft).Center().Children(func() {
				ui.Icon(c, icons.Music).Size(28, 28).TextColor(p.Accent)
			})
			ui.Text(c, filepath.Base(st.Path)).FontSize(14).FontWeight(600).TextColor(p.Ink).SingleLine()
			ui.Text(c, fmt.Sprintf("%s · %s", m.PreviewAudioTitle(), kit.FormatByteSize(st.SizeBytes))).
				FontSize(12).TextColor(p.InkFaint).FontFeatures("tnum")
		})
		a.buildMediaControlBar(c, fmt.Sprintf("actrl-%d", tab.Id), mediaControlState{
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

func (a *view) buildMediaControlBar(c *ui.Context, key string, ms mediaControlState, p theme.Palette) {
	m := locales.In(c.Locale())
	playIcon, playLabel := icons.Play, m.PreviewMediaPlay()
	if ms.playing {
		playIcon, playLabel = icons.Pause, m.PreviewMediaPause()
	}
	muteIcon, muteLabel := icons.Volume2, m.PreviewMediaMute()
	if ms.muted {
		muteIcon, muteLabel = icons.VolumeX, m.PreviewMediaUnmute()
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
		Background(p.Card).BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
		kit.PanelHeaderIconButton(c, key+"-play", playLabel, playLabel, playIcon, p, ms.onToggle)
		ui.Text(c, formatMediaDuration(ms.pos)).FontSize(11).TextColor(p.InkMuted).FontFeatures("tnum").Shrink(0)
		maxSec := ms.dur.Seconds()
		if maxSec <= 0 {
			maxSec = 1
		}
		curSec := ms.pos.Seconds()
		if curSec > maxSec {
			curSec = maxSec
		}
		ui.Box(c).Grow(1).MinWidth(40).Children(func() {
			form.Slider(c, p, form.SliderSpec{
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
		ui.Text(c, formatMediaDuration(ms.dur)).FontSize(11).TextColor(p.InkFaint).FontFeatures("tnum").Shrink(0)
		kit.PanelHeaderIconButton(c, key+"-mute", muteLabel, muteLabel, muteIcon, p, ms.onMute)
		rateBtn := ui.ButtonBase(c.Key(key+"-rate")).Height(24).Padding(0, 6).Radius(p.RSM).Center().
			Cursor(ui.CursorPointer).Label(m.PreviewMediaSpeed()).Tooltip(m.PreviewMediaSpeed())
		if rateBtn.Hovered() {
			rateBtn.Background(p.CardHover)
		}
		p.Hover(rateBtn).Children(func() {
			ui.Text(c, strconv.FormatFloat(rate, 'f', -1, 64)+"x").FontSize(11).FontFeatures("tnum").TextColor(p.InkMuted)
		})
		rateBtn.OnClick(func() { ms.onRate(nextRate) })

		kit.IconButton(c, p, kit.IconButtonSpec{
			Key:      key + "-loop",
			Icon:     icons.Repeat,
			Label:    m.PreviewMediaLoop(),
			Tooltip:  m.PreviewMediaLoop(),
			Size:     24,
			IconSize: 13,
			Radius:   p.RSM,
			Active:   ms.loop,
			OnClick:  ms.onLoop,
		})
	})
}

func (a *view) buildMediaFallbackPane(c *ui.Context, tab *state.PanelTab, st *state.PreviewPanelState, ic *ui.SVG, p theme.Palette) {
	m := locales.In(c.Locale())
	kit.PanelPlaceholder(c, p, kit.PlaceholderSpec{
		Key:      fmt.Sprintf("prev-media-fb-%d", tab.Id),
		Icon:     ic,
		Title:    filepath.Base(st.Path),
		Subtitle: m.PreviewMediaUnsupported(),
		Actions: func() {
			ui.Row(c).Gap(8).Children(func() {
				kit.PanelActionButton(c, fmt.Sprintf("prev-mf-open-%d", tab.Id), m.PreviewOpenDefault(), p, func() {
					if err := mygo.Shell.OpenPath(st.Path); err != nil {
						a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
					}
				})
				kit.PanelActionButton(c, fmt.Sprintf("prev-mf-show-%d", tab.Id), m.SettingsRevealInFinder(), p, func() {
					mygo.Shell.ShowItemInFolder(st.Path)
				})
			})
		},
	})
}

func (a *view) buildPDFPreviewPane(c *ui.Context, tab *state.PanelTab, st *state.PreviewPanelState, p theme.Palette) {
	m := locales.In(c.Locale())
	a.ensurePDFWebView(st)
	if st.PdfWebView != nil && !st.PdfWebView.IsDestroyed() {
		ui.WebView(c.Key(fmt.Sprintf("prev-pdf-wv-%d", tab.Id)), st.PdfWebView).Grow(1).MinHeight(0).FillWidth()
		return
	}
	layout.NativeScroll(c, p, fmt.Sprintf("prev-pdf-scroll-%d", tab.Id), nil, layout.NativeScrollOptions{
		Reduced:     a.ReduceMotion(c),
		TopInset:    6,
		BottomInset: 6,
	}, func() {
		ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(16).Gap(12).Children(func() {
			if st.Bitmap != nil {
				ui.Box(c).FillWidth().Radius(p.RBtn).Border(1, p.LineSoft).Background(p.Card).Padding(8).Center().Children(func() {
					ui.Image(c, st.Bitmap).MaxWidthPercent(100).Fit(ui.Contain)
				})
				ui.Text(c, m.PreviewPdfFirstPageNote()).FontSize(12).TextColor(p.InkFaint)
			} else {
				ui.Icon(c, icons.FileText).Size(32, 32).TextColor(p.InkFaint)
				ui.Text(c, filepath.Base(st.Path)).FontSize(14).FontWeight(500).TextColor(p.Ink)
				ui.Text(c, m.PreviewPdfMeta(kit.FormatByteSize(st.SizeBytes))).FontSize(12.5).TextColor(p.InkMuted)
			}
			ui.Row(c).Gap(8).Children(func() {
				kit.PanelActionButton(c, fmt.Sprintf("prev-pdf-open-%d", tab.Id), m.PreviewOpenDefault(), p, func() {
					if err := mygo.Shell.OpenPath(st.Path); err != nil {
						a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
					}
				})
				kit.PanelActionButton(c, fmt.Sprintf("prev-pdf-show-%d", tab.Id), m.SettingsRevealInFinder(), p, func() {
					mygo.Shell.ShowItemInFolder(st.Path)
				})
			})
		})
	})
}
