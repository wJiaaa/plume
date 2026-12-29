// role_service.go 封装子智能体设置页基于 *subagent.RoleStore 的角色快照、目录投影、
// 增删改与工作区授权校验逻辑，避免设置域反向导入 shell/turnctl/collab/subagents。
package subagents

import (
	"errors"
	"strings"

	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/core/agent/delivery/rolepolicy"
	"plume/internal/core/agent/delivery/subagent"
)

// ErrRoleStoreUnavailable 表示宿主尚未就绪子智能体角色存储。
var ErrRoleStoreUnavailable = errors.New("subagents role store unavailable")

// SnapshotFromStore 读取指定工作区下生效的角色列表、模型覆写与禁用态快照。
func SnapshotFromStore(store *subagent.RoleStore, cwd string) RolesSnapshot {
	if store == nil {
		return RolesSnapshot{}
	}
	return RolesSnapshot{
		Roles:    store.AllRoles(cwd),
		Choices:  store.Choices(),
		Disabled: store.Disabled(),
	}
}

// AuthorizedRoots 汇总全部已登记项目路径与当前活跃工作区路径，供工作区级角色写入越界校验。
func AuthorizedRoots(projects []ProjectOption, activeCWD string) []string {
	roots := make([]string, 0, len(projects)+1)
	for _, p := range projects {
		if dir := strings.TrimSpace(p.Path); dir != "" {
			roots = append(roots, dir)
		}
	}
	if cur := strings.TrimSpace(activeCWD); cur != "" {
		roots = append(roots, cur)
	}
	return roots
}

// BuildCatalog 基于宿主提供的项目、模型与工具元信息投影子智能体设置页目录快照。
func BuildCatalog(
	activeCWD string,
	projects []ProjectOption,
	models []modelpicker.Option,
	defaultModel, defaultThinking string,
	rawTools []ToolOption,
) Catalog {
	var toolsList []ToolOption
	if len(rawTools) > 0 {
		toolsList = make([]ToolOption, len(rawTools))
		for i, t := range rawTools {
			toolsList[i] = ToolOption{
				Name:        t.Name,
				Kind:        t.Kind,
				Description: t.Description,
				ReadOnly:    !rolepolicy.IsWriteOrExecTool(t.Name, t.Kind),
			}
		}
	}
	return Catalog{
		ActiveCWD:       activeCWD,
		Projects:        projects,
		Models:          models,
		DefaultModel:    defaultModel,
		DefaultThinking: defaultThinking,
		Tools:           toolsList,
	}
}

// SaveRole 保存用户级或工作区级子智能体角色并返回最新快照；仅工作区级写入调用 authorizedRoots 获取主线程授权根。
func SaveRole(
	store *subagent.RoleStore,
	req SaveRoleRequest,
	authorizedRoots func() ([]string, error),
) (RolesSnapshot, error) {
	if store == nil {
		return RolesSnapshot{}, ErrRoleStoreUnavailable
	}
	if req.Scope == subagent.RoleWorkspace {
		roots, err := resolveRoots(authorizedRoots)
		if err != nil {
			return RolesSnapshot{}, err
		}
		if _, err := store.SaveWorkspaceRole(req.CWD, req.Draft, roots); err != nil {
			return RolesSnapshot{}, err
		}
	} else if _, err := store.SaveUserRole(req.Draft); err != nil {
		return RolesSnapshot{}, err
	}
	return SnapshotFromStore(store, req.CWD), nil
}

// DeleteRole 删除用户级或工作区级子智能体角色并返回最新快照；仅工作区级删除调用 authorizedRoots 获取主线程授权根。
func DeleteRole(
	store *subagent.RoleStore,
	req DeleteRoleRequest,
	authorizedRoots func() ([]string, error),
) (RolesSnapshot, error) {
	if store == nil {
		return RolesSnapshot{}, ErrRoleStoreUnavailable
	}
	if req.Scope == subagent.RoleWorkspace {
		roots, err := resolveRoots(authorizedRoots)
		if err != nil {
			return RolesSnapshot{}, err
		}
		if err := store.DeleteWorkspaceRole(req.CWD, req.Name, roots); err != nil {
			return RolesSnapshot{}, err
		}
	} else if err := store.DeleteUserRole(req.Name); err != nil {
		return RolesSnapshot{}, err
	}
	return SnapshotFromStore(store, req.CWD), nil
}

// SetChoice 更新指定子智能体角色的模型与思考深度覆写并返回当前工作区快照。
func SetChoice(
	store *subagent.RoleStore,
	agentName, model, thinking string,
	currentCWD func() string,
) (RolesSnapshot, error) {
	if store == nil {
		return RolesSnapshot{}, ErrRoleStoreUnavailable
	}
	if err := store.SetChoice(agentName, model, thinking); err != nil {
		return RolesSnapshot{}, err
	}
	cwd := ""
	if currentCWD != nil {
		cwd = currentCWD()
	}
	return SnapshotFromStore(store, cwd), nil
}

// SetDisabled 切换指定子智能体角色的启用/禁用态并返回当前工作区快照。
func SetDisabled(
	store *subagent.RoleStore,
	agentName string,
	disabled bool,
	currentCWD func() string,
) (RolesSnapshot, error) {
	if store == nil {
		return RolesSnapshot{}, ErrRoleStoreUnavailable
	}
	if err := store.SetDisabled(agentName, disabled); err != nil {
		return RolesSnapshot{}, err
	}
	cwd := ""
	if currentCWD != nil {
		cwd = currentCWD()
	}
	return SnapshotFromStore(store, cwd), nil
}

func resolveRoots(fn func() ([]string, error)) ([]string, error) {
	if fn == nil {
		return nil, errors.New("authorized roots provider unavailable")
	}
	return fn()
}
