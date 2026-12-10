// panel.go 实现 plume.preview 的 PanelTabContributor 与 PanelTabMetaProvider：
// 在右侧多标签面板承载移入的交互网页、旋钮栏与复制整页功能，移入期间停掉对话流中的活 WebView。
package preview

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/web/preview"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type previewPanelSnap struct {
	ok, blurred, tweakOpen, hasTweaks bool
	snap                              domain.Snapshot
	liveWV                            *mygo.WebView
	posterBmp                         *ui.Bitmap
}

type previewPanelStageKey struct {
	snapID         string
	shown, blurred bool
	liveWV         *mygo.WebView
	posterBmp      *ui.Bitmap
}

// PanelSpecs 声明右侧「交互预览」面板入口（有会话时可用）。
func (p *Plugin) PanelSpecs(m locales.Messages) []stateplugins.PluginPanelSpec {
	if !p.enabled.Load() {
		return nil
	}
	return []stateplugins.PluginPanelSpec{{
		Kind:        domain.PanelKind,
		Title:       m.PreviewWebPanelTitle(),
		Description: m.PreviewWebPanelDesc(),
		Icon:        icons.LayoutGrid,
		Multiple:    false,
		Order:       35,
		Available:   func(ctx stateplugins.PanelAvailabilityContext) bool { return ctx.Session },
	}}
}

func (p *Plugin) panelSnapFor(sid string) string {
	if v, ok := p.panelSnapMap.Load(sid); ok {
		s, _ := v.(string)
		return s
	}
	return ""
}

// PanelTabMeta 返回当前移入右侧面板的交互网页标题。
func (p *Plugin) PanelTabMeta(_ int, kind string, m locales.Messages) (stateplugins.PanelTabMeta, bool) {
	if kind != domain.PanelKind || p.app == nil {
		return stateplugins.PanelTabMeta{}, false
	}
	sid := p.app.ActiveSessionID()
	snapID := p.panelSnapFor(sid)
	if snap, ok := p.store.Get(snapID); ok && strings.TrimSpace(snap.Title) != "" {
		return stateplugins.PanelTabMeta{Title: snap.Title}, true
	}
	return stateplugins.PanelTabMeta{Title: m.PreviewWebPanelTitle()}, true
}

// CleanupPanelTab 在关闭右侧预览面板标签时将所有移入面板的快照切回对话流静帧态。
func (p *Plugin) CleanupPanelTab(_ int, kind string) {
	if kind != domain.PanelKind {
		return
	}
	var ids []string
	p.panelSnapMap.Range(func(k, v any) bool {
		p.panelSnapMap.Delete(k)
		if snapID, ok := v.(string); ok && snapID != "" {
			ids = append(ids, snapID)
		}
		return true
	})
	for _, id := range ids {
		p.hostMgr.ReturnFromPanel(id)
	}
	p.bumpUI()
}

// PanelConsumesEscape 交互预览面板无自拦截 Esc。
func (*Plugin) PanelConsumesEscape(_ int, _ string) bool { return false }

