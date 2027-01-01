// publish_url.go 承担插件 ui.publish 通用代际核验与分发、安全外链校验/路由，以及插件独立页与槽位导航。
package actions

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/app/shell/pluginui"
	statewf "plume/internal/app/state/workflow"
)

// Publish 接收带真实实例代际标签的 ui.publish 视图事件：
// 先经 pluginruntime.Runtime 核验当前活跃实例代际，再分发至 htmlhost.Manager 的隔离 HTML 与 TSX 视图。
func (h *Host) Publish(pluginID, instanceGeneration string, body pluginapi.UIPublishBody) {
	if h == nil || h.closed.Load() {
		return
	}
	if rt := h.pluginRT(); rt != nil {
		if _, ok := rt.MatchInstanceGenTag(pluginID, instanceGeneration); !ok {
			return
		}
	}
	if mgr := h.pluginUIMgr(); mgr != nil {
		mgr.DispatchHTMLPublishEvent(pluginID, instanceGeneration, body)
		mgr.DispatchTSXPublishEvent(pluginID, instanceGeneration, body)
	}
}

// HasEnabledPluginCapability 基于运行时目录快照核验指定插件处于启用态且声明了目标能力。
func (h *Host) HasEnabledPluginCapability(pluginID string, cap pluginapi.Capability) bool {
	pid := strings.TrimSpace(pluginID)
	want := strings.TrimSpace(string(cap))
	if h == nil || pid == "" || want == "" {
		return false
	}
	entry, ok := pluginCatalogEntry(h.pluginRT(), pid)
	return ok && entry.Status == "enabled" && slices.Contains(entry.Capabilities, want)
}

func (h *Host) requireMediaRefsCapability(pluginID string, rawRefs []any, contextLabel string) error {
	if !hasNonEmptyRefItems(rawRefs) {
		return nil
	}
	// 运行时不可用时按 fail-closed 拒绝，避免空指针旁路绕过媒体能力门控。
	if h == nil || h.pluginRT() == nil {
		return pluginapi.NewError(pluginapi.CodePermissionDenied, contextLabel+" requires media.rw capability")
	}
	if h.HasEnabledPluginCapability(pluginID, pluginapi.CapMediaRW) {
		return nil
	}
	if h.HasEnabledPluginCapability(pluginID, pluginapi.CapScreenCapture) && allScreenCaptureMediaRefs(rawRefs) {
		return nil
	}
	return pluginapi.NewError(pluginapi.CodePermissionDenied, contextLabel+" requires media.rw capability")
}

func allScreenCaptureMediaRefs(rawRefs []any) bool {
	found := false
	for _, item := range rawRefs {
		ref, ok := item.(string)
		if !ok {
			continue
		}
		trimmed := strings.TrimSpace(ref)
		if trimmed == "" {
			continue
		}
		if !strings.HasPrefix(trimmed, "media://_screencap/") {
			return false
		}
		found = true
	}
	return found
}

// ValidateSafeExternalURL 严格校验外链协议，仅放行具备有效 Host 的 http:// 与 https://，
// 拦截 file://、smb://、UNC 与脚本协议。
func ValidateSafeExternalURL(rawURL string) (string, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", errors.New("empty external url")
	}
	if strings.HasPrefix(trimmed, `\\`) || strings.HasPrefix(trimmed, "//") {
		return "", fmt.Errorf("blocked unsafe external url: %q", trimmed)
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid external url: %w", err)
	}
	if scheme := strings.ToLower(strings.TrimSpace(u.Scheme)); scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("blocked unsafe url scheme %q: only http/https allowed", u.Scheme)
	}
	if strings.TrimSpace(u.Host) == "" {
		return "", fmt.Errorf("invalid external url without host: %q", trimmed)
	}
	return trimmed, nil
}

// DefaultOpenExternalURL 在校验 http/https 安全协议后使用自定义外链回调或原生 Shell 打开外链。
func (h *Host) DefaultOpenExternalURL(rawURL, _ string, _ bool) error {
	cleanURL, err := ValidateSafeExternalURL(rawURL)
	if err != nil {
		return err
	}
	if h != nil {
		if fnPtr := h.openExternal.Load(); fnPtr != nil && *fnPtr != nil {
			return (*fnPtr)(cleanURL)
		}
	}
	if h.mainWindow() != nil {
		return mygo.Shell.OpenExternal(cleanURL)
	}
	return nil
}

