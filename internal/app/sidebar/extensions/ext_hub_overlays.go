// ext_hub_overlays.go 渲染「扩展 / 插件市场」中心页的配套浮层弹窗：
// 技能移至废纸篓二次确认、技能 SKILL.md 编辑弹窗（FocusBind 真失焦）、删除连接器二次确认以及 MCP 服务器编辑弹窗入口。
package extensions

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/store"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

// BuildHubOverlays 渲染扩展中心页的全部模态弹窗与二次确认框（零 PressedOutside 冲突）。
func BuildHubOverlays(c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost) {
	if st == nil {
		return
	}
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()
	reduced := host.Reduced || p.Reduced

	buildSkillTrashConfirm(c, p, st, host, lbl, ic)
	buildSkillEditorDialog(c, p, st, host, lbl, ic)
	buildDeleteServerConfirm(c, p, st, host, lbl, ic)
	buildServerEditorDialog(c, p, st, host, lbl, ic, reduced)
}

func buildSkillTrashConfirm(c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost, lbl Labels, ic Icons) {
	target := st.TrashTarget
	if target == nil {
		return
	}
	overlay.ConfirmDialog(c, p, overlay.ConfirmDialogSpec{
		BackdropKey:  "ext-skill-trash-backdrop",
		DialogKey:    "ext-skill-trash-dialog",
		Label:        lbl.SkillTrashTitle,
		Width:        420,
		Icon:         ic.Trash,
		IconColor:    p.Danger,
		Title:        fmt.Sprintf("将技能「%s」移至废纸篓？", target.Name),
		Detail:       lbl.SkillTrashDetail + "\n路径：" + target.Path,
		CancelKey:    "ext-skill-trash-cancel",
		CancelLabel:  lbl.Cancel,
		ConfirmKey:   "ext-skill-trash-confirm",
		ConfirmLabel: lbl.SkillTrashConfirm,
		ConfirmTone:  overlay.DialogToneDanger,
		OnCancel:     st.CloseTrashConfirm,
		OnConfirm: func() {
			path := target.Path
			name := target.Name
			st.CloseTrashConfirm()
			if host.OnTrashSkill == nil {
				return
			}
			if err := host.OnTrashSkill(path); err != nil {
				st.ActionError = err.Error()
				return
			}
			st.ActionError = ""
			st.ActionNotice = fmt.Sprintf("已将技能「%s」移至废纸篓。", name)
		},
	})
}

func buildSkillEditorDialog(c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost, lbl Labels, ic Icons) {
	ed := &st.SkillEditor
	if !ed.Open {
		return
	}
	inputFocused := ed.FocusField == "content" || ed.ContentHandle.Focused(c)

	overlay.ModalDialog(c, p, overlay.ModalDialogSpec{
		BackdropKey: "ext-skill-ed-backdrop",
		DialogKey:   "ext-skill-ed-dialog",
		Label:       lbl.SkillEditTitle,
		Width:       stateext.SkillEditorWidth,
		BlockClose:  ed.Saving,
		BlockEscape: inputFocused,
		OnClose:     ed.Close,
		Body: func() {
			if inputFocused {
				c.OnShortcut(0, ui.KeyEscape, func() {
					ed.FocusField = "dialog"
				})
			}
			ui.Column(c.Key("ext-skill-ed-shell")).FillWidth().Grow(1).MinHeight(0).
				Padding(theme.Space20).Gap(theme.Space12).FocusBind(&ed.FocusField, "dialog").Children(func() {
				ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
					ui.Icon(c, ic.Edit).Size(16, 16).TextColor(p.InkMuted).Shrink(0)
					ui.Text(c, fmt.Sprintf("%s · %s", lbl.SkillEditTitle, ed.SkillName)).
						FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
				})
				ui.Text(c, ed.SkillPath).Font("monospace").FontSize(theme.FontLabel).TextColor(p.InkFaint).SingleLine()

				box := ui.Box(c.Key("ext-skill-ed-box")).FillWidth().Grow(1).MinHeight(220).
					Padding(theme.Space8, theme.Space10).Radius(p.RBtn).Background(p.Input)
				border := p.Line
				if ed.ContentHandle.Focused(c) {
					border = p.Accent.Alpha(0.55)
				} else if box.Hovered() {
					border = p.InkFaint.Alpha(0.55)
				}
				p.HoverWith(box.Border(1, border), motion.FieldFocus())
				box.Children(func() {
					ta := ui.TextAreaBase(c.Key("ext-skill-ed-content"), &ed.Content).
						Bind(&ed.ContentHandle).
						FocusBind(&ed.FocusField, "content").
						FillWidth().MinHeight(200).MaxHeight(340).
						Font("monospace").FontSize(theme.FontControl).LineHeight(1.45).
						TextColor(p.Ink).Label(lbl.SkillEditTitle).
						ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
					ta.OnTextKey(func(k ui.TextKey) bool {
						if k.Mods == 0 && k.Key == ui.KeyEscape {
							ed.FocusField = "dialog"
							return true
						}
						return false
					})
					if ta.Changed() {
						ed.Error = ""
					}
				})

				if ed.Error != "" {
					ui.Text(c, ed.Error).FontSize(theme.FontCaption).TextColor(p.Danger)
				}

				ui.Row(c.Key("ext-skill-ed-footer")).FillWidth().Shrink(0).Justify(ui.End).Gap(theme.Space8).Children(func() {
					overlay.DialogActionButton(c, p, "ext-skill-ed-cancel", lbl.Cancel, overlay.DialogToneSecondary, ed.Saving, ed.Close)
					overlay.DialogActionButton(c, p, "ext-skill-ed-save", lbl.Save, overlay.DialogTonePrimary, ed.Saving || strings.TrimSpace(ed.Content) == "", func() {
						if host.OnSaveSkillFile == nil {
							ed.Close()
							return
						}
						ed.Saving = true
						err := host.OnSaveSkillFile(ed.SkillPath, ed.Content)
						ed.Saving = false
						if err != nil {
							ed.Error = err.Error()
							return
						}
						st.ActionError = ""
						st.ActionNotice = fmt.Sprintf("已保存技能「%s」。", ed.SkillName)
						ed.Close()
					})
				})
			})
		},
	})
}

