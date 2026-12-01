// 工具内联 Diff 统计/构建、read 工具输出解析、审批队列管理与权限切换逻辑。
package main

import (
	"path/filepath"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/agent"
)

// computeDiffCounts 计算旧新文本的增删行数，供工具行尾与工具组汇总的 +N −M 展示。
func computeDiffCounts(oldText, newText string) (added, removed int) {
	if oldText == newText {
		return 0, 0
	}
	splitLines := func(s string) []string {
		if s == "" {
			return nil
		}
		s = strings.TrimSuffix(s, "\n")
		return strings.Split(s, "\n")
	}
	a := splitLines(oldText)
	b := splitLines(newText)
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		a = a[1:]
		b = b[1:]
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		a = a[:len(a)-1]
		b = b[:len(b)-1]
	}
	m, n := len(a), len(b)
	if m == 0 {
		return n, 0
	}
	if n == 0 {
		return 0, m
	}
	if m*n > 250_000 {
		counts := make(map[string]int, m)
		for _, line := range a {
			counts[line]++
		}
		common := 0
		for _, line := range b {
			if counts[line] > 0 {
				counts[line]--
				common++
			}
		}
		return n - common, m - common
	}
	prev := make([]int, n+1)
	cur := make([]int, n+1)
	for i := 1; i <= m; i++ {
		for j := 1; j <= n; j++ {
			if a[i-1] == b[j-1] {
				cur[j] = prev[j-1] + 1
			} else if prev[j] >= cur[j-1] {
				cur[j] = prev[j]
			} else {
				cur[j] = cur[j-1]
			}
		}
		prev, cur = cur, prev
	}
	lcs := prev[n]
	return n - lcs, m - lcs
}

const maxInlineDiffLines = 600

func clampLines(text string, limit int) (string, int) {
	if limit <= 0 || text == "" {
		return text, 0
	}
	lines := strings.Split(text, "\n")
	if len(lines) <= limit {
		return text, 0
	}
	return strings.Join(lines[:limit], "\n"), len(lines) - limit
}

// buildInlineDiffState 为工具调用结果或审批卡构造高亮 DiffState：
// 使用 editor.DiffBars（左缘实色增删条）与词级行内高亮，超过 600 行温和截断防卡顿。
func buildInlineDiffState(path, oldText, newText string) (ds *editor.DiffState, fitContent bool) {
	ds, fitContent, _ = buildInlineDiffStateWithClamp(path, oldText, newText)
	return ds, fitContent
}

func buildInlineDiffStateWithClamp(path, oldText, newText string) (ds *editor.DiffState, fitContent bool, omitted int) {
	cOld, dropOld := clampLines(oldText, maxInlineDiffLines)
	cNew, dropNew := clampLines(newText, maxInlineDiffLines)
	omitted = max(dropOld, dropNew)

	oldBuf := editor.NewBuffer(cOld)
	newBuf := editor.NewBuffer(cNew)
	if lang := editor.LanguageFor(filepath.Base(path)); lang != nil {
		oldBuf.SetLanguage(lang)
		newBuf.SetLanguage(lang)
	}
	lines := max(strings.Count(cOld, "\n"), strings.Count(cNew, "\n")) + 1
	fit := lines <= 120
	return &editor.DiffState{
		Old:          oldBuf,
		New:          newBuf,
		Layout:       editor.DiffUnified,
		Inline:       editor.DiffInlineWordAlt,
		Indicators:   editor.DiffBars,
		ContextLines: 3,
		Wrap:         true,
		FitContent:   fit,
	}, fit, omitted
}

