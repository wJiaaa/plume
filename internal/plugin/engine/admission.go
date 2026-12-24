// admission.go 实现外部 CLI 引擎的 TargetProfile 画像构造与强只读/强隔离原生工具诚实准入闸门。
package engine

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/agent"
	"plume/internal/plugin/runtime/mcpbridge"
)

// ErrExternalEngineAdmissionDenied 表示目标外部 CLI 引擎携带不受宿主管控的原生工具，
// 且无法验证落实当前会话要求的强只读或上下文隔离约束，已被宿主诚实拒跑。
var ErrExternalEngineAdmissionDenied = errors.New("engine: external CLI admission denied for strong read-only or isolation scope")

// ExternalEngineAdmissionError 描述外部 CLI 引擎因安全边界无法落实而被拒启的结构化原因。
type ExternalEngineAdmissionError struct {
	EngineID                string
	Requirements            []string
	UncontrolledNativeTools []string
}

// Error 返回面向决策者与用户的清晰拒启说明，明确指出须切换内置模型或合规受控引擎。
func (e *ExternalEngineAdmissionError) Error() string {
	if e == nil {
		return ErrExternalEngineAdmissionDenied.Error()
	}
	return fmt.Sprintf(
		"%s: engine %q declares uncontrolled native tool groups [%s] that cannot be enforced under [%s]; switch to a built-in model or a compliant engine without uncontrolled native tools",
		ErrExternalEngineAdmissionDenied.Error(),
		e.EngineID,
		strings.Join(e.UncontrolledNativeTools, ", "),
		strings.Join(e.Requirements, ", "),
	)
}

// Unwrap 使 errors.Is(err, ErrExternalEngineAdmissionDenied) 成立。
func (e *ExternalEngineAdmissionError) Unwrap() error {
	return ErrExternalEngineAdmissionDenied
}

// BuildTargetProfile 根据外部 CLI 引擎的能力矩阵与原生工具声明构造统一的 agent.TargetProfile。
func BuildTargetProfile(
	engineID, providerID, modelID string,
	caps pluginapi.EngineCapabilities,
	nativeTools []string,
	windowTokens int,
) agent.TargetProfile {
	uncontrolled := uncontrolledNativeToolsForReadOnly(nativeTools)
	return agent.TargetProfile{
		EngineID:                      strings.TrimSpace(engineID),
		ProviderID:                    strings.TrimSpace(providerID),
		ModelID:                       strings.TrimSpace(modelID),
		IsExternalCLI:                 true,
		HasUncontrolledNativeTools:    len(uncontrolled) > 0,
		SupportsReadOnlySandbox:       caps.EffectiveApprovalGranularity() == pluginapi.EngineApprovalReadOnlyOnly,
		SupportsIncrementalRevocation: false,
		WindowTokens:                  windowTokens,
	}
}

// CheckExternalEngineAdmission 在外部 CLI 引擎发轮前执行诚实准入校验：
// 当会话要求 IsolatedContext、PolicyReadOnly 或 IsolationReadOnly 强边界，而目标外部引擎携带不受宿主
// MCP 桥管控的原生工具且无已验证的只读/隔离执行约束时，直接 fail-closed 拒跑，绝不靠提示词假装安全。
// 普通顶层 PlanReadOnly（非强隔离/非策略只读）保持放行。
func CheckExternalEngineAdmission(
	state agent.ExecutionState,
	caps pluginapi.EngineCapabilities,
	nativeTools []string,
) error {
	if !state.Scope.RequiresStrongReadOnlyOrIsolation() {
		return nil
	}

	var reqs []string
	if state.Scope.IsolatedContext {
		reqs = append(reqs, "isolated_context")
	}
	if state.Scope.PolicyReadOnly {
		reqs = append(reqs, "policy_read_only")
	}
	if state.Scope.IsolationReadOnly {
		reqs = append(reqs, "isolation_read_only")
	}

	// 强上下文隔离（IsolatedContext）：即便外部 CLI 声明 read_only_only，其原生文件系统/Shell/检索/网络工具
	// 仍可绕过宿主 resources.Router 与上下文隔离读取宿主机私有文件，故禁止携带任何不受控原生工具组。
	if state.Scope.IsolatedContext {
		uncontrolled := uncontrolledNativeToolsForIsolation(nativeTools)
		if len(uncontrolled) > 0 {
			return &ExternalEngineAdmissionError{
				EngineID:                state.Target.EngineID,
				Requirements:            reqs,
				UncontrolledNativeTools: uncontrolled,
			}
		}
		return nil
	}

	// 强只读（PolicyReadOnly / IsolationReadOnly）：仅当引擎声明可验证的 read_only_only 执行模式，
	// 或不携带不受控原生写/命令执行工具组（完全经宿主 MCP 桥只读受控执行）时允许启动。
	if caps.EffectiveApprovalGranularity() == pluginapi.EngineApprovalReadOnlyOnly {
		return nil
	}
	uncontrolled := uncontrolledNativeToolsForReadOnly(nativeTools)
	if len(uncontrolled) > 0 {
		return &ExternalEngineAdmissionError{
			EngineID:                state.Target.EngineID,
			Requirements:            reqs,
			UncontrolledNativeTools: uncontrolled,
		}
	}
	return nil
}

func uncontrolledNativeToolsForReadOnly(nativeTools []string) []string {
	excluded := mcpbridge.ExcludedGroupsSet(nativeTools)
	var out []string
	for _, g := range []string{
		mcpbridge.GroupFS,
		mcpbridge.GroupShell,
		mcpbridge.GroupSubagents,
		mcpbridge.GroupSchedule,
		mcpbridge.GroupMonitor,
	} {
		if excluded[g] {
			out = append(out, g)
		}
	}
	slices.Sort(out)
	return out
}

func uncontrolledNativeToolsForIsolation(nativeTools []string) []string {
	excluded := mcpbridge.ExcludedGroupsSet(nativeTools)
	var out []string
	for _, g := range []string{
		mcpbridge.GroupFS,
		mcpbridge.GroupShell,
		mcpbridge.GroupSearch,
		mcpbridge.GroupSubagents,
		mcpbridge.GroupSchedule,
		mcpbridge.GroupMonitor,
		mcpbridge.GroupWeb,
	} {
		if excluded[g] {
			out = append(out, g)
		}
	}
	slices.Sort(out)
	return out
}
