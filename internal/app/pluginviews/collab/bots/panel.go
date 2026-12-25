// panel.go 衔接拍档页与主对话的右侧面板：群页把群的工作项目与成员会话声明成面板的作用域，
// 并为请求卡提供本群与跨群拍档的来源标签。
package bots

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/engines/pluginsurface"
)

// groupSessions 列出群里各位拍档的会话和给用户看的叫法（「拍档」或「拍档 · 项目」）：群记录里的，
// 加上正在回复、群记录还没刷新到的那几次所在的会话。响应式。
func (ws *botsWorkspace) groupSessions(c *groupConv) map[string]string {
	out := map[string]string{}
	g := ws.readGroup(c.gid)
	for _, m := range g.Members {
		if m.SessionID != "" {
			out[m.SessionID] = ws.sessionLabel(g.ID, m.BotID, "")
		}
		for _, ms := range m.Sessions {
			if ms.SessionID != "" {
				out[ms.SessionID] = ws.sessionLabel(g.ID, m.BotID, ms.Dir)
			}
		}
	}
	_ = c.rev.Get()
	for _, r := range c.rounds {
		for _, j := range r.Jobs {
			if _, ok := out[j.SessionID]; j.SessionID != "" && !ok {
				out[j.SessionID] = ws.sessionLabel(c.gid, j.BotID, j.Project)
			}
		}
	}
	return out
}

// sessionLabel 是成员会话给用户看的名字：拍档自己目录里的会话只写拍档名，项目里的写「拍档 · 项目名」。
func (ws *botsWorkspace) sessionLabel(gid, botID, dir string) string {
	if dir == "" {
		return ws.botName(botID)
	}
	return ws.botName(botID) + " · " + ws.projectName(gid, dir)
}

// otherGroupSource 是 gid 以外的群里拍档来要处理时卡上的来源，带上群名（gid 为空时找所有群，私聊页用）；
// 不是哪个群里拍档的会话回空，由宿主用会话标题。
func (ws *botsWorkspace) otherGroupSource(gid, sid string) string {
	if sid == "" {
		return ""
	}
	_ = ws.groupsRev.Get()
	for _, g := range ws.groups {
		if g.ID == gid {
			continue
		}
		if botID, dir, ok := sessionOwner(g, sid); ok {
			return ws.requestLabel(g, botID, dir)
		}
	}
	return ""
}

// requestSource 是群页里卡上的来源：本群拍档的卡在本群页里不用再写群名，只写拍档，在项目里写「拍档 · 项目」；
// 别的群拍档的卡带上群名。成员表里还没记上的项目会话按这一轮的任务认。
func (ws *botsWorkspace) requestSource(c *groupConv, sid string) string {
	if sid == "" {
		return ""
	}
	if botID, dir, ok := sessionOwner(ws.readGroup(c.gid), sid); ok {
		return ws.sessionLabel(c.gid, botID, dir)
	}
	_ = c.rev.Get()
	for _, r := range c.rounds {
		for _, j := range r.Jobs {
			if j.SessionID != "" && j.SessionID == sid {
				return ws.sessionLabel(c.gid, j.BotID, j.Project)
			}
		}
	}
	return ws.otherGroupSource(c.gid, sid)
}

// sessionOwner 找 sid 是群 g 里哪位拍档的会话：拍档自己的会话 dir 为空，项目里的会话带项目目录。
func sessionOwner(g groupRecord, sid string) (botID, dir string, ok bool) {
	for _, m := range g.Members {
		if m.SessionID == sid {
			return m.BotID, "", true
		}
		for _, ms := range m.Sessions {
			if ms.SessionID == sid {
				return m.BotID, ms.Dir, true
			}
		}
	}
	return "", "", false
}

// requestLabel 是别的群、私聊页里卡上的来源「拍档 · 群」，在项目里的再带上项目；和面板标签「拍档 · 项目」一样拍档在前。
func (ws *botsWorkspace) requestLabel(g groupRecord, botID, dir string) string {
	label := ws.botName(botID) + " · " + g.Name
	if dir != "" {
		label += " · " + ws.projectName(g.ID, dir)
	}
	return label
}

