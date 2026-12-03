// composer_autocomplete_expand.go 在消息发送前捕获快照、校验内置斜杠命令并异步现读展开命令、技能与会话引用。
package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"plume/internal/commands"
	"plume/internal/locales"
	"plume/internal/session"
)

type composerExpandSnapshot struct {
	cwd           string
	dataDir       string
	extKey        string
	extLoaded     bool
	locale        string
	commands      []commands.DiskCommand
	skills        []localSkill
	sessionTitles map[string]string
	store         *session.Store
}

type composerExpandResult struct {
	text    string
	deliver commands.Delivery
	errMsg  string
	scanned bool
	cmds    []commands.DiskCommand
	skills  []localSkill
}

func (a *app) finishAsyncComposerSend(extKey, targetID string, targetView *sessionView, initialInput string, atts []pendingAttachment, qs []draftQuote, later bool, res composerExpandResult) {
	a.ac.expanding = false
	if res.scanned {
		a.applyScannedLocalExtensions(extKey, res.cmds, res.skills)
	}
	if res.errMsg != "" {
		a.pushToast(ui.Toast{Title: res.errMsg, Type: "error"})
		return
	}
	sameSession := a.currentID == targetID ||
		(targetID == "" && targetView != nil && targetView.id != "" && a.currentID == targetView.id && a.views[targetView.id] == targetView)
	if !sameSession || a.input != initialInput {
		return
	}
	a.clearComposerDraft(nil)
	a.sendMessageToViewWithDelivery(a.currentView(), true, res.text, atts, qs, res.deliver, later)
}

func (a *app) captureComposerExpandSnapshot(raw string) (composerExpandSnapshot, bool) {
	return a.captureComposerExpandSnapshotForSession(a.currentID, raw)
}

func (a *app) captureComposerExpandSnapshotForSession(sessionID, raw string) (composerExpandSnapshot, bool) {
	cwd := a.sessionCWD(sessionID)
	extKey := cwd + "\x00" + a.dataDir
	extLoaded := a.ac.extCacheKey == extKey && !a.ac.extCacheAt.IsZero()
	var cmds []commands.DiskCommand
	var skills []localSkill
	if extLoaded {
		cmds = slices.Clone(a.ac.commands)
		skills = slices.Clone(a.ac.skills)
	}
	snap := composerExpandSnapshot{
		cwd:       cwd,
		dataDir:   a.dataDir,
		extKey:    extKey,
		extLoaded: extLoaded,
		locale:    i18n.Locale(),
		commands:  cmds,
		skills:    skills,
		store:     a.store,
	}

	trimmed := strings.TrimSpace(raw)
	needsIO := false
	// 任意非内置 /命令均在发送前现读磁盘，确保新建或修改后的命令立即生效。
	if inv, ok := commands.ParseInvocation(trimmed); ok && inv.Trigger == '/' && inv.Name != "clear" && inv.Name != "commands" {
		needsIO = true
	}
	if strings.Contains(raw, "$") && !extLoaded {
		needsIO = true
	}
	if strings.Contains(raw, "@session:") {
		for _, field := range strings.Fields(raw) {
			if !strings.HasPrefix(field, "@session:") {
				continue
			}
			sid := strings.TrimRight(strings.TrimPrefix(field, "@session:"), ",.;:!?。，；：！？)")
			if sid == "" {
				continue
			}
			if _, exists := snap.sessionTitles[sid]; exists {
				continue
			}
			if summary, ok := a.findSession(sid); ok {
				if snap.sessionTitles == nil {
					snap.sessionTitles = map[string]string{}
				}
				snap.sessionTitles[sid] = summary.Title
				if snap.store != nil {
					needsIO = true
				}
			}
		}
	}
	return snap, needsIO
}

