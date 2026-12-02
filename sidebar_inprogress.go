// sidebar_inprogress.go 实现侧栏「进行中」置顶动态分区（按进入先后、平铺禁拖、行尾项目名、当前会话切走才撤）与项目/会话悬停详情。
package main

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/project"
	"plume/internal/session"
)

func (a *app) sessionIsActivelyRunningOrWaiting(id string) bool {
	if id == "" {
		return false
	}
	return a.isRunning(id) || a.hasPendingApprovalForSession(id)
}

// syncInProgressOrder 维护「进行中」动态分区的进入先后顺序：
// 1. 正在运行或等批准的未归档会话按首次进入顺序追加；
// 2. 当前正打开的会话若刚从运行中结束，保持留驻直到用户切去其他会话才撤出。
func (a *app) syncInProgressOrder() []session.Summary {
	byID := make(map[string]session.Summary, len(a.sessions))
	for _, s := range a.sessions {
		if !s.Archived {
			byID[s.ID] = s
		}
	}
	// 先把新进入运行/等批准的会话按顺序追加到尾部。
	for _, s := range a.sessions {
		if s.Archived {
			continue
		}
		if a.sessionIsActivelyRunningOrWaiting(s.ID) {
			if !slices.Contains(a.sessionList.inProgressOrder, s.ID) {
				a.sessionList.inProgressOrder = append(a.sessionList.inProgressOrder, s.ID)
			}
			if a.currentID == s.ID {
				a.sessionList.inProgressStayID = s.ID
			}
		}
	}
	// 过滤出仍然活跃或属于当前会话留驻（切走才撤）的条目。
	kept := a.sessionList.inProgressOrder[:0]
	out := make([]session.Summary, 0, len(a.sessionList.inProgressOrder))
	for _, id := range a.sessionList.inProgressOrder {
		s, ok := byID[id]
		if !ok {
			continue
		}
		active := a.sessionIsActivelyRunningOrWaiting(id)
		staying := id == a.sessionList.inProgressStayID && a.currentID == id
		if active || staying {
			kept = append(kept, id)
			out = append(out, s)
		}
	}
	a.sessionList.inProgressOrder = kept
	if a.sessionList.inProgressStayID != "" && a.currentID != a.sessionList.inProgressStayID {
		a.sessionList.inProgressStayID = ""
	}
	return out
}

func (a *app) projectNameForSession(s session.Summary) string {
	if s.ProjectID != "" {
		if pr, _ := a.findProject(s.ProjectID); pr != nil && strings.TrimSpace(pr.Name) != "" {
			return pr.Name
		}
	}
	if s.CWD != "" {
		if pr, _ := a.findProjectByPath(s.CWD); pr != nil && strings.TrimSpace(pr.Name) != "" {
			return pr.Name
		}
	}
	return ""
}

// buildSidebarInProgressSection 渲染侧栏最顶部的「进行中」动态分区：按进入先后平铺展示、不可拖拽、行尾附所属项目名。
func (a *app) buildSidebarInProgressSection(c *ui.Context, keyPrefix string, items []session.Summary, now time.Time, p palette) {
	if len(items) == 0 {
		return
	}
	m := locales.In(c.Locale())
	a.sectionHeader(c, keyPrefix+"sec-inprogress", m.SidebarSectionInProgress(), true, false, true, items, p, nil, "", nil, nil)
	ui.Column(c.Key(keyPrefix + "col-inprogress")).FillWidth().Gap(2).Children(func() {
		for _, s := range items {
			a.sessionRow(c, keyPrefix+"prog-", s, now, p, sessionRowOpts{
				canDrag:     false,
				trailingTag: a.projectNameForSession(s),
			})
		}
	})
}

func (a *app) sessionHoverDetail(m locales.Messages, s session.Summary) string {
	title := strings.TrimSpace(s.Title)
	if title == "" {
		title = m.TrayNewSessionFallback()
	}
	parts := []string{title}
	meta := m.SidebarHoverMessages(s.MessageCount)
	if s.UpdatedAt > 0 {
		meta += " · " + sessionExactTime(time.UnixMilli(s.UpdatedAt))
	}
	parts = append(parts, meta)
	if projName := a.projectNameForSession(s); projName != "" {
		parts = append(parts, projName)
	}
	if s.CWD != "" {
		parts = append(parts, shortenHomePath(s.CWD))
	}
	return strings.Join(parts, "\n")
}

func projectHoverDetail(m locales.Messages, proj project.Project, sessionCount int) string {
	return m.SidebarHoverProjectInfo(shortenHomePath(proj.Path), sessionCount, len(proj.Folders))
}

// shouldShowSessionInSidebar 过滤掉 0 消息且无标题的孤儿空壳会话（已命名、有消息、置顶、当前、运行中或有草稿的会话保留显示）。
func (a *app) shouldShowSessionInSidebar(s session.Summary) bool {
	if s.MessageCount > 0 || s.TitleEdited || strings.TrimSpace(s.Title) != "" || s.Pinned || s.ID == a.currentID || a.sessionIsActivelyRunningOrWaiting(s.ID) {
		return true
	}
	if d, ok := a.drafts[s.ID]; ok && (strings.TrimSpace(d.text) != "" || len(d.attachments) > 0 || len(d.quotes) > 0) {
		return true
	}
	return false
}
