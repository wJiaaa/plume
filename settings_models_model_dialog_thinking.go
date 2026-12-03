// settings_models_model_dialog_thinking.go 绘制模型编辑器中的标准思考档位开关，并保留自定义档位。
package main

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/ui/theme"
)

func buildModelThinkingLevels(c *ui.Context, d *modelEditorModalState, p palette, m locales.Messages) {
	current := llm.ModelThinkingOptions(true, llm.EncodeThinkingOptions(d.thinkingOptions))
	selected := make(map[llm.ThinkingEffort]bool, len(current))
	for _, option := range current {
		selected[option.ID] = true
	}
	ui.Column(c.Key("medit-thinking-levels")).FillWidth().Gap(theme.Space6).Padding(theme.Space4, theme.Space12).Children(func() {
		ui.Text(c, m.ModelEditorThinkingLevels()).FontSize(theme.FontLabel).TextColor(p.ink)
		ui.Row(c).FillWidth().Gap(theme.Space4).Children(func() {
			for _, level := range llm.StandardThinkingLevels {
				checked := selected[level]
				label := thinkingEffortOption(level).label(m)
				btn := ui.ButtonBase(c.Key("medit-thinking-level-"+string(level))).Padding(theme.Space4, theme.Space8).Radius(p.rBtn).Cursor(ui.CursorPointer).Label(label)
				bg := p.input
				if checked {
					bg = p.elevated
				}
				p.hover(btn.Background(bg).Border(1, p.line)).Children(func() {
					ui.Text(c, label).FontSize(theme.FontLabel).TextColor(p.ink).SingleLine()
				})
				btn.OnClick(func() {
					selected[level] = !selected[level]
					levels := make([]llm.ThinkingEffort, 0, len(selected))
					for _, candidate := range llm.StandardThinkingLevels {
						if selected[candidate] {
							levels = append(levels, candidate)
						}
					}
					d.thinkingOptions = llm.ThinkingOptionsWithLevels(current, levels)
				})
			}
		})
		ui.Text(c, m.ModelEditorThinkingLevelsDetail()).FontSize(theme.FontCaption).LineHeight(1.4).TextColor(p.inkFaint)
	})
}
