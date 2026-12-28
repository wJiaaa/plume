// types.go 定义原生侧边聊天任务交办卡的匹配契约、CardSpec（匿名嵌入 ToolCardReq）与窄 Host 接口。
package sidechatcards

import (
	"cmp"
	"encoding/json"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/extensions/collabdata"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit/modelpicker"
)

const (
	// PluginID 是侧边聊天原生协作模块的稳定标识。
	PluginID = "plume.side-chat"
	// ToolDispatchTask 是侧边聊天派单确认卡对应的工具名。
	ToolDispatchTask = "dispatch_task"
)

// CardSpec 描述渲染单条侧聊派单卡的纯值输入，直接匿名嵌入 stateplugins.ToolCardReq 消除字段重复定义。
type CardSpec struct {
	stateplugins.ToolCardReq
	// KeyPrefix 可选：覆写默认组件键前缀，便于同屏或测试隔离。
	KeyPrefix string
}

// Host 汇集派单卡与宿主协作模块交互所需的窄回调契约（零 pluginapi、零私有 UI RPC）。
type Host struct {
	// WatchLocal 订阅侧聊模块状态更新，返回幂等取消函数。
	WatchLocal func(c *ui.Context, fn func()) func()
	// GetDispatch 按 taskID 或 callID 读取最新权威派单纯值快照。
	GetDispatch func(taskID, callID string) (collabdata.SideChatDispatchItem, bool)
	// ListPeers 按父会话与侧聊子会话枚举可选的已有顶层派生目标会话。
	ListPeers func(parentID, childID string) []collabdata.SideChatPeerOption
	// Models 返回「开新会话」去向行可用的模型选项列表。
	Models func() []modelpicker.Option
	// FallbackModelIDs 可选：返回用于推导「跟随主会话」默认推理强度的回退模型 ID 链。
	FallbackModelIDs func(sessionID string) []string
	// DefaultModelName 可选：返回「跟随主会话」菜单项右侧显示的实际继承模型名。
	DefaultModelName func(sessionID string) string
	// DispatchAction 异步或同步执行派单去向动作并经 done 回调返回结果或错误。
	DispatchAction func(req collabdata.SideChatDispatchActionRequest, done func(collabdata.SideChatDispatchActionResult, error))
	// OpenSession 在用户点击已落定「开新会话 / 已有会话」结果行时跳转至目标会话。
	OpenSession func(sessionID string)
	// OnOverlayChange 在卡内模型选择器弹层开合时通知宿主避免滚轮或悬停串扰。
	OnOverlayChange func(open bool)
}

// MatchToolCard 报告 ToolCardReq 是否命中侧边聊天派单确认卡（dispatch_task）。
func MatchToolCard(req stateplugins.ToolCardReq) bool {
	name := strings.TrimSpace(req.ToolName)
	if pid, local, ok := strings.Cut(name, "/"); ok && local != "" && strings.EqualFold(pid, PluginID) {
		name = local
	}
	return name == ToolDispatchTask
}

type decodedDetails struct {
	collabdata.SideChatDispatchItem
	Mode     string                          `json:"mode,omitempty"`
	Peers    []collabdata.SideChatPeerOption `json:"peers,omitempty"`
	ParentID string                          `json:"parentId,omitempty"`
	ChildID  string                          `json:"childId,omitempty"`
}

func decodeCardState(spec CardSpec) (collabdata.SideChatDispatchItem, []collabdata.SideChatPeerOption) {
	var raw decodedDetails
	if len(spec.Details) > 0 {
		_ = json.Unmarshal(spec.Details, &raw)
	}
	item := raw.SideChatDispatchItem
	item.ParentSessionID = cmp.Or(strings.TrimSpace(item.ParentSessionID), strings.TrimSpace(raw.ParentID))
	item.ChildSessionID = cmp.Or(strings.TrimSpace(item.ChildSessionID), strings.TrimSpace(raw.ChildID), strings.TrimSpace(spec.SessionID))
	item.CallID = cmp.Or(strings.TrimSpace(item.CallID), strings.TrimSpace(spec.CallID))
	item.TaskID = strings.TrimSpace(item.TaskID)
	item.Title = strings.TrimSpace(item.Title)
	item.Instruction = strings.TrimSpace(item.Instruction)
	item.Destination = strings.ToLower(strings.TrimSpace(item.Destination))
	item.TargetSessionID = strings.TrimSpace(item.TargetSessionID)
	item.TargetTitle = strings.TrimSpace(item.TargetTitle)
	item.ErrorText = strings.TrimSpace(item.ErrorText)
	if item.Status != "" {
		item.Status = collabdata.NormalizeDispatchStatus(string(item.Status))
	}

	var inArgs struct {
		Title       string `json:"title"`
		Instruction string `json:"instruction"`
		Direct      bool   `json:"direct"`
	}
	if len(spec.Input) > 0 && json.Unmarshal(spec.Input, &inArgs) == nil {
		item.Title = cmp.Or(item.Title, strings.TrimSpace(inArgs.Title))
		item.Instruction = cmp.Or(item.Instruction, strings.TrimSpace(inArgs.Instruction))
	}
	if (strings.EqualFold(strings.TrimSpace(raw.Mode), "direct") || inArgs.Direct) && item.Destination == "" {
		item.Destination = "main"
		item.TargetSessionID = cmp.Or(item.TargetSessionID, item.ParentSessionID)
	}
	if item.Title == "" {
		item.Title = collabdata.ExtractStreamedField(spec.Input, spec.Partial, "title")
	}
	if item.Instruction == "" {
		item.Instruction = collabdata.ExtractStreamedField(spec.Input, spec.Partial, "instruction")
	}
	if item.Title == "" {
		item.Title = strings.TrimSpace(spec.Summary)
	}
	return item, collabdata.EligiblePeers(item.ChildSessionID, raw.Peers)
}
