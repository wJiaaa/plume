// host.go 定义协作外部插件协议门面 Host，匿名内嵌 L3 唯一原生协作服务 *turnctl/collab.Service，
// 零 1:1 透传外壳，仅补充插件目录角色同步、原生协作面板调度与外部插件 UI RPC 辅助。
package collab

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	chattranscript "plume/internal/app/chat/transcript"
	"plume/internal/app/shell/sessionctl"
	"plume/internal/app/shell/turnctl"
	turncollab "plume/internal/app/shell/turnctl/collab"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/delivery/rolepolicy"
	wt "plume/internal/core/workspace/gitutil/worktree"
	pluginruntime "plume/internal/plugin/runtime"
)

const (
	sideChatModuleID  = "plume.side-chat"
	subagentsModuleID = "plume.subagents"
)

// StartTurnFunc 复用 L3 唯一原生发轮签名类型。
type StartTurnFunc = turncollab.StartTurnFunc

// HubControllerBinder 复用 L3 唯一 CollabHub 绑定签名类型。
type HubControllerBinder = turncollab.HubControllerBinder

// Deps 汇集构造协作插件门面及其底层 L3 原生协作服务所需的依赖。
type Deps struct {
	App                  *state.App
	Runtime              *state.Runtime
	DataDir              string
	Sessions             *sessionctl.Controller
	Turns                *turnctl.Controller
	Transcript           *chattranscript.Host
	ChooseModelForPane   func(pane *state.ChatPane, modelIndex int)
	SubagentTabs         *turnhost.SubagentTabBinder
	WorktreeCoord        *wt.Coordinator
	PluginRuntime        func() *pluginruntime.Runtime
	StartTurn            StartTurnFunc
	Panels               PanelBridge
	OpenSplitSession     func(sessionID string) bool
	OpenRailPage         func(pageID string)
	ReloadSessions       func()
	AttachmentStrip      func(key string, paths func() []string, onRemove func(path string))
	ListRow              ListRowFunc
	IsModuleEnabled      func(moduleID string) bool
	OnOfferDismiss       func(owner, sessionID, offerID string)
	OnSessionTruncated   turncollab.TruncateCallback
	OnSelectSubagentTask func(ref statewf.PanelTabRef, parentID, taskID string)
	OnStopSubagentTask   func(parentID, taskID string)
	OnBindSideChatTab    func(tabID int, childSessionID string)
}

// Host 匿名内嵌 *turncollab.Service 作为唯一协作内核，并承载原生协作面板路由与外部插件协议适配。
type Host struct {
	*turncollab.Service
	deps                Deps
	app                 *state.App
	rt                  *state.Runtime
	sessions            *sessionctl.Controller
	turns               *turnctl.Controller
	transcript          *chattranscript.Host
	subagentTabs        *turnhost.SubagentTabBinder
	detachPluginRuntime atomic.Pointer[func()]
	// avatars 缓存解码后的内置动物头像位图，只在 UI 主线程读写。
	avatars map[string]*ui.Bitmap
}

// New 构造协作插件门面并初始化底层唯一的 L3 原生协作服务。
func New(deps Deps) *Host {
	rt := deps.Runtime
	if rt == nil && deps.App != nil {
		rt = deps.App.RT
	}
	h := &Host{
		deps:         deps,
		app:          deps.App,
		rt:           rt,
		sessions:     deps.Sessions,
		turns:        deps.Turns,
		transcript:   deps.Transcript,
		subagentTabs: deps.SubagentTabs,
	}
	h.Service = turncollab.New(turncollab.Deps{
		App:            deps.App,
		Runtime:        rt,
		DataDir:        deps.DataDir,
		Sessions:       deps.Sessions,
		Turns:          deps.Turns,
		SubagentTabs:   deps.SubagentTabs,
		WorktreeCoord:  deps.WorktreeCoord,
		StartTurn:      deps.StartTurn,
		ReloadSessions: deps.ReloadSessions,
		OnOfferDismiss: func(owner, sessionID, offerID string) {
			if h.deps.OnOfferDismiss != nil {
				h.deps.OnOfferDismiss(owner, sessionID, offerID)
			}
		},
		IsSideChatOwner: func(owner string) bool {
			return strings.EqualFold(strings.TrimSpace(owner), sideChatModuleID)
		},
	})
	return h
}

// SyncAssistantPolicies 从插件目录快照将 manifest.assistantPolicy.denyBuiltinTools 与 manifest.roles 同步到 L3 角色策略宿主。
func (h *Host) SyncAssistantPolicies(pluginRT *pluginruntime.Runtime) {
	if h == nil || h.RolePolicies() == nil {
		return
	}
	if pluginRT == nil {
		h.RolePolicies().SetOwnerDenyBuiltins(nil)
		h.RolePolicies().SetDeclaredRoles(nil)
		return
	}
	snap := pluginRT.CatalogSnapshot()
	denyByOwner := make(map[string][]string)
	declaredByOwner := make(map[string][]rolepolicy.RoleSpec)
	for _, entry := range snap {
		if entry.Status != "enabled" {
			continue
		}
		if entry.AssistantPolicy != nil && len(entry.AssistantPolicy.DenyBuiltinTools) > 0 {
			denyByOwner[entry.ID] = entry.AssistantPolicy.DenyBuiltinTools
		}
		if len(entry.Roles) > 0 {
			specs := make([]rolepolicy.RoleSpec, 0, len(entry.Roles))
			for _, decl := range entry.Roles {
				specs = append(specs, roleDeclToPolicySpec(entry.ID, decl))
			}
			declaredByOwner[entry.ID] = specs
		}
	}
	h.RolePolicies().SetOwnerDenyBuiltins(denyByOwner)
	h.RolePolicies().SetDeclaredRoles(declaredByOwner)
}