func expandComposerTextWithSnapshot(raw string, snap composerExpandSnapshot) composerExpandResult {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return composerExpandResult{}
	}
	out := raw
	var deliver commands.Delivery
	cmds := snap.commands
	skills := snap.skills
	loaded := snap.extLoaded
	scanned := false

	ensureExts := func() {
		if loaded {
			return
		}
		cmds = discoverLocalCommands(snap.cwd, snap.dataDir)
		skills = discoverLocalSkills(snap.cwd, snap.dataDir)
		loaded = true
		scanned = true
	}

	// 1. 自定义 /命令 现读磁盘并展开（支持精确匹配与唯一末段匹配）。
	if inv, ok := commands.ParseInvocation(trimmed); ok && inv.Trigger == '/' && inv.Name != "clear" && inv.Name != "commands" {
		loadRes := commands.LoadForWorkspace(snap.dataDir, snap.cwd)
		cmds = loadRes.Commands
		scanned = true
		if !loaded {
			skills = discoverLocalSkills(snap.cwd, snap.dataDir)
			loaded = true
		}
		diskEntries := diskCommandsToEntries(cmds)
		if resolved, found := commands.ResolveEntry(diskEntries, inv.Name); found && resolved.Disk != nil {
			out = commands.ExpandTemplate(resolved.Disk.Content, inv.Rest)
			deliver = resolved.Disk.Deliver
		} else if unreadableCommandMatch(snap.dataDir, snap.cwd, loadRes.Diagnostics, diskEntries, inv.Name) {
			m := locales.In(snap.locale)
			return composerExpandResult{
				errMsg:  m.CmdReadFailed(m.CmdDiagUnreadable()),
				scanned: scanned,
				cmds:    cmds,
				skills:  skills,
			}
		}
	}

	// 2. $技能引用：附带 SKILL.md 位置供模型读取。
	if strings.Contains(out, "$") {
		ensureExts()
		var skillNotes []string
		for _, sk := range skills {
			token := "$" + sk.name
			if containsWordToken(out, token) {
				skillNotes = append(skillNotes, fmt.Sprintf("- 技能 `%s`：%s", sk.name, sk.path))
			}
		}
		if len(skillNotes) > 0 {
			out += "\n\n<referenced_skills>\n以下为本次点名使用的本地技能文件，请先用 read 读取并遵循：\n" + strings.Join(skillNotes, "\n") + "\n</referenced_skills>"
		}
	}

	// 3. @session:<id> 历史会话引用：附带会话标题与近期摘要上下文。
	if strings.Contains(out, "@session:") && len(snap.sessionTitles) > 0 {
		var sessNotes []string
		seen := map[string]bool{}
		for _, field := range strings.Fields(out) {
			if !strings.HasPrefix(field, "@session:") {
				continue
			}
			sid := strings.TrimRight(strings.TrimPrefix(field, "@session:"), ",.;:!?。，；：！？)")
			if sid == "" || seen[sid] {
				continue
			}
			seen[sid] = true
			title, ok := snap.sessionTitles[sid]
			if !ok {
				continue
			}
			note := fmt.Sprintf("session://%s（标题：%s）", sid, title)
			if snap.store != nil {
				if msgs, err := snap.store.Messages(context.Background(), sid); err == nil && len(msgs) > 0 {
					start := max(0, len(msgs)-4)
					var lines []string
					for _, m := range msgs[start:] {
						if m.IsToolResultOnly() {
							continue
						}
						txt := strings.TrimSpace(m.Text())
						if txt == "" {
							continue
						}
						if r := []rune(txt); len(r) > 160 {
							txt = string(r[:160]) + "…"
						}
						lines = append(lines, fmt.Sprintf("  [%s] %s", m.Role, txt))
					}
					if len(lines) > 0 {
						note += "\n" + strings.Join(lines, "\n")
					}
				}
			}
			sessNotes = append(sessNotes, note)
		}
		if len(sessNotes) > 0 {
			out += "\n\n<referenced_sessions>\n" + strings.Join(sessNotes, "\n\n") + "\n</referenced_sessions>"
		}
	}

	return composerExpandResult{
		text:    out,
		deliver: deliver,
		scanned: scanned,
		cmds:    cmds,
		skills:  skills,
	}
}