// BuildPanelBody 渲染右侧面板中承载的交互网页实时视图与参数旋钮栏。
func (p *Plugin) BuildPanelBody(_ locales.Messages, req stateplugins.PanelBodyReq) {
	if !p.enabled.Load() {
		return
	}
	p.ensureSignals()
	p.RefreshSessionStatesOnMain()
	c := ui.Current()
	r := theme.Reader()

	sid := strings.TrimSpace(req.SessionID)
	if sid == "" {
		sid = strings.TrimSpace(req.OwnerSessionID)
	}
	if sid == "" && p.app != nil {
		sid = p.app.ActiveSessionID()
	}

	sessionSnaps := p.store.ListForSession(sid)
	snapIDs := make([]string, 0, len(sessionSnaps))
	for _, sn := range sessionSnaps {
		snapIDs = append(snapIDs, sn.ID)
	}
	pendingFactoryRebuild := p.hostMgr.SyncPanelFactory(sid, req.Popout, req.WindowID, req.NewWebView, snapIDs)

	notifVer := ui.NewSignal(p.uiNotif.Version())
	ui.OnCleanup(p.uiNotif.Watch(c, func() { notifVer.Set(p.uiNotif.Version()) }))
	revFn := func() [2]uint64 { return [2]uint64{p.uiRev.Get(), notifVer.Get()} }

	panelMemo := ui.NewMemo(func() *previewPanelSnap {
		_ = revFn()
		p.inBuild = true
		defer func() { p.inBuild = false }()

		curSnaps := p.store.ListForSession(sid)
		snapID := p.panelSnapFor(sid)
		snap, ok := p.store.Get(snapID)
		if !ok {
			for i := len(curSnaps) - 1; i >= 0; i-- {
				if curSnaps[i].Published {
					snap = curSnaps[i]
					ok = true
					break
				}
			}
		}
		if !ok {
			return &previewPanelSnap{}
		}

		// 面板宽度拖动 0.14s 防抖。
		now := time.Now()
		if c != nil {
			now = c.Now()
		}
		_, debouncing := p.hostMgr.ResolveDebouncedWidth(snap.ID, true, req.PanelW, now)
		if debouncing && c != nil {
			ui.OnCleanup(c.After(domain.ResizeDebounce, func() { p.bumpUI() }))
		}

		blurred := p.hostMgr.IsAppBlurred()
		rt := p.hostMgr.cardSnapshot(snap.ID)
		panelWV := rt.panelWV
		needRebuild := req.Shown && !blurred && (pendingFactoryRebuild || (rt.movedToPanel && (panelWV == nil || panelWV.IsDestroyed())))
		pendingFactoryRebuild = false
		if needRebuild {
			p.hostMgr.MoveToPanelForSession(sid, snap.ID)
			rt = p.hostMgr.cardSnapshot(snap.ID)
			panelWV = rt.panelWV
		}

		var liveWV *mygo.WebView
		if req.Shown && !blurred && panelWV != nil && !panelWV.IsDestroyed() {
			liveWV = panelWV.WebView()
		}
		return &previewPanelSnap{
			ok: true, snap: snap, blurred: blurred, liveWV: liveWV,
			posterBmp: rt.posterBmp, tweakOpen: rt.tweakOpen,
			hasTweaks: snap.Tweak != nil && len(snap.Tweak.Groups) > 0,
		}
	})

	stageMemo := ui.NewMemo(func() previewPanelStageKey {
		st := panelMemo.Get()
		return previewPanelStageKey{
			snapID: st.snap.ID, shown: req.Shown, blurred: st.blurred, liveWV: st.liveWV, posterBmp: st.posterBmp,
		}
	})

	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	accent := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })
	lineSoft := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })

	ui.Column().Key(fmt.Sprintf("preview-panel-%d-%s", req.TabID, sid)).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
		s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Shell })),
		s.Overflow(s.Clip),
	).Children(func() {
		ui.Show(func() bool { return !panelMemo.Get().ok }, func() {
			curM := locNow(c)
			feedback.EmptyState(feedback.EmptySpec{
				Key:      fmt.Sprintf("preview-panel-empty-%d", req.TabID),
				Icon:     icons.LayoutGrid,
				Title:    func() string { return curM.PreviewWebPanelTitle() },
				Subtitle: func() string { return curM.PreviewWebPanelDesc() },
			})
		})

		ui.Show(func() bool { return panelMemo.Get().ok }, func() {
			// 面板顶栏（常驻挂载，不因旋钮开关或值变化重建）。
			ui.Row().Key(fmt.Sprintf("preview-panel-hdr-%d-%s", req.TabID, sid)).Style(
				s.Width(s.Fill), s.Height(38), s.NoShrink(true),
				s.Padding(0, theme.Space10), s.Gap(theme.Space6), s.Align(s.Center),
				s.BorderWidth(0, 0, 1, 0), s.BorderColor(lineSoft),
			).Children(func() {
				ui.Icon(icons.LayoutGrid).Style(s.Width(14), s.Height(14), s.TextColor(accent), s.NoShrink(true))
				ui.Text(func() string { return panelMemo.Get().snap.Title }).Style(
					s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium),
					s.TextColor(ink), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
				)
				ui.Show(func() bool { return panelMemo.Get().hasTweaks }, func() {
					action.Button(action.ButtonSpec{
						Key:   fmt.Sprintf("preview-panel-tweak-%d", req.TabID),
						Label: locFn(c, locales.Messages.PreviewWebTweakToggle),
						Icon:  icons.Sliders,
						Tone:  action.ToneGhost,
						Size:  action.SizeXS,
						OnClick: func() {
							st := panelMemo.Peek()
							p.hostMgr.setTweakOpen(st.snap.ID, !st.tweakOpen)
							p.bumpUI()
						},
					})
				})
				action.IconButton(action.IconSpec{
					Key:        fmt.Sprintf("preview-panel-copy-%d", req.TabID),
					Icon:       icons.Copy,
					Label:      locFn(c, locales.Messages.PreviewWebCopyFullPage),
					Tooltip:    locFn(c, locales.Messages.PreviewWebCopyFullPage),
					Size:       theme.HeightSM,
					IconSize:   13,
					ShrinkZero: true,
					OnClick:    func() { p.copyFullPageAsync(panelMemo.Peek().snap.ID, locNow(c)) },
				})
				action.Button(action.ButtonSpec{
					Key:   fmt.Sprintf("preview-panel-return-%d", req.TabID),
					Label: locFn(c, locales.Messages.PreviewWebReturnToChat),
					Tone:  action.ToneOutline,
					Size:  action.SizeXS,
					OnClick: func() {
						st := panelMemo.Peek()
						p.hostMgr.ReturnFromPanel(st.snap.ID)
						p.panelSnapMap.Delete(sid)
						p.bumpUI()
					},
				})
			})

			ui.DynamicOn(stageMemo.Get, func(sk previewPanelStageKey) {
				if sk.liveWV != nil {
					markGesture := func(ev ui.InputEvent) {
						if isRealGestureEvent(ev) {
							p.hostMgr.MarkUserGesture(sk.snapID)
						}
					}
					ui.Column().Key("preview-panel-wv-wrap-"+sk.snapID).
						Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).
						ObserveInput(markGesture).
						Children(func() {
							ui.WebView(sk.liveWV).Key("preview-panel-wv-"+sk.snapID).
								Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).
								ObserveInput(markGesture)
						})
					return
				}
				ui.Column().Key("preview-panel-fb-"+sk.snapID).Style(
					s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
					s.Justify(s.Center), s.Align(s.Center), s.Padding(theme.Space20),
				).Children(func() {
					if sk.posterBmp != nil {
						ui.Image(sk.posterBmp).Style(s.MaxWidth(max(req.PanelW-32, 240)))
					}
					ui.Text(func() string {
						if sk.blurred {
							return locales.PreviewWebPausedBlur()
						}
						return locales.PreviewWebUnavailable()
					}).Style(s.FontSize(theme.FontCaption), s.TextColor(inkMuted))
				})
			})

			ui.DynamicOn(func() string {
				st := panelMemo.Get()
				if st.hasTweaks && st.tweakOpen {
					return st.snap.ID
				}
				return ""
			}, func(tweakSnapID string) {
				if tweakSnapID == "" {
					return
				}
				p.buildTweakBar(r, c, "preview-panel-"+tweakSnapID, panelMemo.Peek().snap, revFn)
			})
		})
	})
}