// OpenURL 统一执行外链与本地单 .html 协议白名单检查，严格按
// 「外部已启用 link_opener > 本体原生浏览器（启用且开启默认内开） > 系统浏览器」优先级路由；
// 在异步 UI 运行态将插件 RPC 与原生建页卸载至后台，避免 win.NewWebView -> MyGo.onMain 与 UI 主线程互等超时。
func (h *Host) OpenURL(rawURL, sessionID string, forceExternal bool) error {
	_, isLocal, err := webpage.ValidateOpenURLScheme(rawURL)
	if err != nil {
		return err
	}
	if isLocal && forceExternal {
		return &webpage.SchemeBlockedError{Scheme: "file", RawURL: rawURL}
	}
	// 异步 UI 生命周期已关停时直接丢弃外链路由，绝不回退主线程同步阻塞 RPC 或拉起外部浏览器。
	if rt := h.rt; rt != nil && rt.IsAsyncUI() && !rt.AcceptsDispatch() {
		return nil
	}
	extUI := h.extUI()
	hasExt := extUI != nil && !forceExternal && extUI.HasLinkOpener()
	nativeOpen := h.deps.NativeOpenLink
	hasNative := nativeOpen != nil && !forceExternal
	if hasExt || hasNative {
		if rt := h.rt; rt != nil && rt.AcceptsDispatch() {
			h.spawnOpenURL(extUI, nativeOpen, hasExt, hasNative, rawURL, sessionID, isLocal)
			return nil
		}
		if handled, oErr := tryOpenURLSync(extUI, nativeOpen, hasExt, hasNative, rawURL, sessionID); handled {
			return oErr
		}
	}
	if isLocal {
		return &webpage.SchemeBlockedError{Scheme: "file", RawURL: rawURL}
	}
	return h.DefaultOpenExternalURL(rawURL, sessionID, forceExternal)
}

func (h *Host) spawnOpenURL(
	extUI *pluginui.ExternalUIAdapter,
	nativeOpen func(rawURL, sessionID string, forceExternal bool) (bool, error),
	hasExt, hasNative bool,
	rawURL, sessionID string,
	isLocal bool,
) {
	rt := h.rt
	rt.Spawn(func() {
		if handled, oErr := tryOpenURLSync(extUI, nativeOpen, hasExt, hasNative, rawURL, sessionID); handled {
			if oErr != nil {
				h.PushErrorToast(oErr.Error())
			}
			return
		}
		if isLocal {
			h.PushErrorToast((&webpage.SchemeBlockedError{Scheme: "file", RawURL: rawURL}).Error())
			return
		}
		rt.PostUI(func() {
			if dErr := h.DefaultOpenExternalURL(rawURL, sessionID, false); dErr != nil {
				h.PushErrorToast(dErr.Error())
			}
		})
	})
}

func tryOpenURLSync(
	extUI *pluginui.ExternalUIAdapter,
	nativeOpen func(rawURL, sessionID string, forceExternal bool) (bool, error),
	hasExt, hasNative bool,
	rawURL, sessionID string,
) (bool, error) {
	if hasExt {
		if handled, oErr := extUI.OpenLink(rawURL, sessionID, false); handled {
			return true, oErr
		}
	}
	if hasNative {
		if handled, nErr := nativeOpen(rawURL, sessionID, false); handled {
			return true, nErr
		}
	}
	return false, nil
}

// OpenExternalURL 供已完成进程内受信任交互核验的原生 TSX 宿主在后台协程安全打开外链；
// 经 Runtime.CallUI 切回主线程执行统一协议白名单校验与系统打开，并在宿主关闭时立即中断。
func (h *Host) OpenExternalURL(ctx context.Context, rawURL, sessionID string) error {
	if h == nil || h.rt == nil {
		return errors.New("host runtime unavailable")
	}
	if h.closed.Load() {
		return context.Canceled
	}
	if ctx == nil {
		ctx = context.Background()
	}
	callCtx, cancelCall := context.WithCancel(ctx)
	stopWatch := context.AfterFunc(h.workCtx(), cancelCall)
	defer func() {
		stopWatch()
		cancelCall()
	}()
	var openErr error
	if !h.rt.CallUI(callCtx, func() {
		openErr = h.OpenURL(rawURL, sessionID, true)
	}) {
		return uiDispatchErr(callCtx)
	}
	return openErr
}

// ResolveActiveRailPageID 以纯只读方式解析主窗当前激活的插件独立页标识；
// 处于扩展中心或目标页已注销时仅返回空串，不在布局计算阶段修改任何状态（须在 UI 主线程调用）。
func (h *Host) ResolveActiveRailPageID() string {
	if h == nil || h.deps.App == nil {
		return ""
	}
	app := h.deps.App
	if app.AgentRuntime.SidebarNav.IsExtensions() {
		return ""
	}
	pageID := app.MainWindow().ActivePluginRailPage
	if extUI := h.extUI(); pageID != "" && extUI != nil && extUI.HasRailPage(pageID) {
		return pageID
	}
	return ""
}

