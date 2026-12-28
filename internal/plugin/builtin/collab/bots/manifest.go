// manifest.go 定义 plume.bots 导出契约常量、宿主装配参数与 v2.13 清单声明。
package bots

import (
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// 导出契约常量：插件标识、独立页与左栏槽位、私聊会话归属与界面 RPC/事件名。
const (
	// PluginID 为拍档内置纯契约插件保留标识。
	PluginID = "plume.bots"
	// RailPageID 为快捷列表里「拍档」独立页的槽位标识。
	RailPageID = "bots"
	// SidebarSlotID 为「拍档」独立页专属左栏的槽位标识。
	SidebarSlotID = "bots-sidebar"
	// SessionOwnerID 为拍档私聊会话的归属标识。
	SessionOwnerID = "plume.bots"
	// DefaultVersion 为未显式传入版本时的默认三段语义化版本号。
	DefaultVersion = "1.0.0"

	// RPCList 列出全部拍档（不含指令正文）。
	RPCList = "bots.list"
	// RPCGet 读取单个拍档的完整记录。
	RPCGet = "bots.get"
	// RPCCreate 新建拍档：建目录、写文件、建私聊会话并保存记录。
	RPCCreate = "bots.create"
	// RPCUpdate 按字段修改拍档并重写目录内的 .plume/config.json。
	RPCUpdate = "bots.update"
	// RPCDelete 删除拍档记录并归档其私聊会话，目录保留在磁盘上。
	RPCDelete = "bots.delete"
	// RPCReorder 按左栏拖拽后的顺序重排拍档或群组：kind 为 bots 或 groups，ids 是那一段按新顺序排好的全部 ID。
	RPCReorder = "bots.reorder"
	// EventChanged 在拍档或群组记录变化后推送给其余已挂载界面，提示重新拉取列表。
	EventChanged = "bots.changed"

	// RPCGroupList 列出全部群组。
	RPCGroupList = "bots.groups.list"
	// RPCGroupCreate 新建群组：为每个成员建好群内会话并保存记录。
	RPCGroupCreate = "bots.groups.create"
	// RPCGroupUpdate 修改群组名称、成员、群主、并发、置顶与静音。
	RPCGroupUpdate = "bots.groups.update"
	// RPCGroupDelete 删除群组与消息文件，并归档成员会话。
	RPCGroupDelete = "bots.groups.delete"
	// RPCGroupMessages 读取群消息。
	RPCGroupMessages = "bots.group.messages"
	// RPCGroupSend 在群里发一条消息并按 @ 安排回复。
	RPCGroupSend = "bots.group.send"
	// RPCGroupStop 停止整个群或某个成员的回复。
	RPCGroupStop = "bots.group.stop"
	// RPCGroupRetry 让没回复成功的成员针对同一条消息再回复一次。
	RPCGroupRetry = "bots.group.retry"
	// RPCGroupState 读取最近若干轮的回复调度，供执行流程面板使用。
	RPCGroupState = "bots.group.state"
	// RPCGroupRoute 预览一条草稿会由谁回复；谁都没 @ 时为空（发出后由群主判断），群里只剩一个成员时就是它。
	RPCGroupRoute = "bots.group.route"
	// RPCGroupProjectConfirm 回应待确认的项目（见 bots.group.state 的 pendingProject）：accept 时加进工作项目并把挂起的
	// 消息派到那里，否则照常派、不带这个项目。
	RPCGroupProjectConfirm = "bots.group.project.confirm"
	// EventGroupActivity 在群消息或回复调度变化后推送，载荷带 groupId。
	EventGroupActivity = "bots.group.activity"

	// RPCSkills 列出拍档自己的技能与待确认的技能草稿。
	RPCSkills = "bots.skills.list"
	// RPCSkillSet 启用或停用拍档自己的一个技能。
	RPCSkillSet = "bots.skills.set"
	// RPCSkillDraft 确认（写进技能目录并启用）或丢弃一份技能草稿。
	RPCSkillDraft = "bots.skills.draft"
	// RPCSkillSave 新增或修改拍档自己的一个技能：用户手写，不经过草稿。
	RPCSkillSave = "bots.skills.save"
	// RPCSkillDelete 删掉拍档自己的一个技能。
	RPCSkillDelete = "bots.skills.delete"
	// ToolProposeSkill 是拍档在会话里提出技能草稿的工具，至少有一个拍档时才向宿主登记。
	ToolProposeSkill = "propose_skill"
	// RPCMemory 读取拍档自己的记忆与开关状态。
	RPCMemory = "bots.memory.get"
	// RPCMemorySet 在配置页新增、修改或删除拍档的一条记忆。
	RPCMemorySet = "bots.memory.set"
	// ToolRemember 是拍档记下、改掉或忘掉一条记忆的工具，和 propose_skill 一起登记。
	ToolRemember = "remember"
	// learnToolName 是核心的项目记忆工具；拍档的会话不给它用，记忆只经 remember 存在插件里。
	learnToolName = "learn"

	// RoleDMID 是拍档私聊会话的声明式角色标识。
	RoleDMID = "dm"
	// RoleGroupMemberID 是拍档群聊成员会话的声明式角色标识。
	RoleGroupMemberID = "group-member"

	// ContextKeyRoleDuty 是拍档身份、描述与自定义指令的 model.context 贡献键。
	ContextKeyRoleDuty = "bots.role-duty"
	// ContextKeyMemory 是拍档私人长期记忆的 model.context 贡献键。
	ContextKeyMemory = "bots.memory"
	// ContextKeySkills 是拍档技能与使用指引的 model.context 贡献键。
	ContextKeySkills = "bots.skills"

	botsSlotOrder      = 45
	botsInterceptOrder = 30
	// botsIconName 用环绕的小球表示一群围着你转的拍档，不用机器人和星星。
	botsIconName = "orbit"
	// botsTitle 是左栏入口、页面与插件列表里展示的产品名；英文界面的入口名在清单 Locales 里声明为 Partners。
	botsTitle = "拍档"
)

// Options 描述宿主装配 plume.bots 时注入的运行参数。
type Options struct {
	// HomeRoot 是全部拍档目录的父目录（通常为 <数据目录>/bots）；为空时新建与修改拍档返回错误。
	HomeRoot string
}

func normalizeIdentity(id pluginapi.Identity) pluginapi.Identity {
	id.ID = strings.TrimSpace(id.ID)
	if id.ID == "" {
		id.ID = PluginID
	}
	id.Version = strings.TrimSpace(id.Version)
	if id.Version == "" {
		id.Version = DefaultVersion
	}
	if id.API == (pluginapi.VersionRange{}) {
		id.API = pluginapi.V2_14Range
	}
	return id
}

func buildManifest(id pluginapi.Identity) pluginapi.Manifest {
	return pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              id.ID,
		Version:         id.Version,
		DisplayName:     botsTitle,
		Description:     "创建带小动物头像的拍档，私聊或拉进群里协作；每个拍档有独立的指令、模型、权限、记忆与技能。",
		Category:        pluginapi.CategoryCollaboration,
		Icon:            botsIconName,
		API:             id.API,
		Runtime:         pluginapi.RuntimeNativeBin,
		Activation: pluginapi.ActivationSpec{
			Mode:   pluginapi.ActivationOnStartup,
			Reason: "Serve the Partners page and sidebar from plugin KV records without network calls on startup",
		},
		Capabilities: []pluginapi.CapabilityGrant{
			{
				Name:   pluginapi.CapStoreRead,
				Reason: "Read partner records from plugin KV store",
			},
			{
				Name:   pluginapi.CapStoreWrite,
				Reason: "Persist partner records into plugin KV store",
			},
			{
				Name:   pluginapi.CapSessionsSubsession,
				Reason: "Launch each partner's standalone private chat and per-group member sessions owned by plume.bots in the partner's home directory, then start, wait for and read their group replies",
			},
			{
				Name:   pluginapi.CapSessionsWrite,
				Scope:  "owned-lifecycle",
				Reason: "Stop a member's group reply, and stop and archive sessions of deleted partners and groups",
			},
			{
				Name:   pluginapi.CapUIPublish,
				Reason: "Notify mounted Partners views that partner and group records or group replies changed",
			},
			{
				Name:   pluginapi.CapModelComplete,
				Reason: "Let a group's owner decide who answers a message that mentions nobody, with one short completion on the owner's own model",
			},
			{
				Name:   pluginapi.CapToolsSync,
				Reason: "Register propose_skill and remember only while at least one partner exists, so users without partners never see them",
			},
		},
		Roles: []pluginapi.RoleDecl{
			{
				ID:            RoleDMID,
				Duty:          "You are a partner created by the user in Plume private chat. Follow your bound partner identity, custom instructions, and private memory; use propose_skill for reusable workflows and remember (never learn) for your own long-term memory.",
				PersonaPolicy: pluginapi.RolePersonaPolicyReplace,
				DenyTools:     []string{learnToolName},
				MemoryAccess:  pluginapi.RoleMemoryAccessNone,
				Interactions:  []string{"ask_user"},
			},
			{
				ID:            RoleGroupMemberID,
				Duty:          "You are a partner collaborating inside a Plume group chat. Speak directly as yourself without prefixing your own name, coordinate via @mentions, follow your bound partner identity and private memory, and never use the core learn tool.",
				PersonaPolicy: pluginapi.RolePersonaPolicyReplace,
				DenyTools:     []string{learnToolName},
				MemoryAccess:  pluginapi.RoleMemoryAccessNone,
				Interactions:  []string{"ask_user"},
			},
		},
		Interceptors: []pluginapi.InterceptorDecl{
			{
				Hook:  pluginapi.InterceptModelContext,
				Phase: pluginapi.PhaseBefore,
				Order: botsInterceptOrder,
			},
		},
		UISlots: []pluginapi.UISlotDecl{
			{
				Kind:                     pluginapi.UISlotPage,
				ID:                       RailPageID,
				Title:                    botsTitle,
				Icon:                     botsIconName,
				HandlesOwnedSessionLinks: true,
				Locales: map[string]pluginapi.UISlotText{
					pluginapi.LocaleEn: {Title: "Partners"},
				},
				Order: botsSlotOrder,
				// 用户没自定义过快捷列表时，入口默认出现在「新对话」下方，和插件市场并列；用户挪走或停用插件后照常消失。
				DefaultNavSlot: pluginapi.NavSlotShortcutList,
			},
			{
				Kind:   pluginapi.UISlotPageSidebar,
				ID:     SidebarSlotID,
				PageID: RailPageID,
				Title:  botsTitle,
				Icon:   botsIconName,
			},
		},
	}
}