func findOpenPreviewPopout(a *state.App, kind state.PanelTabKind, sid string) *state.PanelPopoutWindow {
	if a == nil {
		return nil
	}
	sid = strings.TrimSpace(sid)
	var fallback *state.PanelPopoutWindow
	for _, pw := range a.Panels.PanelWindows {
		if pw == nil || pw.Closing || pw.Tab == nil || pw.Tab.Kind != kind {
			continue
		}
		if sid != "" && strings.TrimSpace(pw.OwnerSessionID) == sid {
			return pw
		}
		if fallback == nil {
			fallback = pw
		}
	}
	return fallback
}

func (p *Plugin) openInRightPanel(snap domain.Snapshot) {
	p.hostMgr.MoveToPanelForSession(snap.SessionID, snap.ID)
	p.panelSnapMap.Store(snap.SessionID, snap.ID)

	if p.app != nil {
		a := p.app
		kind := state.PanelTabKind(domain.PanelKind)
		// 若交互预览独立弹出窗已存在且未关闭，直接更新标题并聚焦刷新该弹出窗，严禁在主窗克隆重复标签。
		if pw := findOpenPreviewPopout(a, kind, snap.SessionID); pw != nil {
			if strings.TrimSpace(snap.Title) != "" {
				pw.Tab.Title = snap.Title
			}
			if pw.Win != nil {
				pw.Win.Focus()
				pw.Win.Update(func() {})
			}
			p.bumpUI()
			a.Signals.Notify(kit.DomainPanel, kit.DomainLayout)
			return
		}
		if existing := a.FindPanelTabByKind(kind); existing != nil {
			a.DropActiveStartTab()
			a.Panels.PanelOpen = true
			a.Panels.ActivePanelTabID = existing.Id
			existing.Title = snap.Title
		} else {
			a.Panels.NextPanelTabID++
			tab := &state.PanelTab{
				Id:    a.Panels.NextPanelTabID,
				Kind:  kind,
				Title: snap.Title,
			}
			a.Panels.PanelOpen = true
			a.InsertPanelTab(tab)
		}
		if p.shellHost.SyncCurrentSessionPanelPersistence != nil {
			p.shellHost.SyncCurrentSessionPanelPersistence()
		}
		a.Signals.Notify(kit.DomainPanel, kit.DomainLayout)
	}
	p.bumpUI()
}

// ListStartPaneArtifacts 返回当前会话已产生的交互预览产物列表，供开始页「产物」分区展示。
func (p *Plugin) ListStartPaneArtifacts(sessionID string) []state.StartPanePreviewItem {
	if p == nil || !p.enabled.Load() || p.store == nil {
		return nil
	}
	snaps := p.store.ListForSession(strings.TrimSpace(sessionID))
	if len(snaps) == 0 {
		return nil
	}
	out := make([]state.StartPanePreviewItem, 0, len(snaps))
	for _, snap := range snaps {
		title := strings.TrimSpace(snap.Title)
		if title == "" {
			title = snap.ID
		}
		out = append(out, state.StartPanePreviewItem{
			ID:        snap.ID,
			SessionID: snap.SessionID,
			Title:     title,
			Draft:     !snap.Published,
		})
	}
	return out
}

// OpenSnapshotInPanel 在右侧交互预览面板中激活并展示指定快照 ID。
func (p *Plugin) OpenSnapshotInPanel(sessionID, snapID string) {
	if p == nil || !p.enabled.Load() || p.store == nil {
		return
	}
	snap, ok := p.store.Get(strings.TrimSpace(snapID))
	if !ok {
		return
	}
	if strings.TrimSpace(snap.SessionID) == "" {
		snap.SessionID = strings.TrimSpace(sessionID)
	}
	p.openInRightPanel(snap)
}
