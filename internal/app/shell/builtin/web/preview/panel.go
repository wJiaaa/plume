// panel.go 实现 plume.preview 的 PanelTabContributor 与 PanelTabMetaProvider：
// 在右侧多标签面板承载移入的交互网页、旋钮栏与复制整页功能，移入期间停掉对话流中的活 WebView。
package preview

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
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

// PanelTabMeta 返回当前移入右侧面板的交互网页标题。
func (p *Plugin) PanelTabMeta(_ int, kind string, m locales.Messages) (stateplugins.PanelTabMeta, bool) {
	if kind != domain.PanelKind || p.app == nil {
		return stateplugins.PanelTabMeta{}, false
	}
	sid := p.app.ActiveSessionID()
	p.mu.RLock()
	snapID := p.panelSnapMap[sid]
	p.mu.RUnlock()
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
	p.mu.Lock()
	ids := make([]string, 0, len(p.panelSnapMap))
	for _, snapID := range p.panelSnapMap {
		ids = append(ids, snapID)
	}
	clear(p.panelSnapMap)
	p.mu.Unlock()
	for _, id := range ids {
		p.hostMgr.ReturnFromPanel(id)
	}
}

// PanelConsumesEscape 交互预览面板无自拦截 Esc。
func (*Plugin) PanelConsumesEscape(_ *ui.Context, _ int, _ string) bool { return false }

// BuildPanelBody 渲染右侧面板中承载的交互网页实时视图与参数旋钮栏。
func (p *Plugin) BuildPanelBody(c *ui.Context, pal theme.Palette, m locales.Messages, req stateplugins.PanelBodyReq) {
	if !p.enabled.Load() || c == nil {
		return
	}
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
	for _, s := range sessionSnaps {
		snapIDs = append(snapIDs, s.ID)
	}
	factoryChanged := p.hostMgr.SyncPanelFactory(sid, req.Popout, req.WindowID, req.NewWebView, snapIDs)

	p.mu.RLock()
	snapID := p.panelSnapMap[sid]
	p.mu.RUnlock()
	snap, ok := p.store.Get(snapID)
	if !ok {
		for i := len(sessionSnaps) - 1; i >= 0; i-- {
			if sessionSnaps[i].Published {
				snap = sessionSnaps[i]
				ok = true
				break
			}
		}
	}

	ui.Column(c.Key(fmt.Sprintf("preview-panel-%d-%s", req.TabID, sid))).
		Grow(1).MinHeight(0).FillWidth().Background(pal.Shell).Clip().Children(func() {
		if !ok {
			feedback.EmptyState(c, pal, feedback.EmptySpec{
				Key:      fmt.Sprintf("preview-panel-empty-%d", req.TabID),
				Icon:     icons.LayoutGrid,
				Title:    m.PreviewWebPanelTitle(),
				Subtitle: m.PreviewWebPanelDesc(),
			})
			return
		}

		// 面板宽度拖动 0.14s 防抖。
		_, debouncing := p.hostMgr.ResolveDebouncedWidth(snap.ID, true, req.PanelW, c.Now())
		if debouncing {
			c.AnimationFrame()
		}

		blurred := p.hostMgr.IsAppBlurred()
		p.hostMgr.mu.Lock()
		rt := p.hostMgr.ensureCardLocked(snap.ID)
		panelWV := rt.panelWV
		needRebuild := req.Shown && !blurred && (factoryChanged || (rt.movedToPanel && (panelWV == nil || panelWV.IsDestroyed())))
		p.hostMgr.mu.Unlock()
		if needRebuild {
			p.hostMgr.MoveToPanelForSession(sid, snap.ID)
		}

		p.hostMgr.mu.Lock()
		rt = p.hostMgr.ensureCardLocked(snap.ID)
		panelWV = rt.panelWV
		posterBmp := rt.posterBmp
		tweakOpen := rt.tweakOpen
		p.hostMgr.mu.Unlock()

		hasTweaks := snap.Tweak != nil && len(snap.Tweak.Groups) > 0

		// 面板顶栏。
		ui.Row(c.Key("preview-panel-hdr-"+snap.ID)).FillWidth().Height(38).Shrink(0).
			Padding(0, theme.Space10).Gap(theme.Space6).AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(pal.LineSoft).Children(func() {
			ui.Icon(c, icons.LayoutGrid).Size(14, 14).TextColor(pal.Accent).Shrink(0)
			ui.Text(c, snap.Title).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).
				TextColor(pal.Ink).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
			if hasTweaks {
				action.Button(c, pal, action.ButtonSpec{
					Key: "preview-panel-tweak-" + snap.ID, Label: m.PreviewWebTweakToggle(),
					Icon: icons.Sliders, Tone: action.ToneGhost, Size: action.SizeXS,
					OnClick: func() {
						p.hostMgr.mu.Lock()
						p.hostMgr.ensureCardLocked(snap.ID).tweakOpen = !tweakOpen
						p.hostMgr.mu.Unlock()
						c.Invalidate()
					},
				})
			}
			action.IconButton(c, pal, action.IconSpec{
				Key: "preview-panel-copy-" + snap.ID, Icon: icons.Copy,
				Label: m.PreviewWebCopyFullPage(), Tooltip: m.PreviewWebCopyFullPage(),
				Size: theme.HeightSM, IconSize: 13, ShrinkZero: true,
				OnClick: func() { p.copyFullPageAsync(snap.ID, m) },
			})
			action.Button(c, pal, action.ButtonSpec{
				Key: "preview-panel-return-" + snap.ID, Label: m.PreviewWebReturnToChat(),
				Tone: action.ToneOutline, Size: action.SizeXS,
				OnClick: func() {
					p.hostMgr.ReturnFromPanel(snap.ID)
					p.mu.Lock()
					delete(p.panelSnapMap, sid)
					p.mu.Unlock()
					c.Invalidate()
				},
			})
		})

		if req.Shown && !blurred && panelWV != nil && !panelWV.IsDestroyed() && panelWV.WebView() != nil {
			wvHost := ui.Column(c.Key("preview-panel-wv-wrap-" + snap.ID)).Grow(1).MinHeight(0).FillWidth()
			wvHost.ObserveInput(func(ev ui.InputEvent) {
				if isRealGestureEvent(ev) {
					p.hostMgr.MarkUserGesture(snap.ID)
				}
			})
			if wvHost.PressedInside() || wvHost.Pressed() || wvHost.Clicked() {
				p.hostMgr.MarkUserGesture(snap.ID)
			}
			wvHost.Children(func() {
				wvEl := ui.WebView(c.Key("preview-panel-wv-"+snap.ID), panelWV.WebView()).Grow(1).MinHeight(0).FillWidth()
				if wvEl.PressedInside() || wvEl.Pressed() || wvEl.Clicked() {
					p.hostMgr.MarkUserGesture(snap.ID)
				}
			})
		} else {
			ui.Column(c.Key("preview-panel-fb-" + snap.ID)).Grow(1).MinHeight(0).FillWidth().
				Justify(ui.Center).AlignItems(ui.Center).Padding(theme.Space20).Children(func() {
				if posterBmp != nil {
					ui.Image(c, posterBmp).MaxWidth(max(req.PanelW-32, 240))
				}
				sub := m.PreviewWebUnavailable()
				if blurred {
					sub = m.PreviewWebPausedBlur()
				}
				ui.Text(c, sub).FontSize(theme.FontCaption).TextColor(pal.InkMuted)
			})
		}

		if hasTweaks && tweakOpen {
			p.buildTweakBar(c, pal, m, "preview-panel-"+snap.ID, snap)
		}
	})
}

