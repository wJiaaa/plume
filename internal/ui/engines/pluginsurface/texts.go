// texts.go 暴露面向主壳与上层的 pluginsurface 动态多语文案键、解析器类型及 State.SetTextResolver 注入入口。
package pluginsurface

import "plume/internal/ui/engines/pluginsurface/widgets"

// TextKey 标识 pluginsurface 渲染器与复合控件使用的内置通用界面文案槽位。
type TextKey = widgets.TextKey

// TextResolver 按当前界面语言动态返回目标文案键的本地化文本（须配合响应式闭包实现零重建切语）。
type TextResolver = widgets.TextResolver

// 以下常量透出 pluginsurface 与 widgets 的全部内置界面文案键，供主壳按 locales 目录一次性映射。
const (
	TextValidationSummary       = widgets.TextValidationSummary
	TextValidationRequired      = widgets.TextValidationRequired
	TextValidationRange         = widgets.TextValidationRange
	TextValidationInvalidOption = widgets.TextValidationInvalidOption
	TextPluginOwnerPrefix       = widgets.TextPluginOwnerPrefix
	TextClose                   = widgets.TextClose
	TextCancel                  = widgets.TextCancel
	TextConfirm                 = widgets.TextConfirm
	TextInProgress              = widgets.TextInProgress
	TextCopyCommand             = widgets.TextCopyCommand
	TextCopyCommandTooltip      = widgets.TextCopyCommandTooltip
	TextFilterModelsLabel       = widgets.TextFilterModelsLabel
	TextFilterModelsPlaceholder = widgets.TextFilterModelsPlaceholder
	TextClearFilter             = widgets.TextClearFilter
	TextNoMatchingModels        = widgets.TextNoMatchingModels
	TextUnsavedChanges          = widgets.TextUnsavedChanges
	TextRevert                  = widgets.TextRevert
	TextShortcutRecordPrompt    = widgets.TextShortcutRecordPrompt
	TextShortcutPressHint       = widgets.TextShortcutPressHint
	TextShortcutClear           = widgets.TextShortcutClear
	TextEmptyData               = widgets.TextEmptyData
	TextSort                    = widgets.TextSort
	TextEmptyDiff               = widgets.TextEmptyDiff
	TextDiffFileCount           = widgets.TextDiffFileCount
	TextDiffExpandAll           = widgets.TextDiffExpandAll
	TextDiffCollapseAll         = widgets.TextDiffCollapseAll
	TextDiffUnified             = widgets.TextDiffUnified
	TextDiffSplit               = widgets.TextDiffSplit
	TextDiffWrap                = widgets.TextDiffWrap
	TextDiffAnnotate            = widgets.TextDiffAnnotate
	TextDiffCopyPath            = widgets.TextDiffCopyPath
	TextDiffCopied              = widgets.TextDiffCopied
	TextDiffCommentPlaceholder  = widgets.TextDiffCommentPlaceholder
	TextDiffCommentSave         = widgets.TextDiffCommentSave
	TextSend                    = widgets.TextSend
	TextStop                    = widgets.TextStop
	TextShowPassword            = widgets.TextShowPassword
	TextHidePassword            = widgets.TextHidePassword
)

// DefaultText 返回未注入宿主多语解析器时的中性英文兜底文本。
func DefaultText(key TextKey, arg string) string {
	return widgets.DefaultText(key, arg)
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
	return widgets.DefaultText(key, arg)
}
