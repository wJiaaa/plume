// inline_video_view.go 渲染对话 Markdown 中的无框裸画布本地视频播放器，对齐图片视觉重量并在滚出视口时自动释放句柄。
package markdown

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateoverlay "plume/internal/app/state/interaction/overlay"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/molecules/overlay/videoplayer"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	inlineVideoMaxWidth     float32 = 460
	inlineVideoDefaultRatio float32 = 16.0 / 9.0
	inlineVideoThumbMaxSide         = 960
)

func resolveLocalVideoPath(dir, rawURL string, validate func(path string) error) (string, error) {
	cand := strings.TrimSpace(rawURL)
	if cand == "" || strings.HasPrefix(cand, "data:") {
		return "", os.ErrNotExist
	}
	lower := strings.ToLower(cand)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return "", os.ErrPermission
	}
	if strings.HasPrefix(lower, "file:") {
		if u, err := url.Parse(cand); err == nil && strings.EqualFold(u.Scheme, "file") {
			cand = u.Path
			if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
				cand = "//" + u.Host + u.Path
			}
		} else {
			cand = strings.TrimPrefix(cand, "file:")
		}
	} else if strings.Contains(cand, "://") {
		return "", os.ErrNotExist
	}
	if strings.HasPrefix(cand, "~/") || strings.HasPrefix(cand, `~\`) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			cand = filepath.Join(home, cand[2:])
		}
	}
	cand = filepath.FromSlash(cand)
	if !filepath.IsAbs(cand) {
		if strings.TrimSpace(dir) == "" {
			return "", os.ErrNotExist
		}
		cand = filepath.Join(dir, cand)
	}
	resolved, err := filepath.EvalSymlinks(filepath.Clean(cand))
	if err != nil {
		return "", err
	}
	if validate != nil {
		if err := validate(resolved); err != nil {
			return "", err
		}
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() {
		return "", os.ErrNotExist
	}
	return resolved, nil
}

type videoResolveStatus uint8

const (
	videoResolvePending videoResolveStatus = iota
	videoResolveReady
	videoResolveRejected
)

type videoResolveResult struct {
	status   videoResolveStatus
	resolved string
}

func isLocalVideoCandidateURL(rawURL string) bool {
	cand := strings.TrimSpace(rawURL)
	if cand == "" || strings.HasPrefix(cand, "data:") {
		return false
	}
	lower := strings.ToLower(cand)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return false
	}
	if strings.HasPrefix(lower, "file:") {
		return true
	}
	return !strings.Contains(cand, "://")
}

func (a *view) renderMarkdownInlineVideo(
	info markdown.VideoBlockInfo,
	paneID, cwd, sessionID string,
	msgID int,
	onLink func(string),
) bool {
	if a == nil || a.app == nil || a.host == nil || a.host.VideoThumbState == nil {
		return false
	}
	if !isLocalVideoCandidateURL(info.URL) {
		return false
	}
	// 主线程先采集安全根目录快照与窗口上下文，将 EvalSymlinks + os.Stat 迁至后台协程避免阻塞 UI 渲染帧。
	c := ui.Current()
	validate := localImagePathValidator(a.app, cwd)
	mgr := a.host.inlineVideoManager()
	pal := theme.Reader()
	readReduced := func() bool {
		return a.app.ReduceMotion()
	}
	baseTitle := strings.TrimSpace(info.Alt)
	if baseTitle == "" {
		baseTitle = strings.TrimSpace(info.Title)
	}

	ctx, cancel := context.WithCancel(context.Background())
	ui.OnCleanup(cancel)
	resolveSig := ui.NewSignal(videoResolveResult{})
	go func() {
		resolved, err := resolveLocalVideoPath(cwd, info.URL, validate)
		if ctx.Err() != nil {
			return
		}
		res := videoResolveResult{status: videoResolveRejected}
		if err == nil {
			res = videoResolveResult{status: videoResolveReady, resolved: resolved}
		}
		if c == nil {
			return
		}
		c.Post(func() {
			if ctx.Err() == nil {
				resolveSig.Set(res)
			}
		})
	}()

	ui.DynamicOn(resolveSig.Get, func(res videoResolveResult) {
		switch res.status {
		case videoResolvePending:
			// 异步解析期间展示中性次要文本，避免闪烁可点击蓝色假链接。
			label := baseTitle
			if label == "" {
				label = info.URL
			}
			ui.Text(label).Key("mdv-pend-" + info.URL).Style(
				s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })),
			)
			return
		case videoResolveRejected:
			a.buildInlineVideoFallbackLink(info.URL, baseTitle, "", onLink)
			return
		}
		resolved := res.resolved
		videoKey := fmt.Sprintf("mdv:%s:%d:%s", sessionID, msgID, resolved)
		title := baseTitle
		if title == "" {
			title = filepath.Base(resolved)
		}

		// 先读取一次封面状态；已确认系统无法解码时回退普通文件链接。
		initMeta := ui.Untrack(func() pane.VideoThumbMeta {
			m, _ := a.host.VideoThumbState(resolved, inlineVideoThumbMaxSide)
			return m
		})
		if initMeta.Failed {
			a.buildInlineVideoFallbackLink(info.URL, title, resolved, onLink)
			return
		}

		thumbMemo := ui.NewMemo(func() pane.VideoThumbMeta {
			_ = a.app.Composer.VideoThumbs.EnsureVersion().Get()
			m, _ := a.host.VideoThumbState(resolved, inlineVideoThumbMaxSide)
			return m
		})

		// 虚拟列表滚出视口或消息销毁时强制释放当前活跃解码器，杜绝后台幽灵音频。
		ui.OnCleanup(func() {
			mgr.Deactivate(paneID, videoKey, 0)
		})

		ui.DynamicOn(func() bool { return thumbMemo.Get().Failed }, func(failed bool) {
			if failed {
				a.buildInlineVideoFallbackLink(info.URL, title, resolved, onLink)
				return
			}
			a.buildInlineVideoCanvas(videoKey, paneID, resolved, title, mgr, thumbMemo, pal, readReduced)
		})
	})
	return true
}

func (a *view) buildInlineVideoFallbackLink(rawURL, title, resolved string, onLink func(string)) {
	pal := theme.Reader()
	label := title
	if label == "" {
		label = rawURL
	}
	tooltip := resolved
	keySuffix := resolved
	var onClick func()
	if resolved != "" {
		onClick = func() {
			if a.host.OpenFilePreviewAtLine != nil {
				a.host.OpenFilePreviewAtLine(resolved, 0)
				return
			}
			a.app.OpenLocalPath(resolved)
		}
	} else {
		tooltip = rawURL
		keySuffix = rawURL
		if onLink != nil && rawURL != "" {
			target := rawURL
			onClick = func() { onLink(target) }
		}
	}
	if onClick == nil {
		ui.Text(label).Key("mdv-fb-" + keySuffix).Style(
			s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })),
		)
		return
	}
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:     "mdv-fb-" + keySuffix,
		Label:   func() string { return label },
		Tooltip: func() string { return tooltip },
		Tone:    primitive.ToneBare,
		Radius:  primitive.RadiusXS,
		OnClick: onClick,
		Children: func(primitive.InteractiveState) {
			ui.Text(label).Style(
				s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Link })),
				s.Underline(true),
				s.DecorationThickness(1),
				s.UnderlineOffset(3),
				s.DecorationColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Link.Alpha(0.4) })),
			)
		},
	})
}

func (a *view) buildInlineVideoCanvas(
	videoKey, paneID, resolved, title string,
	mgr *InlineVideoManager,
	thumbMemo *ui.Memo[pane.VideoThumbMeta],
	pal ui.Reader[theme.Palette],
	readReduced func() bool,
) {
	var boxEl ui.Element
	boxEl = ui.Box().Key(videoKey).Ref(&boxEl).Style(
		s.Width(inlineVideoMaxWidth),
		s.MaxWidth(s.Percent(100)),
		s.Overflow(s.Clip),
		s.BorderWidth(1),
		s.Dynamic(func() s.Attr {
			meta := thumbMemo.Get()
			ratio := inlineVideoDefaultRatio
			if meta.Width > 0 && meta.Height > 0 {
				ratio = min(float32(2.4), max(float32(0.56), float32(meta.Width)/float32(meta.Height)))
			}
			return s.AspectRatio(ratio)
		}),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RBtn), s.BorderColor(cur.LineSoft), s.Background(cur.Card))
		}),
	)

	activePlayerMemo := ui.NewMemo(func() *ui.VideoPlayer {
		activeKey, vp := mgr.WatchActive(paneID)
		if activeKey == videoKey && vp != nil {
			return vp
		}
		return nil
	})
	openInPreview := func(pos time.Duration) {
		mgr.Deactivate(paneID, videoKey, pos)
		if a.host.OpenFilePreviewAtTime != nil {
			a.host.OpenFilePreviewAtTime(resolved, pos, true)
			return
		}
		if a.host.OpenFilePreviewAtLine != nil {
			a.host.OpenFilePreviewAtLine(resolved, 0)
		}
	}
	openFullscreenFromPoster := func() {
		mgr.DeactivatePane(paneID)
		origin := ui.Rect{}
		valid := false
		if boxEl.Valid() {
			origin = boxEl.Bounds()
			valid = origin.W > 4 && origin.H > 4
		}
		meta := ui.Untrack(thumbMemo.Get)
		a.app.OpenVideoLightboxFor(paneID, stateoverlay.VideoLightboxState{
			Path:          resolved,
			Title:         title,
			StartPos:      mgr.ResumePosition(videoKey),
			OriginRect:    origin,
			OriginValid:   valid,
			Poster:        meta.Bitmap,
			NaturalWidth:  meta.Width,
			NaturalHeight: meta.Height,
			OnClosePos:    func(pos time.Duration) { mgr.RecordPosition(videoKey, pos) },
		})
	}

	boxEl.Children(func() {
		ui.DynamicOn(activePlayerMemo.Get, func(vp *ui.VideoPlayer) {
			if vp != nil {
				meta := ui.Untrack(thumbMemo.Get)
				videoplayer.View(videoplayer.Options{
					Key:             videoKey + "-vp",
					Player:          vp,
					Title:           title,
					Mode:            videoplayer.ModeInline,
					Reduced:         readReduced,
					Text:            kit.VideoPlayerText,
					Poster:          meta.Bitmap,
					NaturalWidth:    meta.Width,
					NaturalHeight:   meta.Height,
					OnOpenPreview:   openInPreview,
					OnPosition:      func(pos time.Duration) { mgr.RecordPosition(videoKey, pos) },
					OnOpenExternal:  func() { a.app.OpenLocalPath(resolved) },
					AutoFocusInline: true,
					InitialSeek:     mgr.ResumePosition(videoKey),
					AutoPlay:        true,
				})
				return
			}
			a.buildInlineVideoPoster(videoKey, paneID, resolved, title, mgr, thumbMemo, pal, openInPreview, openFullscreenFromPoster)
		})
	})
}

func (a *view) buildInlineVideoPoster(
	videoKey, paneID, resolved, title string,
	mgr *InlineVideoManager,
	thumbMemo *ui.Memo[pane.VideoThumbMeta],
	pal ui.Reader[theme.Palette],
	openInPreview func(pos time.Duration),
	openFullscreen func(),
) {
	hovered := ui.NewSignal(false)
	startInline := func() {
		if _, err := mgr.Activate(paneID, videoKey, resolved); err != nil {
			if a.host.OpenFilePreviewAtLine != nil {
				a.host.OpenFilePreviewAtLine(resolved, 0)
				return
			}
			a.app.OpenLocalPath(resolved)
		}
	}

	poster := ui.Box().Key(videoKey+"-poster").Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(theme.ControlCursor()),
	).OnHover(hovered.Set).OnClick(startInline)

	poster.Children(func() {
		ui.DynamicOn(func() *ui.Bitmap { return thumbMemo.Get().Bitmap }, func(bmp *ui.Bitmap) {
			if bmp != nil {
				ui.Image(bmp).Fit(ui.Cover).Style(
					s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
					s.Width(s.Fill), s.Height(s.Fill),
				)
				return
			}
			ui.Box().Style(
				s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
				s.Align(s.Center), s.Justify(s.Center),
				s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Card })),
			).Children(func() {
				ui.Icon(icons.Film).Style(
					s.Width(22), s.Height(22),
					s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })),
				)
			})
		})

		buildPosterPlayButton(videoKey+"-play", title, startInline)
		buildPosterDurationBadges(videoKey, videoKey, mgr, thumbMemo)
		ui.Show(hovered.Get, func() {
			buildPosterCornerActions(videoKey+"-act", func() { openInPreview(mgr.ResumePosition(videoKey)) }, openFullscreen)
		})
	})
}

func buildPosterPlayButton(key, title string, onClick func()) {
	var playEl ui.Element
	playEl = primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:          key,
		Ref:          &playEl,
		Label:        func() string { return title },
		Tone:         primitive.ToneBare,
		Width:        48,
		Height:       48,
		CustomRadius: 24,
		Align:        s.Center,
		Justify:      s.Center,
		PressScale:   0.92,
		ExtraStyle: []s.Attr{
			s.Shadow(s.BoxShadow{Y: 4, Blur: 18, Color: s.RGBA(0, 0, 0, 0.26)}),
		},
		OnClick: onClick,
		Children: func(primitive.InteractiveState) {
			ui.Icon(icons.Play).Style(
				s.Width(20), s.Height(20), s.X(2), s.NoShrink(true),
				s.TextColor(s.RGBA(255, 255, 255, 0.96)),
			)
		},
	})
	playEl.Draw(func(painter *ui.Painter, r ui.Rect) {
		theme.DrawGlassSurface(painter, r, theme.GlassSurfaceSpec{
			Blur:       18,
			Saturation: 1.5,
			Brightness: 0.85,
			Tint:       s.RGBA(18, 18, 22, 0.44),
			Fallback:   s.RGBA(18, 18, 22, 0.72),
			Radius:     24,
			Opacity:    1,
		})
	})
}

func buildPosterDurationBadges(key, videoKey string, mgr *InlineVideoManager, thumbMemo *ui.Memo[pane.VideoThumbMeta]) {
	ui.Show(func() bool { return thumbMemo.Get().Duration > 0 }, func() {
		ui.Box().Key(key+"-dur").Style(
			s.Position(s.Absolute), s.Right(9), s.Bottom(9),
			s.Padding(2, 6), s.Radius(5),
			s.Background(s.RGBA(16, 16, 20, 0.64)),
		).IgnoreInput(true).Children(func() {
			ui.Text(func() string { return videoplayer.FormatDuration(thumbMemo.Get().Duration) }).Style(
				s.FontSize(11), s.FontWeight(theme.WeightMedium), s.FontFeatures("tnum"),
				s.TextColor(s.RGBA(255, 255, 255, 0.94)),
			)
		})
	})

	resume := mgr.ResumePosition(videoKey)
	if resume > 0 {
		ui.Box().Key(key+"-resume").Style(
			s.Position(s.Absolute), s.Left(9), s.Bottom(9),
			s.Padding(2, 6), s.Radius(5),
			s.Background(s.RGBA(16, 16, 20, 0.64)),
		).IgnoreInput(true).Children(func() {
			ui.Text(videoplayer.FormatDuration(resume)).Style(
				s.FontSize(11), s.FontWeight(theme.WeightMedium), s.FontFeatures("tnum"),
				s.TextColor(s.RGBA(255, 255, 255, 0.94)),
			)
		})
	}
}

func buildPosterCornerActions(key string, onPreview, onFullscreen func()) {
	ui.Row().Key(key).Style(
		s.Position(s.Absolute), s.Top(8), s.Right(8), s.Gap(5), s.Align(s.Center),
	).Children(func() {
		buildPosterGlassCornerBtn(key+"-pv", icons.Columns, locales.ToolOpenInPreviewTooltip, onPreview)
		buildPosterGlassCornerBtn(key+"-fs", icons.Maximize2, locales.PreviewVideoFullscreen, onFullscreen)
	})
}

func buildPosterGlassCornerBtn(key string, icon *ui.SVG, label func() string, onClick func()) {
	var el ui.Element
	el = primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:          key,
		Ref:          &el,
		Label:        label,
		Tooltip:      label,
		Tone:         primitive.ToneBare,
		Width:        28,
		Height:       28,
		CustomRadius: 8,
		Align:        s.Center,
		Justify:      s.Center,
		PressScale:   0.90,
		ExtraStyle: []s.Attr{
			s.Hover(s.Background(s.RGBA(255, 255, 255, 0.16))),
		},
		OnClick: onClick,
		Children: func(primitive.InteractiveState) {
			ui.Icon(icon).Style(s.Width(13), s.Height(13), s.NoShrink(true), s.TextColor(s.RGBA(255, 255, 255, 0.94)))
		},
	})
	el.Draw(func(painter *ui.Painter, r ui.Rect) {
		theme.DrawGlassSurface(painter, r, theme.GlassSurfaceSpec{
			Blur:       14,
			Saturation: 1.4,
			Brightness: 0.85,
			Tint:       s.RGBA(18, 18, 22, 0.48),
			Fallback:   s.RGBA(18, 18, 22, 0.74),
			Radius:     8,
			Opacity:    1,
		})
	})
}
