// texts.go 定义 pluginsurface 动态多语文案键、解析器类型、中性英文兜底及 State.SetTextResolver 注入入口。
package pluginsurface

// TextKey 标识 pluginsurface 渲染器使用的内置通用界面文案槽位。
type TextKey uint8

// 以下枚举覆盖 pluginsurface 全部内置通用界面文案，避免 L2 引擎硬编码单一语种。
const (
	TextValidationSummary TextKey = iota + 1
	TextValidationRequired
	TextValidationInvalidOption
	TextPluginOwnerPrefix
	TextInProgress
	TextCopyCommand
	TextCopyCommandTooltip
	TextFilterModelsLabel
	TextFilterModelsPlaceholder
	TextClearFilter
	TextNoMatchingModels
	TextUnsavedChanges
	TextRevert
	TextShowPassword
	TextHidePassword
)

// TextResolver 按当前界面语言动态返回目标文案键的本地化文本（须配合响应式闭包实现零重建切语）。
type TextResolver func(key TextKey, arg string) string

// DefaultText 返回未注入宿主多语解析器时的中性英文兜底文本。
func DefaultText(key TextKey, arg string) string {
	switch key {
	case TextValidationSummary:
		return "Please check required fields and valid options"
	case TextValidationRequired:
		return "This field is required"
	case TextValidationInvalidOption:
		return "Please select a valid option"
	case TextPluginOwnerPrefix:
		return "Plugin · " + arg
	case TextInProgress:
		return "In progress"
	case TextCopyCommand:
		return "Copy command"
	case TextCopyCommandTooltip:
		return "Copy " + arg
	case TextFilterModelsLabel:
		return "Filter models"
	case TextFilterModelsPlaceholder:
		return "Filter model name or ID…"
	case TextClearFilter:
		return "Clear filter"
	case TextNoMatchingModels:
		return "No matching models found"
	case TextUnsavedChanges:
		return "Unsaved changes"
	case TextRevert:
		return "Revert"
	case TextShowPassword:
		return "Show password"
	case TextHidePassword:
		return "Hide password"
	default:
		return arg
	}
}

// SetTextResolver 注入由主壳绑定当前界面语言的动态多语解析器；传 nil 恢复默认英文兜底。
func (st *State) SetTextResolver(fn TextResolver) {
	if st == nil {
		return
	}
	st.textResolver = fn
}

func (st *State) text(key TextKey, arg string) string {
	if st != nil && st.textResolver != nil {
		if resolved := st.textResolver(key, arg); resolved != "" {
			return resolved
		}
	}
	return DefaultText(key, arg)
}