func findOpenPreviewPopout(a *state.App, kind state.PanelTabKind, sid string) *state.PanelPopoutWindow {
	if a == nil {
		return nil
	}
	sid = strings.TrimSpace(sid)
	var fallback *state.PanelPopoutWindow
	for _, pw := range a.PanelWindows {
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

func (p *Plugin) openInRightPanel(c *ui.Context, snap domain.Snapshot) {
	p.hostMgr.MoveToPanelForSession(snap.SessionID, snap.ID)
	p.mu.Lock()
	p.panelSnapMap[snap.SessionID] = snap.ID
	p.mu.Unlock()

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
			if c != nil {
				c.Invalidate()
			}
			return
		}
		if existing := a.FindPanelTabByKind(kind); existing != nil {
			a.DropActiveStartTab()
			a.PanelOpen = true
			a.ActivePanelTabID = existing.Id
			existing.Title = snap.Title
		} else {
			a.NextPanelTabID++
			tab := &state.PanelTab{
				Id:    a.NextPanelTabID,
				Kind:  kind,
				Title: snap.Title,
			}
			a.PanelOpen = true
			a.InsertPanelTab(tab)
		}
		if a.Bus.SyncCurrentSessionPanelPersistence != nil {
			a.Bus.SyncCurrentSessionPanelPersistence()
		}
	}
	if c != nil {
		c.Invalidate()
	}
}