func roleDeclToPolicySpec(owner string, decl pluginapi.RoleDecl) rolepolicy.RoleSpec {
	var deliveryTools []string
	if decl.AllowTools != nil {
		deliveryTools = turncollab.DeliveryToolsFromAllowlist(*decl.AllowTools)
	}
	return rolepolicy.RoleSpec{
		ID:                decl.ID,
		Owner:             owner,
		Duty:              decl.Duty,
		PersonaPolicy:     decl.PersonaPolicy,
		ReadOnly:          decl.ReadOnly,
		PermissionCeiling: decl.PermissionCeiling,
		MemoryAccess:      decl.MemoryAccess,
		Interactions:      slices.Clone(decl.Interactions),
		AllowTools:        rolepolicy.CloneStringSlicePtr(decl.AllowTools),
		DenyTools:         slices.Clone(decl.DenyTools),
		DeliveryTools:     deliveryTools,
	}
}

// InvokeRunningPluginUIRPC 仅在目标插件已有运行中实例代际时发起同步 UI RPC，避免触发冷启动。
func (h *Host) InvokeRunningPluginUIRPC(ctx context.Context, pluginID, surfaceID, sessionID, method string, payload any) {
	pRT := h.pluginRuntime()
	if pRT == nil {
		return
	}
	gen, ok := pRT.InstanceGeneration(pluginID)
	if !ok || gen == "" {
		return
	}
	argsRaw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	_, err = pRT.InvokeUIRPC(ctx, pluginID, "", 0, pluginapi.UIRPCRequest{
		SurfaceID: surfaceID,
		SessionID: sessionID,
		Method:    method,
		Args:      argsRaw,
	})
	logCollabErr(method, sessionID, err)
}

// InvokeUIRPCAsync 在受管后台协程中带 5 秒超时向协作插件发起 UI RPC。
func (h *Host) InvokeUIRPCAsync(pluginID, surfaceID, sessionID, method string, args map[string]any) {
	pRT := h.pluginRuntime()
	if pRT == nil {
		return
	}
	argsRaw, err := json.Marshal(args)
	if err != nil {
		logCollabErr(method, sessionID, err)
		return
	}
	h.spawnOp(5*time.Second, func(ctx context.Context, _ *state.Runtime) {
		_, rpcErr := pRT.InvokeUIRPC(ctx, pluginID, "", 0, pluginapi.UIRPCRequest{
			SurfaceID: surfaceID,
			SessionID: sessionID,
			Method:    method,
			Args:      argsRaw,
		})
		logCollabErr(method, sessionID, rpcErr)
	})
}

// Close 幂等撤销插件侧附加订阅并关闭底层唯一的 L3 原生协作服务。
func (h *Host) Close() {
	if h == nil {
		return
	}
	if detach := h.detachPluginRuntime.Swap(nil); detach != nil && *detach != nil {
		(*detach)()
	}
	if h.Service != nil {
		h.Service.Close()
	}
}

func (h *Host) pluginRuntime() *pluginruntime.Runtime {
	if h == nil || h.deps.PluginRuntime == nil {
		return nil
	}
	return h.deps.PluginRuntime()
}

func (h *Host) isPluginEnabled(pluginID string) bool {
	if h == nil || strings.TrimSpace(pluginID) == "" {
		return false
	}
	if h.deps.IsModuleEnabled != nil {
		return h.deps.IsModuleEnabled(pluginID)
	}
	if rt := h.pluginRuntime(); rt != nil {
		return rt.IsPluginEnabled(pluginID)
	}
	return false
}

func (h *Host) spawnOp(timeout time.Duration, fn func(ctx context.Context, rt *state.Runtime)) {
	if h == nil || h.rt == nil || fn == nil {
		return
	}
	rt := h.rt
	rt.Spawn(func() {
		ctx, cancel := context.WithTimeout(cmp.Or(rt.LifeCtx, context.Background()), timeout)
		defer cancel()
		fn(ctx, rt)
	})
}

func logCollabErr(op, id string, err error) {
	if err != nil && !errors.Is(err, context.Canceled) {
		log.Printf("%s %s warning: %v", op, id, err)
	}
}

func pluginCatalogEntry(pluginRT *pluginruntime.Runtime, pluginID string) (pluginruntime.PluginEntry, bool) {
	if pluginRT != nil && pluginID != "" {
		snap := pluginRT.CatalogSnapshot()
		if idx := slices.IndexFunc(snap, func(e pluginruntime.PluginEntry) bool { return e.ID == pluginID }); idx >= 0 {
			return snap[idx], true
		}
	}
	return pluginruntime.PluginEntry{}, false
}
