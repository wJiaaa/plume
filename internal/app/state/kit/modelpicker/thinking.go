// thinking.go 提供模型思考能力与可用档位的纯值解析、外部引擎过滤及 EffortOption 转换辅助。
package modelpicker

import (
	"cmp"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

// ThinkingOption 描述单个模型支持的推理思考强度档位快照（零 *state.App 与 pluginapi 依赖）。
type ThinkingOption struct {
	ID        string
	Label     string
	Detail    string
	IsDefault bool
	IsOff     bool
}

// ModelThinkingInfo 描述已解析模型（或继承默认模型）的思考能力、默认强度、展示名称与候选档位列表。
type ModelThinkingInfo struct {
	ModelFound       bool
	SupportsThinking bool
	DefaultEffort    string
	DefaultModelID   string
	DefaultModelName string
	Options          []ThinkingOption
}

// ThinkingResolveRequest 封装统一思考档位解析输入，覆盖显式指定与多级继承回退链。
type ThinkingResolveRequest struct {
	Models           []kit.ModelPickerOption // 候选模型目录快照
	ModelID          string                  // 显式指定模型 ID；非空时严格匹配且不静默回退
	FallbackModelIDs []string                // ModelID 为空时的继承回退链（如会话自身 → 项目覆写 → 全局默认 → 活动模型）
	FallbackEfforts  []string                // 默认思考强度优先级链（如项目覆写 → 全局默认）
	Locale           string                  // 目标界面语言标识（用于生成本地化 Label/Detail；空串使用默认语言）
}

// NormalizeThinkingEffort 规范化思考强度字符串；空串与 "default" 统一归为空串。
func NormalizeThinkingEffort(raw string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" || v == "default" {
		return ""
	}
	return v
}

// FindOption 按规范 ID 优先、原始 ModelID 其次的顺序查找候选模型。
func FindOption(models []kit.ModelPickerOption, id string) (kit.ModelPickerOption, bool) {
	target := strings.TrimSpace(id)
	if target == "" {
		return kit.ModelPickerOption{}, false
	}
	for _, m := range models {
		if strings.TrimSpace(m.ID) == target {
			return m, true
		}
	}
	for _, m := range models {
		if strings.TrimSpace(m.ModelID) == target {
			return m, true
		}
	}
	return kit.ModelPickerOption{}, false
}

// FilterOptions 剔除空 ID 项，并在 noEngines 为 true 时排除外部执行引擎模型。
func FilterOptions(models []kit.ModelPickerOption, noEngines bool) []kit.ModelPickerOption {
	if len(models) == 0 {
		return nil
	}
	out := make([]kit.ModelPickerOption, 0, len(models))
	for _, m := range models {
		if strings.TrimSpace(m.ID) == "" {
			continue
		}
		if noEngines && m.IsExternalEngine {
			continue
		}
		out = append(out, m)
	}
	return out
}

// ResolveModelThinking 统一解析目标模型或继承链模型的思考能力、默认强度与本地化候选档位列表。
// 当 req.ModelID 非空但不在目录中时，拒绝静默回退到其他模型并返回 ModelFound=false。
func ResolveModelThinking(req ThinkingResolveRequest) ModelThinkingInfo {
	defEff := firstNormalizedEffort(req.FallbackEfforts)
	target, found := resolveTargetOption(req.Models, req.ModelID, req.FallbackModelIDs)
	if !found {
		return ModelThinkingInfo{
			ModelFound:       false,
			SupportsThinking: true,
			DefaultEffort:    defEff,
		}
	}
	info := ModelThinkingInfo{
		ModelFound:       true,
		SupportsThinking: target.SupportsThinking,
		DefaultEffort:    defEff,
		DefaultModelID:   strings.TrimSpace(target.ID),
		DefaultModelName: cmp.Or(strings.TrimSpace(target.Name), strings.TrimSpace(target.ModelID), strings.TrimSpace(target.ID)),
	}
	if !target.SupportsThinking {
		return info
	}
	msg := locales.In(req.Locale)
	kitOpts := kit.ThinkingOptionsForModel(true, target.ThinkingOptions)
	info.Options = make([]ThinkingOption, 0, len(kitOpts))
	for _, opt := range kitOpts {
		isDef := slices.ContainsFunc(target.ThinkingOptions, func(x llm.ThinkingOption) bool {
			return x.ID == opt.Value && x.IsDefault
		})
		info.Options = append(info.Options, ThinkingOption{
			ID:        string(opt.Value),
			Label:     opt.Label(msg),
			Detail:    opt.Detail(msg),
			IsDefault: isDef,
			IsOff:     opt.Value == llm.ThinkingOff,
		})
	}
	return info
}

