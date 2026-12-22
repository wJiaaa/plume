// texts.go 定义声明式原生插件 UI 引擎共享的文案键 TextKey、动态解析回调 TextResolver 与无宿主注入时的默认英文兜底。
// 本包属 L2 UI 原子引擎层，零 internal/infra/locales 依赖；生产壳层注入绑定当前语言的响应式解析器以实现零重建切语。
package widgets

// TextKey 标识 pluginsurface 及其复合控件内由宿主按当前语言动态提供的界面文案槽位。
type TextKey uint8

// 以下枚举覆盖 pluginsurface 与 widgets 全部内置通用界面文案，避免 L2 引擎硬编码单一语种。
const (
	TextValidationSummary TextKey = iota + 1
	TextValidationRequired
	TextValidationRange
	TextValidationInvalidOption
	TextPluginOwnerPrefix
	TextClose
	TextCancel
	TextConfirm
	TextInProgress
	TextCopyCommand
	TextCopyCommandTooltip
	TextFilterModelsLabel
	TextFilterModelsPlaceholder
	TextClearFilter
	TextNoMatchingModels
	TextUnsavedChanges
	TextRevert
	TextShortcutRecordPrompt
	TextShortcutPressHint
	TextShortcutClear
	TextEmptyData
	TextSort
	TextEmptyDiff
	TextDiffFileCount
	TextDiffExpandAll
	TextDiffCollapseAll
	TextDiffUnified
	TextDiffSplit
	TextDiffWrap
	TextDiffAnnotate
	TextDiffCopyPath
	TextDiffCopied
	TextDiffCommentPlaceholder
	TextDiffCommentSave
	TextSend
	TextStop
	TextShowPassword
	TextHidePassword
)

// TextResolver 按当前界面语言返回目标文案键对应的本地化文本；须在响应式闭包或 Memo 内求值以自动响应切语。
type TextResolver func(key TextKey, arg string) string

// DefaultText 返回未注入宿主多语解析器时的中性英文兜底文本（供无头测试与独立预览安全降级）。
func DefaultText(key TextKey, arg string) string {
	switch key {
	case TextValidationSummary:
		return "Please check required fields and valid options"
	case TextValidationRequired:
		return "This field is required"
	case TextValidationRange:
		return "Value is out of allowed range"
	case TextValidationInvalidOption:
		return "Please select a valid option"
	case TextPluginOwnerPrefix:
		return "Plugin · " + arg
	case TextClose:
		return "Close"
	case TextCancel:
		return "Cancel"
	case TextConfirm:
		return "Confirm"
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
	case TextShortcutRecordPrompt:
		return "Click to record shortcut"
	case TextShortcutPressHint:
		return "Press shortcut…"
	case TextShortcutClear:
		return "Clear shortcut"
	case TextEmptyData:
		return "No data"
	case TextSort:
		return "Sort"
	case TextEmptyDiff:
		return "No diff"
	case TextDiffFileCount:
		return arg + " files"
	case TextDiffExpandAll:
		return "Expand all"
	case TextDiffCollapseAll:
		return "Collapse all"
	case TextDiffUnified:
		return "Unified"
	case TextDiffSplit:
		return "Split"
	case TextDiffWrap:
		return "Word wrap"
	case TextDiffAnnotate:
		return "Annotate"
	case TextDiffCopyPath:
		return "Copy path"
	case TextDiffCopied:
		return "Copied"
	case TextDiffCommentPlaceholder:
		return "Enter line comment…"
	case TextDiffCommentSave:
		return "Submit comment"
	case TextSend:
		return "Send"
	case TextStop:
		return "Stop"
	case TextShowPassword:
		return "Show password"
	case TextHidePassword:
		return "Hide password"
	default:
		return arg
	}
}
