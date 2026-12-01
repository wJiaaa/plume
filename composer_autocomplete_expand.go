// 消息发送前的 /命令、$技能与 @引用 文本展开处理。
package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"
)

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

	out := raw

	// 2. 自定义 /命令 展开。
	if strings.HasPrefix(trimmed, "/") {
		cmdToken := trimmed[1:]
		args := ""
		if idx := strings.IndexFunc(cmdToken, unicode.IsSpace); idx >= 0 {
			args = strings.TrimSpace(cmdToken[idx:])
			cmdToken = cmdToken[:idx]
		}
		if cmdToken != "" {
			cmds := a.ac.commands
			if len(cmds) == 0 {
				cmds = discoverLocalCommands(a.currentSessionCWD(), a.dataDir)
			}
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
		skills := a.ac.skills
		if len(skills) == 0 {
			skills = discoverLocalSkills(a.currentSessionCWD(), a.dataDir)
		}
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
	if strings.Contains(out, "@session:") {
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
			if summary, ok := a.findSession(sid); ok {
				note := fmt.Sprintf("session://%s（标题：%s）", sid, summary.Title)
				if a.store != nil {
					if msgs, err := a.store.Messages(context.Background(), sid); err == nil && len(msgs) > 0 {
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
		}
		if len(sessNotes) > 0 {
			out += "\n\n<referenced_sessions>\n" + strings.Join(sessNotes, "\n\n") + "\n</referenced_sessions>"
		}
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
