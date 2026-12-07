// panel.go 实现 plume.preview 的 PanelTabContributor 与 PanelTabMetaProvider：
// 在右侧多标签面板承载移入的交互网页、旋钮栏与复制整页功能，移入期间停掉对话流中的活 WebView。
package preview

import (
	"fmt"
	"strings"
	"time"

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
func (p *Plugin) BuildPanelBody(pal theme.Palette, m locales.Messages, req stateplugins.PanelBodyReq) {
	if !p.enabled.Load() {
		return
	}
	p.ensureSignals()
	p.RefreshSessionStatesOnMain()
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
	factoryChanged := p.hostMgr.SyncPanelFactory(sid, req.Popout, req.WindowID, req.NewWebView, snapIDs)
	pendingFactoryRebuild := factoryChanged

	notifVer := ui.NewSignal(p.uiNotif.Version())
	ui.OnCleanup(p.uiNotif.Watch(ui.Current(), func() { notifVer.Set(p.uiNotif.Version()) }))

	ui.Column().Key(fmt.Sprintf("preview-panel-%d-%s", req.TabID, sid)).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Background(pal.Shell), s.Overflow(s.Clip),
	).Children(func() {
		ui.DynamicOn(func() [2]uint64 {
			return [2]uint64{p.uiRev.Get(), notifVer.Get()}
		}, func([2]uint64) {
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
				feedback.EmptyState(pal, feedback.EmptySpec{
					Key:      fmt.Sprintf("preview-panel-empty-%d", req.TabID),
					Icon:     icons.LayoutGrid,
					Title:    m.PreviewWebPanelTitle(),
					Subtitle: m.PreviewWebPanelDesc(),
				})
				return
			}

			// 面板宽度拖动 0.14s 防抖。
			now := time.Now()
			if cur := ui.Current(); cur != nil {
				now = cur.Now()
			}
			_, debouncing := p.hostMgr.ResolveDebouncedWidth(snap.ID, true, req.PanelW, now)
			if debouncing {
				if cur := ui.Current(); cur != nil {
					ui.OnCleanup(cur.After(domain.ResizeDebounce, func() { p.bumpUI() }))
				}
			}

			blurred := p.hostMgr.IsAppBlurred()
			rt := p.hostMgr.cardSnapshot(snap.ID)
			panelWV := rt.panelWV
			needRebuild := req.Shown && !blurred && (pendingFactoryRebuild || (rt.movedToPanel && (panelWV == nil || panelWV.IsDestroyed())))
			pendingFactoryRebuild = false
			if needRebuild {
				p.hostMgr.MoveToPanelForSession(sid, snap.ID)
			}

			rt = p.hostMgr.cardSnapshot(snap.ID)
			panelWV = rt.panelWV
			posterBmp := rt.posterBmp
			tweakOpen := rt.tweakOpen
			hasTweaks := snap.Tweak != nil && len(snap.Tweak.Groups) > 0

			// 面板顶栏。
			ui.Row().Key("preview-panel-hdr-"+snap.ID).Style(
				s.Width(s.Fill), s.Height(38), s.NoShrink(true),
				s.Padding(0, theme.Space10), s.Gap(theme.Space6), s.Align(s.Center),
				s.BorderWidth(0, 0, 1, 0), s.BorderColor(pal.LineSoft),
			).Children(func() {
				ui.Icon(icons.LayoutGrid).Style(s.Width(14), s.Height(14), s.TextColor(pal.Accent), s.NoShrink(true))
				ui.Text(snap.Title).Style(
					s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium),
					s.TextColor(pal.Ink), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
				)
				if hasTweaks {
					action.Button(pal, action.ButtonSpec{
						Key: "preview-panel-tweak-" + snap.ID, Label: m.PreviewWebTweakToggle(),
						Icon: icons.Sliders, Tone: action.ToneGhost, Size: action.SizeXS,
						OnClick: func() {
							p.hostMgr.setTweakOpen(snap.ID, !tweakOpen)
							p.bumpUI()
						},
					})
				}
				action.IconButton(pal, action.IconSpec{
					Key: "preview-panel-copy-" + snap.ID, Icon: icons.Copy,
					Label: m.PreviewWebCopyFullPage(), Tooltip: m.PreviewWebCopyFullPage(),
					Size: theme.HeightSM, IconSize: 13, ShrinkZero: true,
					OnClick: func() { p.copyFullPageAsync(snap.ID, m) },
				})
				action.Button(pal, action.ButtonSpec{
					Key: "preview-panel-return-" + snap.ID, Label: m.PreviewWebReturnToChat(),
					Tone: action.ToneOutline, Size: action.SizeXS,
					OnClick: func() {
						p.hostMgr.ReturnFromPanel(snap.ID)
						p.panelSnapMap.Delete(sid)
						p.bumpUI()
					},
				})
			})

			if req.Shown && !blurred && panelWV != nil && !panelWV.IsDestroyed() && panelWV.WebView() != nil {
				markGesture := func(ev ui.InputEvent) {
					if isRealGestureEvent(ev) {
						p.hostMgr.MarkUserGesture(snap.ID)
					}
				}
				ui.Column().Key("preview-panel-wv-wrap-"+snap.ID).
					Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).
					ObserveInput(markGesture).
					Children(func() {
						ui.WebView(panelWV.WebView()).Key("preview-panel-wv-"+snap.ID).
							Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).
							ObserveInput(markGesture)
					})
			} else {
				ui.Column().Key("preview-panel-fb-"+snap.ID).Style(
					s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
					s.Justify(s.Center), s.Align(s.Center), s.Padding(theme.Space20),
				).Children(func() {
					if posterBmp != nil {
						ui.Image(posterBmp).Style(s.MaxWidth(max(req.PanelW-32, 240)))
					}
					sub := m.PreviewWebUnavailable()
					if blurred {
						sub = m.PreviewWebPausedBlur()
					}
					ui.Text(sub).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.InkMuted))
				})
			}

			if hasTweaks && tweakOpen {
				p.buildTweakBar(pal, m, "preview-panel-"+snap.ID, snap)
			}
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
