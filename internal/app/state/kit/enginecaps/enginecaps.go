// enginecaps.go 提供基于 ComposerModel 显式引擎能力矩阵与模型模式的无状态策略纯函数集合。
package enginecaps

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/state/kit/pane"
)

// allNativeToolGroups 按协议契约固定顺序列出全部 8 组原生工具分类。
var allNativeToolGroups = [...]string{
	"fs",
	"shell",
	"search",
	"monitor",
	"subagents",
	"web",
	"interaction",
	"schedule",
}

// AllNativeToolGroups 返回协议定义的 8 组标准原生工具分类副本。
func AllNativeToolGroups() []string {
	out := make([]string, len(allNativeToolGroups))
	copy(out, allNativeToolGroups[:])
	return out
}

// DefaultHarnessCapabilities 返回内置 plume.default-harness 的标准完整能力矩阵单一事实源。
func DefaultHarnessCapabilities() pluginapi.EngineCapabilities {
	return pluginapi.DefaultHarnessCapabilities()
}

// IsExternalEngine 报告模型条目是否由外部智能体引擎插件托管（显式携带 AgentID 或 PluginID）。
func IsExternalEngine(m pane.ComposerModel) bool {
	return strings.TrimSpace(m.AgentID) != "" || strings.TrimSpace(m.PluginID) != ""
}

// EffectiveModelMode 返回模型条目生效的模型目录来源模式：
// 显式声明优先；缺省时外部引擎补齐为 own_models，宿主模型补齐为 host_models。
func EffectiveModelMode(m pane.ComposerModel) pluginapi.EngineModelMode {
	if mode := pluginapi.EngineModelMode(strings.TrimSpace(string(m.EngineModelMode))); mode != "" {
		return mode
	}
	if IsExternalEngine(m) {
		return pluginapi.EngineModelModeOwnModels
	}
	return pluginapi.EngineModelModeHostModels
}

// UsesOwnModels 报告模型条目是否使用外部引擎自带模型目录。
func UsesOwnModels(m pane.ComposerModel) bool {
	return EffectiveModelMode(m) == pluginapi.EngineModelModeOwnModels
}

// UsesHostModels 报告模型条目是否复用宿主模型目录。
func UsesHostModels(m pane.ComposerModel) bool {
	return EffectiveModelMode(m) == pluginapi.EngineModelModeHostModels
}

// CanDirectAPI 报告宿主是否可直接针对该模型发起 LLM API 调用（如直连标题生成、单次文本与空闲压缩）。
// 仅当模型采用 host_models 模式，且并非无宿主 API 端点的外部引擎时返回 true。
func CanDirectAPI(m pane.ComposerModel) bool {
	if !UsesHostModels(m) {
		return false
	}
	if !IsExternalEngine(m) {
		return true
	}
	return strings.TrimSpace(string(m.Api)) != "" || strings.TrimSpace(m.BaseURL) != ""
}

// SupportsCompact 报告模型是否支持 /compact 上下文压缩。
func SupportsCompact(m pane.ComposerModel) bool {
	return !IsExternalEngine(m) || m.EngineCaps.Compact
}

// SupportsAutoTitle 报告模型是否支持自动生成会话标题。
func SupportsAutoTitle(m pane.ComposerModel) bool {
	return !IsExternalEngine(m) || m.EngineCaps.AutoTitle
}

// SupportsOneshotText 报告模型是否支持隔离单轮文本生成（oneshot）。
func SupportsOneshotText(m pane.ComposerModel) bool {
	return !IsExternalEngine(m) || m.EngineCaps.OneshotText
}

// SupportsRevert 报告模型是否支持会话撤回同步。
func SupportsRevert(m pane.ComposerModel) bool {
	return !IsExternalEngine(m) || m.EngineCaps.Revert
}

// SupportsFork 报告模型是否支持从既有会话分叉。
func SupportsFork(m pane.ComposerModel) bool {
	return !IsExternalEngine(m) || m.EngineCaps.Fork
}

// SupportsSteer 报告模型是否支持运行中实时引导/插话（steer）。
func SupportsSteer(m pane.ComposerModel) bool {
	return !IsExternalEngine(m) || m.EngineCaps.Steer
}

// SupportsCWDCommands 报告模型是否支持按工作区 CWD 动态发现斜杠命令。
func SupportsCWDCommands(m pane.ComposerModel) bool {
	return !IsExternalEngine(m) || m.EngineCaps.CWDCommands
}

// SupportsMCPBridge 报告外部引擎是否支持挂载宿主 HTTP MCP 工具桥。
func SupportsMCPBridge(m pane.ComposerModel) bool {
	return IsExternalEngine(m) && m.EngineCaps.MCPBridge
}

