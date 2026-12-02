// sidebar_inprogress.go 提供侧栏会话活跃判定、所属项目名解析与 0 消息空壳过滤辅助函数。
package main

import (
	"strings"

	"plume/internal/session"
)

func (a *app) sessionIsActivelyRunningOrWaiting(id string) bool {
	if id == "" {
		return false
	}
	return a.isRunning(id) || a.hasPendingApprovalForSession(id)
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