// ReconcileActiveRailPage 在插件停用、卸载或目录对账后核验当前主窗插件独立页是否仍已注册；
// 若已注销则显式退出独立页并同步 StageNav，消除 layoutMemo 内的惰性写副作用（须在 UI 主线程调用）。
func (h *Host) ReconcileActiveRailPage() {
	if h == nil || h.deps.App == nil {
		return
	}
	pageID := h.deps.App.MainWindow().ActivePluginRailPage
	if pageID == "" {
		return
	}
	if extUI := h.extUI(); extUI != nil && extUI.HasRailPage(pageID) {
		return
	}
	h.deps.App.LeavePluginRailPage()
}

// OpenRailPage 切换主窗至指定插件活动栏独立页并广播舞台导航与侧栏变更信号（须在 UI 主线程调用）。
func (h *Host) OpenRailPage(pageID string) {
	clean := strings.TrimSpace(pageID)
	if h == nil || h.deps.App == nil || clean == "" {
		return
	}
	h.deps.App.OpenPluginRailPage(clean)
	h.deps.App.SidebarSignals().BumpShortcuts()
}

// CanOpenPluginEntry 报告目标已启用插件是否存在可一键直达的主交互入口（独立页、模态窗或右侧面板）。
func (h *Host) CanOpenPluginEntry(pluginID string) bool {
	if h == nil {
		return false
	}
	extUI := h.extUI()
	if extUI == nil {
		return false
	}
	_, _, ok := extUI.PrimaryOpenTarget(pluginID)
	return ok
}

// OpenPluginEntry 打开已启用插件的首选交互入口（按独立页 > 原生模态窗 > 右侧面板路由，须在 UI 主线程调用）。
func (h *Host) OpenPluginEntry(pluginID string) bool {
	if h == nil || h.deps.App == nil {
		return false
	}
	extUI := h.extUI()
	if extUI == nil {
		return false
	}
	kind, target, ok := extUI.PrimaryOpenTarget(pluginID)
	if !ok {
		return false
	}
	switch kind {
	case pluginapi.UISlotPage:
		h.deps.App.AgentRuntime.LeaveExtensions()
		h.OpenRailPage(target)
		return true
	case pluginapi.UISlotModal:
		return extUI.OpenNativeModal(strings.TrimSpace(pluginID), target)
	case pluginapi.UISlotPanel:
		if h.deps.LaunchPanelKind == nil {
			return false
		}
		h.deps.App.AgentRuntime.LeaveExtensions()
		h.deps.App.LeavePluginRailPage()
		h.deps.App.SyncStageNav()
		h.deps.App.SidebarSignals().BumpShortcuts()
		h.deps.LaunchPanelKind(statewf.PanelTabKind(target))
		return true
	default:
		return false
	}
}

// OpenPluginSlot 按插件起始页导航优先路由目标槽位；未命中时回落至校验归属的右侧面板槽位（须在 UI 主线程调用）。
func (h *Host) OpenPluginSlot(pluginID, slotID string) {
	slot := strings.TrimSpace(slotID)
	if h == nil || slot == "" {
		return
	}
	if extUI := h.extUI(); extUI != nil {
		nav := pluginui.StartPaneNavigator{
			OpenRailPage: h.OpenRailPage,
			OpenPanelKind: func(kind string) {
				if h.deps.LaunchPanelKind != nil {
					h.deps.LaunchPanelKind(statewf.PanelTabKind(kind))
				}
			},
			OpenSession: func(sid string) {
				if h.deps.OpenSession != nil {
					h.deps.OpenSession(sid)
				}
			},
			OpenURL: func(rawURL string) {
				// 起始页槽位点击触发外链导航时错误交由外链处理器或静默降级，不阻塞点击回调。
				_ = h.OpenURL(rawURL, h.activeSessionIDOnUI(), false)
			},
		}
		if extUI.NavigateStartPaneTarget(pluginui.StartPaneTarget{PluginID: pluginID, SlotID: slot}, nav) {
			return
		}
	}
	if kind := h.ResolvePanelKind(pluginID, slot); kind != "" && h.deps.LaunchPanelKind != nil {
		h.deps.LaunchPanelKind(kind)
	}
}

// OpenHostRailPageIfRegistered 仅在目标归属当前 pluginID 且命中已注册独立页（且非面板标签）时导航。
// 须在 UI 主线程调用。
func (h *Host) OpenHostRailPageIfRegistered(pluginID, target string) bool {
	extUI := h.extUI()
	if extUI == nil {
		return false
	}
	extKey, ok := qualifyOwnedExtTarget(pluginID, target)
	if !ok || extUI.HasPanelKind(extKey) || !extUI.HasRailPage(extKey) {
		return false
	}
	h.OpenRailPage(extKey)
	return true
}