// EffectiveThinkingSelection 推导当前应高亮的思考强度档位 ID：优先显式覆盖，其次默认强度，最后模型默认或首项。
func EffectiveThinkingSelection(current string, info ModelThinkingInfo) string {
	if !info.SupportsThinking {
		return string(llm.ThinkingOff)
	}
	if cur := NormalizeThinkingEffort(current); cur != "" {
		return cur
	}
	if def := NormalizeThinkingEffort(info.DefaultEffort); def != "" {
		return def
	}
	for _, opt := range info.Options {
		if opt.IsDefault {
			return strings.TrimSpace(opt.ID)
		}
	}
	if len(info.Options) > 0 {
		return strings.TrimSpace(info.Options[0].ID)
	}
	return ""
}

// ClampThinkingEffort 校验当前显式思考强度覆盖是否仍被目标模型支持；不兼容时清空覆盖并报告 changed=true。
func ClampThinkingEffort(current string, info ModelThinkingInfo) (string, bool) {
	cur := NormalizeThinkingEffort(current)
	if cur == "" {
		return "", false
	}
	if !info.SupportsThinking {
		return "", true
	}
	if len(info.Options) == 0 {
		return cur, false
	}
	for _, opt := range info.Options {
		if strings.EqualFold(strings.TrimSpace(opt.ID), cur) {
			return cur, false
		}
	}
	return "", true
}

// ToEffortOptions 将纯值 ThinkingOption 切片转换为弹层与触发器使用的 EffortOption 切片。
func ToEffortOptions(src []ThinkingOption) []EffortOption {
	if len(src) == 0 {
		return nil
	}
	out := make([]EffortOption, len(src))
	for i, item := range src {
		id := strings.TrimSpace(item.ID)
		lbl := strings.TrimSpace(item.Label)
		out[i] = EffortOption{
			ID:    id,
			Label: effortOptionLabelFn(id, lbl),
			IsOff: item.IsOff || strings.EqualFold(id, string(llm.ThinkingOff)),
		}
	}
	return out
}

func effortOptionLabelFn(id, explicitLabel string) func() string {
	if explicitLabel != "" {
		return func() string { return explicitLabel }
	}
	eff := llm.ThinkingEffort(strings.ToLower(id))
	if isStandardEffortID(eff) {
		return func() string {
			return kit.ThinkingEffortOption(eff).Label(locales.In(ui.Current().Locale()))
		}
	}
	return func() string { return id }
}

func isStandardEffortID(eff llm.ThinkingEffort) bool {
	return slices.Contains(llm.StandardThinkingLevels, eff)
}

func firstNormalizedEffort(efforts []string) string {
	for _, raw := range efforts {
		if norm := NormalizeThinkingEffort(raw); norm != "" {
			return norm
		}
	}
	return ""
}

func resolveTargetOption(models []kit.ModelPickerOption, explicitID string, fallbacks []string) (kit.ModelPickerOption, bool) {
	if id := strings.TrimSpace(explicitID); id != "" {
		return FindOption(models, id)
	}
	for _, cand := range fallbacks {
		if m, ok := FindOption(models, cand); ok {
			return m, true
		}
	}
	return kit.ModelPickerOption{}, false
}
