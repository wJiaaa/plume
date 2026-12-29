// host.go 定义协作外部插件协议门面 Host，匿名内嵌 L3 唯一原生协作服务 *turnctl/collab.Service，
// 零 1:1 透传外壳，仅补充插件目录角色同步与原生协作面板调度。
package collab

import (
	"slices"
	"strings"
	"sync/atomic"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/shell/sessionctl"
	"plume/internal/app/shell/turnctl"
	turncollab "plume/internal/app/shell/turnctl/collab"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/delivery/rolepolicy"
	wt "plume/internal/core/workspace/gitutil/worktree"
	"plume/internal/infra/locales"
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
	SubagentTabs         *turnhost.SubagentTabBinder
	WorktreeCoord        *wt.Coordinator
	PluginRuntime        func() *pluginruntime.Runtime
	StartTurn            StartTurnFunc
	Panels               PanelBridge
	OpenSplitSession     func(sessionID string) bool
	ReloadSessions       func()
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
	subagentTabs        *turnhost.SubagentTabBinder
	detachPluginRuntime atomic.Pointer[func()]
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
		// 因为 turnctl/collab 不依赖 mygo/ui，所以由组合门面在主线程将超限事件渲染为 Toast。
		OnAutoWakeLimitHit: func(sessionID, title string, limit int, onJump func()) {
			if h.app == nil {
				return
			}
			h.app.PushToast(ui.Toast{
				ID:       "collab-autowake-limit-" + sessionID,
				Type:     "warning",
				Action:   locales.AppToastJump(),
				Title:    locales.CollabChainQuotaHitToast(title, limit),
				OnAction: onJump,
			})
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