func (a *app) applyScannedLocalExtensions(extKey string, cmds []commands.DiskCommand, skills []localSkill) {
	wantKey := a.currentSessionCWD() + "\x00" + a.dataDir
	if extKey != wantKey {
		return
	}
	a.ac.extCacheKey = extKey
	a.ac.extCacheAt = time.Now()
	a.ac.extCacheLoading = false
	a.ac.commands = cmds
	a.ac.skills = skills
	a.ac.extCacheGen++
	a.ac.cachedItemsValid = false
}

func (a *app) applySessionProjectForClear(sessionID string) {
	if sessionID == "" {
		return
	}
	targetProjID := ""
	if proj := a.projectForSession(sessionID); proj != nil {
		targetProjID = proj.ID
	}
	if a.prefs.SelectedProjectID != targetProjID {
		a.prefs.SelectedProjectID = targetProjID
		a.savePreferences()
	}
}

func (a *app) executeBuiltinClear(rest string, setText func(string)) bool {
	m := locales.In(i18n.Locale())
	if len(a.attachments) > 0 || len(a.quotes) > 0 {
		a.pushToast(ui.Toast{Title: m.CmdNoFiles(), Type: "warning"})
		return false
	}
	if strings.TrimSpace(rest) != "" {
		a.pushToast(ui.Toast{Title: m.CmdNoArgs(), Type: "warning"})
		return false
	}
	a.applySessionProjectForClear(a.currentID)
	a.clearComposerDraft(setText)
	delete(a.drafts, "")
	if entry := a.sessionUIStore[""]; entry != nil {
		entry.draft = sessionDraft{}
	}
	a.disposeSessionView(a.draft)
	a.draft = nil
	a.syncKeepAwake()
	if a.currentID == "" {
		a.showSession("")
	} else {
		a.openSession("")
	}
	return true
}

func (a *app) executeBuiltinManage(rest string, setText func(string)) bool {
	m := locales.In(i18n.Locale())
	if strings.TrimSpace(rest) != "" {
		a.pushToast(ui.Toast{Title: m.CmdNoArgs(), Type: "error"})
		return false
	}
	a.clearComposerTextOnly(setText)
	a.openCommandsSettings()
	return true
}

// expandComposerText 在发送前展开自定义 /命令、附加 $技能路径提示与 @session: 会话摘要提示。
// 若是内建立即动作（如 /clear 或 /commands），返回 handled=true 表示已处理且不发给模型。
func (a *app) expandComposerText(raw string) (expanded string, handled bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}

	if inv, ok := commands.ParseInvocation(trimmed); ok && inv.Trigger == '/' {
		switch inv.Name {
		case "clear":
			a.executeBuiltinClear(inv.Rest, nil)
			return "", true
		case "commands":
			a.executeBuiltinManage(inv.Rest, nil)
			return "", true
		}
	}

	snap, _ := a.captureComposerExpandSnapshot(raw)
	res := expandComposerTextWithSnapshot(raw, snap)
	if res.scanned {
		a.applyScannedLocalExtensions(snap.extKey, res.cmds, res.skills)
	}
	if res.errMsg != "" {
		a.pushToast(ui.Toast{Title: res.errMsg, Type: "error"})
		return "", true
	}
	return res.text, false
}

func containsWordToken(text, token string) bool {
	idx := 0
	for {
		pos := strings.Index(text[idx:], token)
		if pos < 0 {
			return false
		}
		abs := idx + pos
		beforeOK := abs == 0
		if !beforeOK {
			r, _ := utf8.DecodeLastRuneInString(text[:abs])
			beforeOK = unicode.IsSpace(r)
		}
		afterIdx := abs + len(token)
		afterOK := afterIdx == len(text)
		if !afterOK {
			r, _ := utf8.DecodeRuneInString(text[afterIdx:])
			afterOK = unicode.IsSpace(r) || strings.ContainsRune(",.;:!?。，；：！？)", r)
		}
		if beforeOK && afterOK {
			return true
		}
		idx = abs + len(token)
	}
}
