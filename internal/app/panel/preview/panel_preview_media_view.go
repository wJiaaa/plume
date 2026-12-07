// panel_preview_media_view.go 渲染视频/纯音频播放控制条与全平台多页 PDF（WebView / 首帧降级）预览界面。
package preview

import (
	"fmt"
	"path/filepath"
	"strconv"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type mediaControlSpec struct {
	playing  func() bool
	pos      func() time.Duration
	dur      func() time.Duration
	muted    func() bool
	loop     func() bool
	rate     func() float64
	onToggle func()
	onSeek   func(time.Duration)
	onMute   func()
	onLoop   func()
	onRate   func(float64)
}

func (a *view) buildVideoPreviewPane(tab *state.PanelTab, st *state.PreviewPanelState, p theme.Palette) {
	m := locales.In(ui.Current().Locale())
	vp := st.VideoPlayer
	if vp == nil {
		a.buildMediaFallbackPane(tab, st, icons.Film, p)
		return
	}
	ui.Column().Key(fmt.Sprintf("prev-video-wrap-%d", tab.Id)).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
	).Children(func() {
		ui.Box().Key(fmt.Sprintf("prev-video-stage-%d", tab.Id)).Style(
			s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Background(s.RGB(10, 10, 12)),
			s.Align(s.Center), s.Justify(s.Center),
		).Children(func() {
			ui.Video(vp).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(s.Fill))
			ui.Show(func() bool { return !vp.Ready() && vp.Err() == nil }, func() {
				ui.Box().Style(
					s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
					s.Align(s.Center), s.Justify(s.Center),
				).IgnoreInput(true).Children(func() {
					ui.Text(m.PreviewVideoLoading()).Style(s.FontSize(12.5), s.TextColor(s.RGB(210, 210, 214)))
				})
			})
		})
		a.buildMediaControlBar(fmt.Sprintf("vctrl-%d", tab.Id), mediaControlSpec{
			playing: vp.Playing,
			pos:     vp.Position,
			dur:     vp.Duration,
			muted:   vp.Muted,
			loop:    vp.Loop,
			rate:    vp.Rate,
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

func (a *view) buildAudioPreviewPane(tab *state.PanelTab, st *state.PreviewPanelState, p theme.Palette) {
	m := locales.In(ui.Current().Locale())
	ap := st.AudioPlayer
	if ap == nil {
		a.buildMediaFallbackPane(tab, st, icons.Music, p)
		return
	}
	tick := ui.NewSignal(0)
	cur := ui.Current()
	var cancelPoll func()
	alive := true
	stopPoll := func() {
		if cancelPoll != nil {
			cancelPoll()
			cancelPoll = nil
		}
	}
	var schedulePoll func()
	schedulePoll = func() {
		stopPoll()
		if !alive || !ap.Playing() {
			return
		}
		cancelPoll = cur.After(120*time.Millisecond, func() {
			if !alive {
				return
			}
			tick.Set(tick.Peek() + 1)
			if ap.Playing() {
				schedulePoll()
			}
		})
	}
	ui.OnCleanup(func() {
		alive = false
		stopPoll()
	})
	if ap.Playing() {
		schedulePoll()
	}
	bump := func() {
		tick.Set(tick.Peek() + 1)
		if ap.Playing() {
			schedulePoll()
		} else {
			stopPoll()
		}
	}

	ui.Column().Key(fmt.Sprintf("prev-audio-wrap-%d", tab.Id)).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
	).Children(func() {
		ui.Column().Style(
			s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(24), s.Gap(10),
		).Children(func() {
			ui.Box().Style(
				s.Width(64), s.Height(64), s.Radius(16), s.Background(p.Card),
				s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Align(s.Center), s.Justify(s.Center),
			).Children(func() {
				ui.Icon(icons.Music).Style(s.Width(28), s.Height(28), s.TextColor(p.Accent))
			})
			ui.Text(filepath.Base(st.Path)).Style(s.FontSize(14), s.FontWeight(600), s.TextColor(p.Ink), s.SingleLine(true))
			ui.Text(fmt.Sprintf("%s · %s", m.PreviewAudioTitle(), kit.FormatByteSize(st.SizeBytes))).Style(
				s.FontSize(12), s.TextColor(p.InkFaint), s.FontFeatures("tnum"),
			)
		})
		a.buildMediaControlBar(fmt.Sprintf("actrl-%d", tab.Id), mediaControlSpec{
			playing: func() bool { _ = tick.Get(); return ap.Playing() },
			pos:     func() time.Duration { _ = tick.Get(); return ap.Position() },
			dur:     func() time.Duration { _ = tick.Get(); return ap.Duration() },
			muted:   func() bool { _ = tick.Get(); return ap.Volume() <= 0.001 },
			loop:    func() bool { _ = tick.Get(); return ap.Loop() },
			rate:    func() float64 { _ = tick.Get(); return ap.Speed() },
			onToggle: func() {
				if ap.Playing() {
					ap.Pause()
				} else {
					if d := ap.Duration(); d > 0 && ap.Position() >= d-100*time.Millisecond {
						ap.Seek(0)
					}
					ap.Play()
				}
				bump()
			},
			onSeek: func(d time.Duration) { ap.Seek(d); bump() },
			onMute: func() {
				if ap.Volume() <= 0.001 {
					ap.SetVolume(1.0)
				} else {
					ap.SetVolume(0)
				}
				bump()
			},
			onLoop: func() { ap.SetLoop(!ap.Loop()); bump() },
			onRate: func(r float64) { ap.SetSpeed(r); bump() },
		}, p)
	})
}

func (a *view) buildMediaControlBar(key string, ms mediaControlSpec, p theme.Palette) {
	m := locales.In(ui.Current().Locale())
	cur := ui.Current()
	durSecMemo := ui.NewMemo(func() float64 {
		d := ms.dur().Seconds()
		if d <= 0 {
			return 1
		}
		return d
	})
	seekSig := ui.NewSignal(0.0)
	alive := true
	ui.OnCleanup(func() { alive = false })
	ui.Effect(func() {
		posSec := ms.pos().Seconds()
		maxSec := durSecMemo.Get()
		if posSec > maxSec {
			posSec = maxSec
		}
		if posSec < 0 {
			posSec = 0
		}
		cur.Post(func() {
			if alive && seekSig.Peek() != posSec {
				seekSig.Set(posSec)
			}
		})
	})

	ui.Row().Key(key).Style(
		s.NoShrink(true), s.Width(s.Fill), s.Padding(8, 12), s.Gap(8), s.Align(s.Center),
		s.Background(p.Card), s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.LineSoft),
	).Children(func() {
		ui.Dynamic(func() {
			playIcon, playLabel := icons.Play, m.PreviewMediaPlay()
			if ms.playing() {
				playIcon, playLabel = icons.Pause, m.PreviewMediaPause()
			}
			kit.PanelHeaderIconButton(key+"-play", playLabel, playLabel, playIcon, p, ms.onToggle)
		})
		ui.Text(func() string { return formatMediaDuration(ms.pos()) }).Style(
			s.FontSize(11), s.TextColor(p.InkMuted), s.FontFeatures("tnum"), s.NoShrink(true),
		)
		ui.Box().Style(s.Grow(1), s.MinWidth(40)).Children(func() {
			ui.Dynamic(func() {
				maxSec := durSecMemo.Get()
				form.Slider(p, form.SliderSpec{
					Key:   key + "-seek",
					Label: m.MediaSeekSliderLabel(),
					Value: seekSig,
					Min:   0,
					Max:   maxSec,
					OnChange: func(v float64) {
						if ms.dur() > 0 {
							ms.onSeek(time.Duration(v * float64(time.Second)))
						}
					},
				}).Style(s.Width(s.Fill))
			})
		})
		ui.Text(func() string { return formatMediaDuration(ms.dur()) }).Style(
			s.FontSize(11), s.TextColor(p.InkFaint), s.FontFeatures("tnum"), s.NoShrink(true),
		)
		ui.Dynamic(func() {
			muteIcon, muteLabel := icons.Volume2, m.PreviewMediaMute()
			if ms.muted() {
				muteIcon, muteLabel = icons.VolumeX, m.PreviewMediaUnmute()
			}
			kit.PanelHeaderIconButton(key+"-mute", muteLabel, muteLabel, muteIcon, p, ms.onMute)
		})
		rateBtn := ui.ButtonBase().Key(key+"-rate").Style(
			s.Height(24), s.Padding(0, 6), s.Radius(p.RSM), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
			s.Background(s.Transparent), s.Hover(s.Background(p.CardHover)), theme.HoverAttr(p.Animating),
		).Label(m.PreviewMediaSpeed()).Tooltip(m.PreviewMediaSpeed())
		rateBtn.Children(func() {
			ui.Text(func() string {
				r := ms.rate()
				if r <= 0 {
					r = 1
				}
				return strconv.FormatFloat(r, 'f', -1, 64) + "x"
			}).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(p.InkMuted))
		})
		rateBtn.OnClick(func() {
			r := ms.rate()
			next := 1.0
			switch {
			case r < 1.25:
				next = 1.5
			case r < 1.75:
				next = 2.0
			}
			ms.onRate(next)
		})
		ui.Dynamic(func() {
			kit.IconButton(p, kit.IconButtonSpec{
				Key:      key + "-loop",
				Icon:     icons.Repeat,
				Label:    m.PreviewMediaLoop(),
				Tooltip:  m.PreviewMediaLoop(),
				Size:     24,
				IconSize: 13,
				Radius:   p.RSM,
				Active:   ms.loop(),
				OnClick:  ms.onLoop,
			})
		})
	})
}

func (a *view) buildMediaFallbackPane(tab *state.PanelTab, st *state.PreviewPanelState, ic *ui.SVG, p theme.Palette) {
	m := locales.In(ui.Current().Locale())
	kit.PanelPlaceholder(p, kit.PlaceholderSpec{
		Key:      fmt.Sprintf("prev-media-fb-%d", tab.Id),
		Icon:     ic,
		Title:    filepath.Base(st.Path),
		Subtitle: m.PreviewMediaUnsupported(),
		Actions: func() {
			ui.Row().Style(s.Gap(8)).Children(func() {
				kit.PanelActionButton(fmt.Sprintf("prev-mf-open-%d", tab.Id), m.PreviewOpenDefault(), p, func() {
					if err := mygo.Shell.OpenPath(st.Path); err != nil {
						a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
					}
				})
				kit.PanelActionButton(fmt.Sprintf("prev-mf-show-%d", tab.Id), m.SettingsRevealInFinder(), p, func() {
					mygo.Shell.ShowItemInFolder(st.Path)
				})
			})
		},
	})
}

func (a *view) buildPDFPreviewPane(tab *state.PanelTab, st *state.PreviewPanelState, p theme.Palette) {
	m := locales.In(ui.Current().Locale())
	a.ensurePDFWebView(st)
	if st.PdfWebView != nil && !st.PdfWebView.IsDestroyed() {
		ui.WebView(st.PdfWebView).Key(fmt.Sprintf("prev-pdf-wv-%d", tab.Id)).Style(
			s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
		)
		return
	}
	layout.NativeScroll(p, fmt.Sprintf("prev-pdf-scroll-%d", tab.Id), nil, layout.NativeScrollOptions{
		Reduced:     a.ReduceMotion(),
		TopInset:    6,
		BottomInset: 6,
	}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(16), s.Gap(12)).Children(func() {
			if st.Bitmap != nil {
				ui.Box().Style(
					s.Width(s.Fill), s.Radius(p.RBtn), s.BorderWidth(1), s.BorderColor(p.LineSoft),
					s.Background(p.Card), s.Padding(8), s.Align(s.Center), s.Justify(s.Center),
				).Children(func() {
					ui.Image(st.Bitmap).Fit(ui.Contain).Style(s.MaxWidth(s.Percent(100)))
				})
				ui.Text(m.PreviewPdfFirstPageNote()).Style(s.FontSize(12), s.TextColor(p.InkFaint))
			} else {
				ui.Icon(icons.FileText).Style(s.Width(32), s.Height(32), s.TextColor(p.InkFaint))
				ui.Text(filepath.Base(st.Path)).Style(s.FontSize(14), s.FontWeight(500), s.TextColor(p.Ink))
				ui.Text(m.PreviewPdfMeta(kit.FormatByteSize(st.SizeBytes))).Style(s.FontSize(12.5), s.TextColor(p.InkMuted))
			}
			ui.Row().Style(s.Gap(8)).Children(func() {
				kit.PanelActionButton(fmt.Sprintf("prev-pdf-open-%d", tab.Id), m.PreviewOpenDefault(), p, func() {
					if err := mygo.Shell.OpenPath(st.Path); err != nil {
						a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
					}
				})
				kit.PanelActionButton(fmt.Sprintf("prev-pdf-show-%d", tab.Id), m.SettingsRevealInFinder(), p, func() {
					mygo.Shell.ShowItemInFolder(st.Path)
				})
			})
		})
	})
}
