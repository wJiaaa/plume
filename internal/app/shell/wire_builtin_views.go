// wire_builtin_views.go 是全部 15 项内置原生视图（V06–V24 不含已退役 V05、已收归原生内置的 V01–V02/V25 与已迁出市场的原 V03–V04、V15–V16/V15b、V17、V19–V20、V26–V27，另含 V13b）在生产代码中的唯一静态注册位置。
// 每个槽位只声明 (PluginID, Slot, SlotID) 键并绑定对应宿主包导出的受控依赖工厂与真实渲染函数，不承载任何业务逻辑。
package shell

import (
	"errors"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/chat/composer"
	viewssidechat "plume/internal/app/pluginviews/collab/sidechat"
	viewsspawn "plume/internal/app/pluginviews/collab/spawnsession"
	viewssubagents "plume/internal/app/pluginviews/collab/subagents"
	viewsimage "plume/internal/app/pluginviews/ops/image"
	viewsbrowser "plume/internal/app/pluginviews/web/browser"
	"plume/internal/app/shell/pluginui"
	"plume/internal/core/session"
	collabsidechat "plume/internal/plugin/builtin/collab/sidechat"
	collabspawnsession "plume/internal/plugin/builtin/collab/spawnsession"
	collabsubagents "plume/internal/plugin/builtin/collab/subagents"
	opsimage "plume/internal/plugin/builtin/ops/image"
	webbrowser "plume/internal/plugin/builtin/web/browser"
	webpreview "plume/internal/plugin/builtin/web/preview"
	"plume/internal/ui/engines/pluginsurface"
)

// bindBuiltinNativeViews 在 pluginui.Manager 上一次性静态登记全部 15 项内置插件原生视图入口（V06–V24 不含已退役 V05、已收归原生内置的 V01–V02/V25 与已迁出市场的原 V03–V04、V15–V16/V15b、V17、V19–V20、V26–V27，另含 V13b）。
func (a *app) bindBuiltinNativeViews(mgr *pluginui.Manager) error {
	if a == nil || mgr == nil {
		return pluginui.ErrManagerClosed
	}
	reg := func(pid string, slot pluginapi.UISlotKind, slotID string, fn pluginui.NativeViewRenderer) error {
		return mgr.RegisterNativeView(pluginui.NativeViewKey{PluginID: pid, Slot: slot, SlotID: slotID}, fn)
	}

	subOverlay := func(v pluginsurface.View) func(bool) {
		return func(open bool) { mgr.SetSurfaceOverlayOpen(v.SurfaceID, open) }
	}

	return errors.Join(
		// V06–V14 及 V13b：协作派生、侧聊与子智能体
		reg(collabspawnsession.PluginID, pluginapi.UISlotRequestCard, collabspawnsession.OfferRequestSlotID, func(v pluginsurface.View) {
			viewsspawn.BuildOffer(v, a.collab.NewSpawnSessionViewDeps(v))
		}),
		reg(collabspawnsession.PluginID, pluginapi.UISlotToolCard, collabspawnsession.SpawnToolCardSlotID, func(v pluginsurface.View) {
			viewsspawn.BuildToolCard(v, a.collab.NewSpawnSessionViewDeps(v))
		}),
		reg(collabspawnsession.PluginID, pluginapi.UISlotComposerAbove, collabspawnsession.ComposerAboveSlotID, func(v pluginsurface.View) {
			viewsspawn.BuildComposer(v, a.collab.NewSpawnSessionViewDeps(v))
		}),
		reg(collabsidechat.PluginID, pluginapi.UISlotPanel, collabsidechat.PanelSlotID, func(v pluginsurface.View) {
			deps := a.collab.NewSideChatViewDeps(v)
			deps.BuildPendingComposer = func() { composer.BuildPendingChildComposer(&a.App) }
			viewssidechat.BuildPanel(v, deps)
		}),
		reg(collabsidechat.PluginID, pluginapi.UISlotToolCard, collabsidechat.DispatchCardSlotID, func(v pluginsurface.View) {
			viewssidechat.BuildDispatch(v, a.collab.NewSideChatViewDeps(v))
		}),
		reg(collabsidechat.PluginID, pluginapi.UISlotNativeSettings, collabsidechat.SettingsSlotID, func(v pluginsurface.View) {
			viewssidechat.BuildSettings(v, a.collab.NewSideChatViewDeps(v))
		}),
		reg(collabsubagents.PluginID, pluginapi.UISlotPanel, collabsubagents.PanelSlotID, func(v pluginsurface.View) {
			viewssubagents.BuildPanel(v, a.collab.NewSubagentsViewDeps(v, subOverlay(v)))
		}),
		reg(collabsubagents.PluginID, pluginapi.UISlotToolCard, collabsubagents.ToolCardSlotID, func(v pluginsurface.View) {
			viewssubagents.BuildTask(v, a.collab.NewSubagentsViewDeps(v, subOverlay(v)))
		}),
		reg(collabsubagents.PluginID, pluginapi.UISlotAgentDelivery, collabsubagents.DeliverySlotID, func(v pluginsurface.View) {
			viewssubagents.BuildDelivery(v, a.collab.NewSubagentsViewDeps(v, subOverlay(v)))
		}),
		reg(collabsubagents.PluginID, pluginapi.UISlotNativeSettings, collabsubagents.SettingsSlotID, func(v pluginsurface.View) {
			viewssubagents.BuildSettings(v, a.collab.NewSubagentsViewDeps(v, subOverlay(v)))
		}),

		// V18：对话流生图工具卡
		reg(opsimage.PluginID, pluginapi.UISlotToolCard, "image-card", func(v pluginsurface.View) {
			viewsimage.BuildCard(v, a.actions.ImageCardDeps(v))
		}),

		// V21–V24：网页预览与内置浏览器
		reg(webpreview.PluginID, pluginapi.UISlotToolCard, webpreview.CardSlotID, a.web.BuildPreviewCard),
		reg(webpreview.PluginID, pluginapi.UISlotPanel, webpreview.PanelSlotID, a.web.BuildPreviewPanel),
		reg(webbrowser.PluginID, pluginapi.UISlotPanel, webbrowser.PanelSlotID, a.web.BuildBrowserPanel),
		reg(webbrowser.PluginID, pluginapi.UISlotNativeSettings, webbrowser.SettingsSlotID, viewsbrowser.BuildSettings),
	)
}

// openHiddenStandaloneSession 在不破坏 IsHiddenSubsession 主舞台隔离的前提下打开插件名下的独立会话：
// 切到归属插件的独立页，并向它发布 session.focus_changed，由插件自己选中这个会话。插件没装或没有独立页时返回 false。
func (a *app) openHiddenStandaloneSession(sessionID string) bool {
	if a == nil || a.extUI == nil {
		return false
	}
	sid := strings.TrimSpace(sessionID)
	sum, ok := a.FindSession(sid)
	if !ok || sum.SessionKind() != session.SessionKindStandalone {
		return false
	}
	pageID := a.extUI.PluginRailPage(sum.Owner)
	if pageID == "" {
		return false
	}
	a.actions.OpenRailPage(pageID)
	a.sessions.PublishPaneFocusChanged(sid, "")
	return true
}
