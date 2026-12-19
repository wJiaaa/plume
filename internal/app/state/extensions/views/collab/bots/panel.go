// panel.go 衔接拍档页与主对话的右侧面板：群页把群的工作项目与成员会话声明成面板的作用域，
// 群时间线的「等待批准」在面板里打开那位拍档那次所在会话的页签，标签写「拍档 · 项目」。
// 会话页签只读显示成员会话的完整过程（工具卡片、待办与审批横幅），在页签里就能直接批准或拒绝。
package bots

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/engines/pluginsurface"
)

// sessionPanelSlot 是右侧面板会话页签的槽位 ID，须与 plume.bots 清单里的 SessionPanelSlotID 一致。
const sessionPanelSlot = "session"

// BuildSessionPanel 渲染右侧面板里的一个拍档会话页签。须在 MyGo UI 主线程调用；跟随的会话取自页签的 Key。
func BuildSessionPanel(v pluginsurface.View, host pluginsurface.NativeHost) {
	sid := sessionOfTab(v)
	if sid == "" || host.Chat == nil {
		buildChatUnavailable()
		return
	}
	host.Chat(chatSpec{SessionID: sid, ReadOnly: true, Unavailable: buildChatUnavailable})
}

// sessionOfTab 从页签的初始上下文取出它跟随的会话：宿主给的 tabKey 形如 ext:<插件>:<槽位>:<会话 ID>。
func sessionOfTab(v pluginsurface.View) string {
	var ctx struct {
		TabKey string `json:"tabKey"`
	}
	if json.Unmarshal(v.InitialContext, &ctx) != nil {
		return ""
	}
	sid, ok := strings.CutPrefix(ctx.TabKey, "ext:"+v.PluginID+":"+v.SlotID+":")
	if !ok {
		return ""
	}
	return strings.TrimSpace(sid)
}

// openSessionTab 在右侧面板打开（或聚焦）这次回复所在成员会话的页签并展开面板，标签写「拍档 · 项目」。
func (p *pageCtrl) openSessionTab(j replyJob) {
	open := p.deps.OpenPanelTab
	if open == nil || j.SessionID == "" {
		return
	}
	gid := p.key().id
	title := ui.Untrack(func() string { return p.ws.sessionLabel(gid, j.BotID, j.Project) })
	open(pluginsurface.PanelTabSpec{Slot: sessionPanelSlot, Key: j.SessionID, Title: title})
}

// sessionLabel 是成员会话给用户看的名字：拍档自己目录里的会话只写拍档名，项目里的写「拍档 · 项目名」。
func (ws *botsWorkspace) sessionLabel(gid, botID, dir string) string {
	if dir == "" {
		return ws.botName(botID)
	}
	return ws.botName(botID) + " · " + ws.projectName(gid, dir)
}

// watchPanel 让右侧面板跟随当前选中的群：群页声明群的作用域，选中拍档或空状态时取消，页面卸载时也取消。
// 在页面这一层监听，换群时直接改声明，不经过「取消」，面板不会闪一下。
func (p *pageCtrl) watchPanel(c *ui.Context) {
	declare := p.deps.PanelScope
	if declare == nil {
		return
	}
	ui.WatchFunc(func() pluginsurface.PanelScope {
		if k := p.key(); k.mode == modeGroup {
			if g := p.ws.readGroup(k.id); g.ID != "" {
				return p.ws.panelScopeOf(g)
			}
		}
		return pluginsurface.PanelScope{}
	}, func(sc, _ pluginsurface.PanelScope) {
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
	ui.OnCleanup(func() { declare(pluginsurface.PanelScope{}) })
}

// panelScopeOf 把群换成右侧面板的作用域：群的工作项目可切换，默认选群里最近开工的项目；
// 会话列出每位成员在自己目录里的会话和各项目里的会话，面板的「后台任务」汇总它们，按拍档或项目筛。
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
	return pluginsurface.PanelScope{Key: g.ID, Projects: projects, Project: g.ActiveProject, Sessions: sessions}
}

func samePanelScope(x, y pluginsurface.PanelScope) bool {
	return x.Key == y.Key && x.Project == y.Project && slices.Equal(x.Projects, y.Projects) && slices.Equal(x.Sessions, y.Sessions)
}
