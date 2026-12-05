// projects_worktree.go 渲染工作区状态栏中的新对话 Worktree 开关（按项目记忆）并委托渲染已有会话的工作树签菜单与提醒。
package projects

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildWorkspaceWorktreeControl(c *ui.Context, cp *state.ChatPane, sid string, curProj *project.Project, gitSt *gitutil.Status, p theme.Palette, m locales.Messages) {
	if a.Bus.BuildWorktreeComposerBar == nil {
		return
	}
	if a.AgentRuntime.Plugins != nil && !a.AgentRuntime.Plugins.IsEnabled("plume.worktree") {
		return
	}

	// 新对话首条前：仅在 Git 项目下展示可记忆的 Worktree 开关（首轮发消息消费）。
	if sid == "" {
		if curProj == nil || gitSt == nil || !gitSt.IsRepo {
			return
		}
		enabled := a.Prefs.WorktreeEnabledForProject(curProj.ID)
		tip := m.WtToggleTipOff()
		if enabled {
			tip = m.WtToggleTipOn()
		}
		btn := ui.ButtonBase(paneKey(cp, c, "workspace-wt-toggle")).Height(24).Padding(0, 7).Radius(p.RSM).
			AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(m.WtToggleLabel()).Tooltip(tip)
		bg := ui.Transparent
		borderCol := p.LineSoft
		fgCol := p.InkMuted
		iconCol := p.InkFaint
		if enabled {
			bg = p.Accent.Alpha(theme.Lerp(0.12, 0.18, p.DarkMix))
			borderCol = p.Accent.Alpha(0.45)
			fgCol = p.Accent
			iconCol = p.Accent
		} else if btn.Hovered() {
			bg = p.CardHover
			fgCol = p.Ink
		}
		if enabled && btn.Hovered() {
			bg = p.Accent.Alpha(theme.Lerp(0.18, 0.25, p.DarkMix))
		}
		p.Hover(btn.Background(bg).Border(1, borderCol))
		btn.Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
				ui.Icon(c, icons.GitFork).Size(12, 12).TextColor(iconCol).Shrink(0)
				ui.Text(c, m.WtToggleLabel()).FontSize(12).TextColor(fgCol).SingleLine()
			})
		})
		projID := curProj.ID
		btn.OnClick(func() {
			a.Prefs.SetWorktreeForProject(projID, !enabled)
			a.SavePreferences()
			c.Invalidate()
		})
		return
	}

	// 已有会话：委托内置插件渲染工作树签菜单、冲突操作条或建树失败常驻提醒。
	a.Bus.BuildWorktreeComposerBar(c, p, sid)
}
