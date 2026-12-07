// projects_worktree.go 渲染工作区状态栏中的新对话 Worktree 开关（对齐 Electron ComposerToggle：内存态按项目勾选，首条发送后复位）并委托渲染已有会话的工作树签菜单与提醒。
package projects

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) isWorktreePluginEnabled() bool {
	if a.RT != nil && a.RT.Plugins != nil {
		return a.RT.Plugins.IsEnabled("plume.worktree")
	}
	return true
}

// shouldHideBranchChipForWorktree 对齐 Electron BranchChip：当前对话运行在独立工作树分支上时隐藏常规分支签，
// 避免在工作树内切分支导致对话产出落到不可见位置；建树失败（无工作树记录且位于普通分支）时保留分支签。
func (a *view) shouldHideBranchChipForWorktree(sid string, gitSt *gitutil.Status) bool {
	if sid == "" || !a.isWorktreePluginEnabled() {
		return false
	}
	if a.host.SessionHasWorktree != nil && a.host.SessionHasWorktree(sid) {
		return true
	}
	if gitSt != nil && strings.HasPrefix(strings.TrimSpace(gitSt.Branch), gitutil.DefaultWorktreeBranchPrefix) {
		return true
	}
	return false
}

func (a *view) buildWorkspaceWorktreeControl(c *ui.Context, cp *state.ChatPane, sid string, curProj *project.Project, gitSt *gitutil.Status, p theme.Palette, m locales.Messages) {
	if a.host.BuildWorktreeComposerBar == nil {
		return
	}
	if !a.isWorktreePluginEnabled() {
		return
	}

	// 新对话首条前：仅在 Git 项目下展示无边框 24px 开关（关闭态纯 14px 图标，开启态展开「工作树」与强调色淡底）。
	if sid == "" {
		if curProj == nil || gitSt == nil || !gitSt.IsRepo {
			return
		}
		enabled := false
		if a.host.WorktreePickForProject != nil {
			enabled = a.host.WorktreePickForProject(curProj.ID)
		}
		tip := m.WtToggleTipOff()
		if enabled {
			tip = m.WtToggleTipOn()
		}
		uiSize := max(float32(12), a.Prefs.FontSizeValue()-1)

		// 开关两态保持同一左右 5px 内边距（关态 5+14+5=24px 正方块），点击切换时图标不横向跳动。
		btn := ui.ButtonBase(paneKey(cp, c, "workspace-wt-toggle")).Height(24).MinWidth(24).Padding(0, 5).Radius(p.RBtn).
			AlignItems(ui.Center).Shrink(0).Cursor(ui.CursorPointer).Label(tip).Tooltip(tip)

		bg := ui.Transparent
		fgCol := p.InkFaint
		if enabled {
			bg = p.AccentDim
			fgCol = p.Accent
			if btn.Hovered() {
				bg = p.Accent.Alpha(theme.Lerp(0.15, 0.22, p.DarkMix))
			}
		} else if btn.Pressed() {
			bg = p.Elevated
			fgCol = p.Ink
		} else if btn.Hovered() {
			bg = p.CardHover
			fgCol = p.Ink
		}
		p.Hover(btn.Background(bg))
		btn.Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
				ui.Icon(c, icons.GitFork).Size(14, 14).TextColor(fgCol).Shrink(0)
				if enabled {
					ui.Text(c, m.WtToggleLabel()).FontSize(uiSize).FontWeight(theme.WeightRegular).TextColor(fgCol).SingleLine().Padding(0, 2, 0, 0)
				}
			})
		})
		projID := curProj.ID
		btn.OnClick(func() {
			if a.host.SetWorktreePickForProject != nil {
				a.host.SetWorktreePickForProject(projID, !enabled)
			}
			c.Invalidate()
		})
		return
	}

	// 已有会话：委托内置插件渲染工作树签菜单或建树失败常驻提醒。
	a.host.BuildWorktreeComposerBar(c, p, sid)
}
