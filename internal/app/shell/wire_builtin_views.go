// wire_builtin_views.go 是全部 21 项内置原生视图（V01–V27 不含已迁出市场的原 V03–V04、V15–V16/V15b、V17、V19–V20，另含 V13b）在生产代码中的唯一静态注册位置。
// 每个槽位只声明 (PluginID, Slot, SlotID) 键并绑定对应宿主包导出的受控依赖工厂与真实渲染函数，不承载任何业务逻辑。
package shell

import (
	"errors"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/chat/composer"
	viewsbots "plume/internal/app/pluginviews/collab/bots"
	viewssessions "plume/internal/app/pluginviews/collab/sessions"
	viewssidechat "plume/internal/app/pluginviews/collab/sidechat"
	viewsspawn "plume/internal/app/pluginviews/collab/spawnsession"
	viewssubagents "plume/internal/app/pluginviews/collab/subagents"
	viewsimage "plume/internal/app/pluginviews/ops/image"
	viewsusage "plume/internal/app/pluginviews/ops/usage"
	viewworktree "plume/internal/app/pluginviews/vcs/worktree"
	viewsbrowser "plume/internal/app/pluginviews/web/browser"
	"plume/internal/app/shell/pluginui"
	"plume/internal/app/state"
	"plume/internal/core/session"
	collabbots "plume/internal/plugin/builtin/collab/bots"
	collabsessions "plume/internal/plugin/builtin/collab/sessions"
	collabsidechat "plume/internal/plugin/builtin/collab/sidechat"
	collabspawnsession "plume/internal/plugin/builtin/collab/spawnsession"
	collabsubagents "plume/internal/plugin/builtin/collab/subagents"
	opsimage "plume/internal/plugin/builtin/ops/image"
	opsusage "plume/internal/plugin/builtin/ops/usage"
	vcsworktree "plume/internal/plugin/builtin/vcs/worktree"
	webbrowser "plume/internal/plugin/builtin/web/browser"
	webpreview "plume/internal/plugin/builtin/web/preview"
	"plume/internal/ui/engines/pluginsurface"
)

