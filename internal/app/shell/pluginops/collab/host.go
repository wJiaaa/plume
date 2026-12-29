// host.go 定义外部插件协作协议适配器 Host，将插件目录角色策略与 capext 能力动作桥接至唯一原生协作服务 *turnctl/collab.Service（零 UI 依赖与零互斥锁）。
package collab

import (
	"slices"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	turncollab "plume/internal/app/shell/turnctl/collab"
	"plume/internal/app/state"
	"plume/internal/core/agent/delivery/rolepolicy"
	wt "plume/internal/core/workspace/gitutil/worktree"
	pluginruntime "plume/internal/plugin/runtime"
)

const sideChatModuleID = "plume.side-chat"

// Deps 汇集构造外部插件协作协议适配器所需的最小底层依赖。
type Deps struct {
	Service       *turncollab.Service
	Runtime       *state.Runtime
	WorktreeCoord *wt.Coordinator
}

// Host 面向外部插件运行期暴露目录角色策略同步与 capext 能力绑定，不持有 UI 状态或原生面板调度。
type Host struct {
	svc           *turncollab.Service
	rt            *state.Runtime
	worktreeCoord *wt.Coordinator
}

// New 构造外部插件协作协议适配器。
func New(deps Deps) *Host {
	return &Host{
		svc:           deps.Service,
		rt:            deps.Runtime,
		worktreeCoord: deps.WorktreeCoord,
	}
}

// SyncAssistantPolicies 从插件目录快照将 manifest.assistantPolicy.denyBuiltinTools 与 manifest.roles 同步到角色策略宿主。
func (h *Host) SyncAssistantPolicies(pluginRT *pluginruntime.Runtime) {
	if h == nil || h.svc == nil || h.svc.RolePolicies() == nil {
		return
	}
	if pluginRT == nil {
		h.svc.RolePolicies().SetOwnerDenyBuiltins(nil)
		h.svc.RolePolicies().SetDeclaredRoles(nil)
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
	h.svc.RolePolicies().SetOwnerDenyBuiltins(denyByOwner)
	h.svc.RolePolicies().SetDeclaredRoles(declaredByOwner)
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
