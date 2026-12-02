// composer_autocomplete_expand.go 在消息发送前捕获快照并异步展开斜杠命令、技能与会话引用。
package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"plume/internal/session"
)

type composerExpandSnapshot struct {
	cwd           string
	dataDir       string
	extKey        string
	extLoaded     bool
	commands      []localCommand
	skills        []localSkill
	sessionTitles map[string]string
	store         *session.Store
}

func (a *app) captureComposerExpandSnapshot(raw string) (composerExpandSnapshot, bool) {
	cwd := a.currentSessionCWD()
	extKey := cwd + "\x00" + a.dataDir
	extLoaded := a.ac.extCacheKey == extKey && !a.ac.extCacheAt.IsZero()
	snap := composerExpandSnapshot{
		cwd:       cwd,
		dataDir:   a.dataDir,
		extKey:    extKey,
		extLoaded: extLoaded,
		commands:  slices.Clone(a.ac.commands),
		skills:    slices.Clone(a.ac.skills),
		store:     a.store,
	}

	trimmed := strings.TrimSpace(raw)
	needsIO := false
	if strings.HasPrefix(trimmed, "/") && trimmed != "/clear" {
		cmdToken := trimmed[1:]
		if idx := strings.IndexFunc(cmdToken, unicode.IsSpace); idx >= 0 {
			cmdToken = cmdToken[:idx]
		}
		if cmdToken != "" {
			if !extLoaded {
				needsIO = true
			} else {
				for _, cmd := range snap.commands {
					if strings.EqualFold(cmd.name, cmdToken) {
						needsIO = true
						break
					}
				}
			}
		}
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

func expandComposerTextWithSnapshot(raw string, snap composerExpandSnapshot) (expanded string, scanned bool, cmds []localCommand, skills []localSkill) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false, nil, nil
	}
	out := raw
	cmds = snap.commands
	skills = snap.skills
	loaded := snap.extLoaded

	ensureExts := func() {
		if loaded {
			return
		}
		cmds = discoverLocalCommands(snap.cwd, snap.dataDir)
		skills = discoverLocalSkills(snap.cwd, snap.dataDir)
		loaded = true
		scanned = true
	}

	// 2. 自定义 /命令 展开。
	if strings.HasPrefix(trimmed, "/") {
		cmdToken := trimmed[1:]
		args := ""
		if idx := strings.IndexFunc(cmdToken, unicode.IsSpace); idx >= 0 {
			args = strings.TrimSpace(cmdToken[idx:])
			cmdToken = cmdToken[:idx]
		}
		if cmdToken != "" {
			ensureExts()
			for _, cmd := range cmds {
				if strings.EqualFold(cmd.name, cmdToken) {
					if rawDoc, err := os.ReadFile(cmd.path); err == nil {
						body := stripMarkdownFrontmatter(string(rawDoc))
						if strings.Contains(body, "$ARGUMENTS") {
							out = strings.ReplaceAll(body, "$ARGUMENTS", args)
						} else if args != "" {
							out = body + "\n\n" + args
						} else {
							out = body
						}
					}
					break
				}
			}
		}
	}

	// 3. $技能引用：附带 SKILL.md 位置供模型读取。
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

	// 4. @session:<id> 历史会话引用：附带会话标题与近期摘要上下文。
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

	return out, scanned, cmds, skills
}

func (a *app) applyScannedLocalExtensions(extKey string, cmds []localCommand, skills []localSkill) {
	if a.ac.extCacheKey != "" && a.ac.extCacheKey != extKey && !a.ac.extCacheAt.IsZero() {
		return
	}
	a.ac.extCacheKey = extKey
	a.ac.extCacheAt = time.Now()
	a.ac.extCacheLoading = false
	a.ac.commands = cmds
	a.ac.skills = skills
}

// expandComposerText 在发送前展开自定义 /命令、附加 $技能路径提示与 @session: 会话摘要提示。
// 若是内建立即动作（如 /clear），返回 handled=true 表示已处理且不发给模型。
func (a *app) expandComposerText(raw string) (expanded string, handled bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}

	// 1. 内建 /clear。
	if trimmed == "/clear" {
		a.openSession("")
		return "", true
	}

	snap, _ := a.captureComposerExpandSnapshot(raw)
	out, scanned, cmds, skills := expandComposerTextWithSnapshot(raw, snap)
	if scanned {
		a.applyScannedLocalExtensions(snap.extKey, cmds, skills)
	}
	return out, false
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