// watchPanel 让右侧面板跟随当前选中的群：群页声明群的作用域，选中拍档或空状态时取消。
// 在页面这一层监听，换群时直接改声明，不经过「取消」，面板不会闪一下。
// 页面卸载离开去其他主视图时不清空宿主已登记的声明，避免切回群聊首帧面板开关消失、更新按钮右移。
func (p *pageCtrl) watchPanel(c *ui.Context) {
	declare := p.deps.PanelScope
	if declare == nil {
		return
	}
	currentScope := func() pluginsurface.PanelScope {
		if k := p.key(); k.mode == modeGroup {
			if g := p.ws.readGroup(k.id); g.ID != "" {
				return p.ws.panelScopeOf(g)
			}
		}
		return pluginsurface.PanelScope{}
	}
	syncNow := func() {
		if !p.disposed {
			declare(ui.Untrack(currentScope))
		}
	}
	p.ws.panelScopeSync = syncNow
	ui.WatchFunc(currentScope, func(sc, _ pluginsurface.PanelScope) {
		// 声明会改宿主的布局状态，放到下一拍执行，避免构建体同步回调写宿主信号。
		if c == nil {
			declare(sc)
			return
		}
		c.Post(func() {
			if !p.disposed {
				declare(sc)
			}
		})
	}, samePanelScope)
	ui.OnCleanup(func() {
		if p.ws.panelScopeSync != nil {
			p.ws.panelScopeSync = nil
		}
	})
}

// panelScopeOf 把群换成右侧面板的作用域：群的工作项目可切换，默认选群里最近开工的项目；
// 会话列出每位成员在自己目录里的会话和各项目里的会话，面板的「后台任务」按顶部选中的项目汇总它们，再按拍档筛；
// 项目菜单末尾的「添加工作项目」选个文件夹加进群。
func (ws *botsWorkspace) panelScopeOf(g groupRecord) pluginsurface.PanelScope {
	var projects []pluginsurface.ProjectInfo
	for _, pj := range g.Projects {
		projects = append(projects, pluginsurface.ProjectInfo{ID: pj.ID, Name: ws.projectName(g.ID, pj.Dir), Path: pj.Dir})
	}
	var sessions []pluginsurface.PanelScopeSession
	for _, m := range g.Members {
		name := ws.botName(m.BotID)
		if m.SessionID != "" {
			sessions = append(sessions, pluginsurface.PanelScopeSession{ID: m.SessionID, Label: name, Member: name})
		}
		for _, ms := range m.Sessions {
			if ms.SessionID != "" {
				sessions = append(sessions, pluginsurface.PanelScopeSession{
					ID: ms.SessionID, Label: ws.sessionLabel(g.ID, m.BotID, ms.Dir), Member: name, Dir: ms.Dir,
				})
			}
		}
	}
	sc := pluginsurface.PanelScope{Key: g.ID, Projects: projects, Project: g.ActiveProject, Sessions: sessions}
	if pick := ws.deps.PickFolder; pick != nil {
		gid := g.ID
		sc.AddProject = func() { pick(func(dir string) { ws.addGroupProject(gid, dir) }) }
	}
	return sc
}

// addGroupProject 把选好的文件夹加进群的工作项目；已在列表里的不重复加。
func (ws *botsWorkspace) addGroupProject(gid, dir string) {
	dir = strings.TrimSpace(dir)
	g, ok := ws.groupByID(gid)
	if dir == "" || !ok || slices.ContainsFunc(g.Projects, func(p groupProject) bool { return p.Dir == dir }) {
		return
	}
	next := append(slices.Clone(g.Projects), groupProject{Dir: dir})
	ws.patchGroup(groupPatch{ID: gid, Projects: &next}, func(error) {})
}

func samePanelScope(x, y pluginsurface.PanelScope) bool {
	return x.Key == y.Key && x.Project == y.Project && slices.Equal(x.Projects, y.Projects) && slices.Equal(x.Sessions, y.Sessions)
}
