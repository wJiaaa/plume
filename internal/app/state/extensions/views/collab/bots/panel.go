// panel.go 衔接拍档页与主对话的右侧面板：群页把群的工作项目与成员会话声明成面板的作用域，拍档消息上的「查看过程」
// 在面板里打开那次所在会话的页签（标签写「拍档 · 项目」），只读显示完整过程；要用户处理的请求在群输入框上方处理，
// 页签里不重复，用户消息只显示群里那句原话，回复里写给其他拍档的交接记录也不显示。
package bots

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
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
	host.Chat(chatSpec{
		SessionID: sid, ReadOnly: true, NoRequests: true, WaitingText: locales.BotsWaitingInGroup, UserText: triggerText, ReplyText: dropHandoff,
		Unavailable: buildChatUnavailable,
	})
}

// dropHandoff 去掉回复末尾写给其他拍档接力用的交接记录（<handoff>…</handoff>，群里也不显示，见插件的 team.go）；
// 没有交接记录或回复里只有它时返回空串，宿主照原文显示。
func dropHandoff(text string) string {
	i := strings.LastIndex(text, "<handoff>")
	if i < 0 {
		return ""
	}
	clean := strings.TrimSpace(text[:i])
	if j := strings.Index(text[i:], "</handoff>"); j >= 0 {
		if tail := strings.TrimSpace(text[i+j+len("</handoff>"):]); tail != "" {
			clean = strings.TrimSpace(clean + "\n\n" + tail)
		}
	}
	return clean
}

// 插件发给成员会话的每一轮输入里，群里要回复的那条消息夹在这几句之间（见插件的 prompt.go 与 team.go，
// 那边有测试守着这几句不变）。两种界面语言各一套。
var triggerMarks = []struct{ open, close, merge, attach, user string }{
	{"\n现在请回复这条消息：\n", "\n\n直接写你要发到群里的话", "\n\n合回任务：", "\n附件（本机文件，用工具读取）：", "用户"},
	{"\nReply to this message now:\n", "\n\nWrite only what you want to post", "\n\nMerge-back task: ", "\nAttachments (local files, read them with your tools): ", "User"},
}

// triggerText 从插件拼好的一轮输入里取出群里要回复的那条消息：用户的话照原文，别人的话前面带上名字和冒号。
// 认不出格式（例如用户在页签外直接和会话说话）时返回空串，宿主照原文显示。
func triggerText(text string) string {
	for _, mk := range triggerMarks {
		i, j := strings.Index(text, mk.open), strings.LastIndex(text, mk.close)
		if i < 0 || j < i+len(mk.open) {
			continue
		}
		body := text[i+len(mk.open) : j]
		body, _, _ = strings.Cut(body, mk.merge)
		body, _, _ = strings.Cut(body, mk.attach)
		rest, ok := strings.CutPrefix(body, "【")
		if !ok {
			return strings.TrimSpace(body)
		}
		author, said, ok := strings.Cut(rest, "】")
		if !ok {
			return strings.TrimSpace(body)
		}
		if said = strings.TrimSpace(said); author == mk.user {
			return said
		}
		return author + "：" + said
	}
	return ""
}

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
