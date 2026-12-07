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

	snapID := p.panelSnapFor(sid)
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
		rt := p.hostMgr.cardSnapshot(snap.ID)
		panelWV := rt.panelWV
		needRebuild := req.Shown && !blurred && (factoryChanged || (rt.movedToPanel && (panelWV == nil || panelWV.IsDestroyed())))
		if needRebuild {
			p.hostMgr.MoveToPanelForSession(sid, snap.ID)
		}

		rt = p.hostMgr.cardSnapshot(snap.ID)
		panelWV = rt.panelWV
		posterBmp := rt.posterBmp
		tweakOpen := rt.tweakOpen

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
						p.hostMgr.setTweakOpen(snap.ID, !tweakOpen)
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
					p.panelSnapMap.Delete(sid)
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

func (p *Plugin) openInRightPanel(c *ui.Context, snap domain.Snapshot) {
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
			if c != nil {
				c.Invalidate()
			}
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
	}
	if c != nil {
		c.Invalidate()
	}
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
func (p *Plugin) OpenSnapshotInPanel(c *ui.Context, sessionID, snapID string) {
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
	p.openInRightPanel(c, snap)
}