// parseReadToolOutput 解析 read 工具输出的 "%d: %s" 编号行和尾部省略说明，用于构造语法高亮 + 独立行号栏视图。
func parseReadToolOutput(raw string) (code string, startLine int, tailNote string, ok bool) {
	if strings.TrimSpace(raw) == "" {
		return "", 0, "", false
	}
	lines := strings.Split(strings.TrimRight(raw, "\n"), "\n")
	var codeLines []string
	var notes []string
	firstNum := 0
	parsedCount := 0
	for idx, line := range lines {
		colon := strings.Index(line, ": ")
		if colon > 0 && colon <= 8 {
			numStr := strings.TrimSpace(line[:colon])
			if n, err := strconv.Atoi(numStr); err == nil && n > 0 {
				if firstNum == 0 {
					firstNum = n
				}
				codeLines = append(codeLines, line[colon+2:])
				parsedCount++
				continue
			}
		}
		// 末尾的非行号附注（例如 "… 还有 120 行"）单独收集
		if parsedCount > 0 && idx >= len(lines)-2 {
			if t := strings.TrimSpace(line); t != "" {
				notes = append(notes, t)
			}
			continue
		}
		return "", 0, "", false
	}
	if parsedCount == 0 {
		return "", 0, "", false
	}
	return strings.Join(codeLines, "\n"), firstNum, strings.Join(notes, " "), true
}

func (a *app) enqueueApproval(req agent.ApprovalRequest, respCh chan agent.ApprovalDecision) {
	pa := &pendingApproval{
		req:    req,
		respCh: respCh,
	}
	if req.DiffPath != "" && (req.DiffOld != "" || req.DiffNew != "") {
		pa.diffState, pa.diffFits = buildInlineDiffState(req.DiffPath, req.DiffOld, req.DiffNew)
	}
	a.approvals = append(a.approvals, pa)
}

func (a *app) cancelApproval(id string) {
	for i, pa := range a.approvals {
		if pa.req.ID == id {
			a.approvals = append(a.approvals[:i], a.approvals[i+1:]...)
			if a.collapsedApprovalID == id {
				a.collapsedApprovalID = ""
			}
			return
		}
	}
}

func (a *app) resolveApproval(id string, dec agent.ApprovalDecision) {
	for i, pa := range a.approvals {
		if pa.req.ID == id {
			if pa.answering {
				return
			}
			pa.answering = true
			a.approvals = append(a.approvals[:i], a.approvals[i+1:]...)
			if a.collapsedApprovalID == id {
				a.collapsedApprovalID = ""
			}
			select {
			case pa.respCh <- dec:
			default:
			}
			return
		}
	}
}

func (a *app) hasPendingApprovalForCurrent() bool {
	for _, pa := range a.approvals {
		if pa.req.SessionID == "" || pa.req.SessionID == a.currentID {
			return true
		}
	}
	return false
}

func (a *app) requestPermissionModeChange(mode agent.PermissionMode) {
	mode = agent.NormalizePermissionMode(mode)
	if mode == a.prefs.permissionMode() {
		return
	}
	if mode == agent.PermissionFull {
		a.fullAccessConfirm = true
		return
	}
	a.prefs.PermissionMode = string(mode)
	a.savePreferences()
	if cwd := a.currentSessionCWD(); cwd != "" {
		a.refreshProjectConfigFor(cwd)
	}
}

func (a *app) confirmEnableFullAccess() {
	a.fullAccessConfirm = false
	a.prefs.PermissionMode = string(agent.PermissionFull)
	a.savePreferences()
	if cwd := a.currentSessionCWD(); cwd != "" {
		a.refreshProjectConfigFor(cwd)
	}
	a.pushToast(ui.Toast{Title: "已切换为「完全访问」权限模式"})
}

func relativeDisplayPath(cwd, rawPath string) string {
	rawPath = strings.TrimSpace(rawPath)
	if rawPath == "" {
		return ""
	}
	if cwd != "" && filepath.IsAbs(rawPath) {
		if rel, err := filepath.Rel(cwd, rawPath); err == nil && !strings.HasPrefix(rel, "..") {
			return rel
		}
	}
	return shortenHomePath(rawPath)
}