func buildDeleteServerConfirm(c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost, lbl Labels, ic Icons) {
	target := st.DeleteServerTarget
	if target == nil {
		return
	}
	overlay.ConfirmDialog(c, p, overlay.ConfirmDialogSpec{
		BackdropKey:  "ext-srv-del-backdrop",
		DialogKey:    "ext-srv-del-dialog",
		Label:        lbl.ConnectorDeleteTitle,
		Width:        420,
		Icon:         ic.Trash,
		IconColor:    p.Danger,
		Title:        fmt.Sprintf("删除连接器「%s」？", target.Name),
		Detail:       lbl.ConnectorDeleteDesc,
		CancelKey:    "ext-srv-del-cancel",
		CancelLabel:  lbl.Cancel,
		ConfirmKey:   "ext-srv-del-confirm",
		ConfirmLabel: lbl.Delete,
		ConfirmTone:  overlay.DialogToneDanger,
		OnCancel:     st.CloseDeleteServerConfirm,
		OnConfirm: func() {
			id := target.ID
			name := target.Name
			st.CloseDeleteServerConfirm()
			if host.OnDeleteServer == nil {
				return
			}
			if err := host.OnDeleteServer(id); err != nil {
				st.ActionError = err.Error()
				return
			}
			st.ActionError = ""
			st.ActionNotice = fmt.Sprintf("已删除连接器「%s」。", name)
		},
	})
}

func connectorScopeLabel(item stateext.ConnectorItem) string {
	switch item.Config.ManagedBy {
	case mcp.ManagedByExternal:
		if strings.TrimSpace(item.ExternalLabel) != "" {
			return item.ExternalLabel + " 资源库"
		}
		return "Magpie 资源库"
	case mcp.ManagedByPlugin:
		if item.Config.Plugin != "" {
			return "插件 · " + item.Config.Plugin
		}
		return "插件托管"
	default:
		if item.Config.Scope == store.ScopeProject {
			return "项目级"
		}
		return "用户级"
	}
}

func serverStateBadgeTone(state mcp.ServerState) display.BadgeTone {
	switch state {
	case mcp.StateConnected:
		return display.BadgeSuccess
	case mcp.StateConnecting, mcp.StateReconnecting:
		return display.BadgeInfo
	case mcp.StateNeedsLogin:
		return display.BadgeWarning
	case mcp.StateFailed, mcp.StateMissing:
		return display.BadgeDanger
	default:
		return display.BadgeNeutral
	}
}

func connectorEndpointText(cfg mcp.ServerConfig) string {
	if cfg.Transport == mcp.TransportStdio {
		if len(cfg.Args) == 0 {
			return cfg.Command
		}
		return strings.TrimSpace(cfg.Command + " " + strings.Join(cfg.Args, " "))
	}
	return cfg.URL
}
