// panel.go 衔接拍档页与主对话的右侧面板：群页声明面板跟随哪个会话，群时间线的「等待批准」在面板里打开那位拍档的会话页签。
// 会话页签只读显示成员会话的完整过程（工具卡片、待办与审批横幅），在页签里就能直接批准或拒绝。
package bots

import (
	"encoding/json"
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

// openSessionTab 在右侧面板打开（或聚焦）这次回复所在成员会话的页签并展开面板，标签写拍档名。
func (p *pageCtrl) openSessionTab(j replyJob) {
	open := p.deps.OpenPanelTab
	if open == nil || j.SessionID == "" {
		return
	}
	title := ui.Untrack(func() string { return p.ws.botName(j.BotID) })
	open(pluginsurface.PanelTabSpec{Slot: sessionPanelSlot, Key: j.SessionID, Title: title})
}

// watchPanel 让右侧面板跟随当前选中的群：群页声明群主在群里的会话，没有群主时用第一位成员的；
// 选中拍档或空状态时取消，页面卸载时也取消。在页面这一层监听，换群时直接改声明，不经过「取消」，面板不会闪一下。
func (p *pageCtrl) watchPanel(c *ui.Context) {
	declare := p.deps.PanelSession
	if declare == nil {
		return
	}
	ui.Watch(func() string {
		if k := p.key(); k.mode == modeGroup {
			return panelSessionOf(p.ws.readGroup(k.id))
		}
		return ""
	}, func(sid, _ string) {
		// 声明会改宿主的布局状态，放到下一拍执行，避免构建体同步回调写宿主信号。
		if c == nil {
			declare(sid)
			return
		}
		c.Post(func() {
			if !p.disposed {
				declare(sid)
			}
		})
	})
	ui.OnCleanup(func() { declare("") })
}

// panelSessionOf 返回群主在群里的会话；没有群主或群主不在成员里时取第一位成员的。
func panelSessionOf(g groupRecord) string {
	for _, m := range g.Members {
		if m.BotID == g.Owner && m.SessionID != "" {
			return m.SessionID
		}
	}
	for _, m := range g.Members {
		if m.SessionID != "" {
			return m.SessionID
		}
	}
	return ""
}