// bindBuiltinNativeViews 在 pluginui.Manager 上一次性静态登记全部 21 项内置插件原生视图入口（V01–V27 不含已迁出市场的原 V03–V04、V15–V16/V15b、V17、V19–V20，另含 V13b）。
func (a *app) bindBuiltinNativeViews(mgr *pluginui.Manager) error {
	if a == nil || mgr == nil {
		return pluginui.ErrManagerClosed
	}
	reg := func(pid string, slot pluginapi.UISlotKind, slotID string, fn pluginui.NativeViewRenderer) error {
		return mgr.RegisterNativeView(pluginui.NativeViewKey{PluginID: pid, Slot: slot, SlotID: slotID}, fn)
	}

	wtDeps := viewworktree.Deps{
		Reveal:            func(sid string) error { return a.sessions.RevealWorktreePath(sid, false) },
		RevealRoot:        func(sid string) error { return a.sessions.RevealWorktreePath(sid, true) },
		NotifyError:       a.actions.PushErrorToast,
		UIFontSize:        a.Prefs.FontSizeValue,
		ApplyDiffComments: a.turns.ApplyWorktreeDiffComments,
		PickRootDir:       a.sessions.PickWorktreeRootDir,
		ArchiveSession:    a.sessions.ArchiveWorktreeSession,
	}
	subOverlay := func(v pluginsurface.View) func(bool) {
		return func(open bool) { mgr.SetSurfaceOverlayOpen(v.SurfaceID, open) }
	}

	return errors.Join(
		// V01–V02：工作树
		reg(vcsworktree.PluginID, pluginapi.UISlotComposerChip, vcsworktree.ComposerChipSlotID, func(v pluginsurface.View) {
			viewworktree.BuildChip(v, wtDeps)
		}),
		reg(vcsworktree.PluginID, pluginapi.UISlotNativeSettings, vcsworktree.SettingsSlotID, func(v pluginsurface.View) {
			viewworktree.BuildSettings(v, wtDeps)
		}),

		// V05–V14 及 V13b：协作会话、派生、侧聊与子智能体
		reg(collabsessions.PluginID, pluginapi.UISlotToolCard, collabsessions.SendMessageCardSlotID, func(v pluginsurface.View) {
			viewssessions.BuildReceipt(v, a.collab.NewSessionsViewDeps())
		}),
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

		// V26–V27：「拍档」主页、顶行页头与左栏；通用能力走 NativeHost，动物头像作为拍档专属依赖单独注入
		reg(collabbots.PluginID, pluginapi.UISlotPage, collabbots.RailPageID, func(v pluginsurface.View) {
			av := a.collab.AnimalAvatars()
			viewsbots.BuildPage(v, viewsbots.Deps{
				NativeHost:   a.collab.NativeHost(v),
				Avatar:       viewsbots.AvatarHost{Keys: av.Keys, Bitmap: av.Bitmap, Name: av.Name},
				HostedHeader: true,
			})
		}),
		func() error {
			a.registerRailPageHeader(collabbots.PluginID, collabbots.RailPageID, func(v pluginsurface.View) {
				av := a.collab.AnimalAvatars()
				viewsbots.BuildTopHeader(v, viewsbots.Deps{
					NativeHost:   a.collab.NativeHost(v),
					Avatar:       viewsbots.AvatarHost{Keys: av.Keys, Bitmap: av.Bitmap, Name: av.Name},
					HostedHeader: true,
				})
			})
			return nil
		}(),
		reg(collabbots.PluginID, pluginapi.UISlotPageSidebar, collabbots.SidebarSlotID, func(v pluginsurface.View) {
			av := a.collab.AnimalAvatars()
			viewsbots.BuildSidebar(v, viewsbots.Deps{
				NativeHost: a.collab.NativeHost(v),
				Avatar:     viewsbots.AvatarHost{Keys: av.Keys, Bitmap: av.Bitmap, Name: av.Name},
			})
		}),

		// V21–V25：网页预览、内置浏览器与使用统计设置页
		reg(webpreview.PluginID, pluginapi.UISlotToolCard, webpreview.CardSlotID, a.web.BuildPreviewCard),
		reg(webpreview.PluginID, pluginapi.UISlotPanel, webpreview.PanelSlotID, a.web.BuildPreviewPanel),
		reg(webbrowser.PluginID, pluginapi.UISlotPanel, webbrowser.PanelSlotID, a.web.BuildBrowserPanel),
		reg(webbrowser.PluginID, pluginapi.UISlotNativeSettings, webbrowser.SettingsSlotID, viewsbrowser.BuildSettings),
		reg(opsusage.PluginID, pluginapi.UISlotSettings, opsusage.SettingsSlotID, func(v pluginsurface.View) {
			viewsusage.BuildSettings(v, a.actions.UsageDeps())
		}),
	)
}

// openHiddenStandaloneSession 在不破坏 IsHiddenSubsession 主舞台隔离的前提下，
// 将指向 plume.bots 独立会话的跨会话来信跳转路由至拍档独立页并聚焦对应拍档。
func (a *app) openHiddenStandaloneSession(sessionID string) bool {
	if a == nil {
		return false
	}
	sid := strings.TrimSpace(sessionID)
	sum, ok := a.FindSession(sid)
	if !ok || sum.SessionKind() != session.SessionKindStandalone || strings.TrimSpace(sum.Owner) != collabbots.PluginID {
		return false
	}
	pageID := "ext:" + collabbots.PluginID + ":" + collabbots.RailPageID
	if a.extUI == nil || !a.extUI.HasRailPage(pageID) {
		return false
	}
	viewsbots.FocusSession(state.MainWindowID, sid)
	a.actions.OpenRailPage(pageID)
	return true
}