// SupportsNativeSubagents 报告模型是否原生支持子代理编排。
func SupportsNativeSubagents(m pane.ComposerModel) bool {
	return !IsExternalEngine(m) || m.EngineCaps.NativeSubagents
}

// SupportsContextEstimate 报告模型是否支持上下文 Token 占用估算。
func SupportsContextEstimate(m pane.ComposerModel) bool {
	return !IsExternalEngine(m) || m.EngineCaps.ContextEstimate
}

// SupportsIdleCompaction 报告模型是否支持回合结束后的空闲 L1 自动压缩。
func SupportsIdleCompaction(m pane.ComposerModel) bool {
	return !IsExternalEngine(m) || m.EngineCaps.IdleCompaction
}

// SupportsSessionLock 报告模型是否需要在会话产生消息后施加单引擎会话锁定。
func SupportsSessionLock(m pane.ComposerModel) bool {
	return IsExternalEngine(m) && m.EngineCaps.SessionLock
}

// ApprovalGranularity 返回生效的审批粒度枚举，缺省为 "step"。
func ApprovalGranularity(m pane.ComposerModel) string {
	if !IsExternalEngine(m) {
		return pluginapi.EngineApprovalStep
	}
	if g := strings.TrimSpace(m.EngineCaps.ApprovalGranularity); g != "" {
		return g
	}
	return pluginapi.EngineApprovalStep
}

// IsTurnOnlyApproval 报告模型是否仅支持回合级审批粒度（turn_only）。
func IsTurnOnlyApproval(m pane.ComposerModel) bool {
	return ApprovalGranularity(m) == pluginapi.EngineApprovalTurnOnly
}

// IsReadOnlyApproval 报告模型是否仅支持只读审批模式（readonly_only）。
func IsReadOnlyApproval(m pane.ComposerModel) bool {
	return ApprovalGranularity(m) == pluginapi.EngineApprovalReadOnlyOnly
}

// HasNativeTool 报告模型是否原生提供指定的工具组（大小写不敏感，仅接受协议白名单内的 8 组名称）。
// 宿主内置模型原生具备全部 8 组工具；外部引擎严格按 NativeTools 声明判定。
func HasNativeTool(m pane.ComposerModel, group string) bool {
	target := strings.ToLower(strings.TrimSpace(group))
	if target == "" || !pluginapi.ValidEngineNativeToolGroup(target) {
		return false
	}
	if !IsExternalEngine(m) {
		return true
	}
	for _, declared := range m.NativeTools {
		if strings.ToLower(strings.TrimSpace(declared)) == target {
			return true
		}
	}
	return false
}

// MissingNativeTools 按协议固定顺序返回外部引擎未声明的原生工具组列表；
// 宿主内置模型或声明齐备的外部引擎返回 nil。
func MissingNativeTools(m pane.ComposerModel) []string {
	if !IsExternalEngine(m) {
		return nil
	}
	var missing []string
	for _, group := range allNativeToolGroups {
		if !HasNativeTool(m, group) {
			missing = append(missing, group)
		}
	}
	return missing
}

// HarnessID 返回外部模型的持久化引擎标识，原生模型使用空串。
func HarnessID(m pane.ComposerModel) string {
	if !IsExternalEngine(m) {
		return ""
	}
	return cmp.Or(strings.TrimSpace(m.AgentID), strings.TrimSpace(m.PluginID), strings.TrimSpace(m.ProviderID))
}

// ResolveBoundModel 校验解析出的候选本身，防止同一引擎的其他模型仍在目录时误用全局默认。
func ResolveBoundModel(models []pane.ComposerModel, index int, harnessID, modelID, owner string) (pane.ComposerModel, error) {
	var selected pane.ComposerModel
	if index >= 0 && index < len(models) {
		selected = models[index]
	}
	harnessID = strings.TrimSpace(harnessID)
	if harnessID == "plume.default-harness" {
		harnessID = ""
	}
	modelID = strings.TrimSpace(modelID)
	sideChat := strings.TrimSpace(owner) == "plume.side-chat" && modelID != ""
	if harnessID == "" && !sideChat {
		return selected, nil
	}
	if (harnessID == "" || HarnessID(selected) == harnessID) && (!sideChat || selected.Id == modelID) {
		return selected, nil
	}
	for _, m := range models {
		if (harnessID == "" || HarnessID(m) == harnessID) && modelID != "" && (m.Id == modelID || m.ModelID == modelID) {
			return m, nil
		}
	}
	if harnessID != "" {
		return pane.ComposerModel{}, fmt.Errorf("bound external engine %q is unavailable; refusing silent fallback", harnessID)
	}
	return pane.ComposerModel{}, fmt.Errorf("sidechat bound model/engine %q is unavailable; refusing silent fallback", modelID)
}
