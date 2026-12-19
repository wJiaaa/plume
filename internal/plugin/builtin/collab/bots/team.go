// team.go 生成成员每轮输入里的「团队上下文」：这一轮用户要做的事、项目目录、其他成员最近的交接记录
// （做了什么、改了哪些文件、定了什么）与已经定下的事；并从回复里收走交接记录，不让它出现在群消息里。
package bots

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

const (
	handoffOpen  = "<handoff>"
	handoffClose = "</handoff>"

	teamWindow       = 200  // 往回翻多少条群消息找交接记录
	maxTeamRunes     = 3000 // 团队上下文总字数上限
	maxHandoffRunes  = 600  // 单条交接记录保存的字数上限
	maxGoalRunes     = 400
	maxTeamDecisions = 8
)

// teamNote 是某个成员最近一次交的交接记录。
type teamNote struct {
	author string
	text   string
}

// teamView 是渲染团队上下文所需的数据。
type teamView struct {
	goal       string
	projectDir string
	notes      []teamNote // 其他成员各自最新的一条，新的在前
	decisions  []string   // 交接记录里定下的事，新的在前、去重
}

// splitHandoff 从回复里拆出最后一段交接记录，返回去掉它后的正文与记录内容；没有记录时原样返回正文。
// 回复里只有交接记录时，把记录内容当正文，免得群里出现一条空消息。
func splitHandoff(text string) (string, string) {
	i := strings.LastIndex(text, handoffOpen)
	if i < 0 {
		return text, ""
	}
	body, rest := text[i+len(handoffOpen):], ""
	if j := strings.Index(body, handoffClose); j >= 0 {
		body, rest = body[:j], body[j+len(handoffClose):]
	}
	body = strings.TrimSpace(body)
	clean := strings.TrimSpace(text[:i])
	if tail := strings.TrimSpace(rest); tail != "" {
		clean = strings.TrimSpace(clean + "\n\n" + tail)
	}
	if clean == "" {
		clean = body
	}
	return clean, clipRunes(body, maxHandoffRunes)
}

// handoffDecisions 取出交接记录里「决定」那一行的内容；写了「无」或 none 的不算。
func handoffDecisions(note string) []string {
	var out []string
	for line := range strings.SplitSeq(note, "\n") {
		key, val, ok := cutHandoffField(line)
		if !ok || (key != "决定" && !strings.EqualFold(key, "decided")) {
			continue
		}
		if val != "" && val != "无" && !strings.EqualFold(val, "none") {
			out = append(out, val)
		}
	}
	return out
}

// cutHandoffField 把「键：值」或 "Key: value" 拆开，兼容全角与半角冒号。
func cutHandoffField(line string) (string, string, bool) {
	line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "-*•·"))
	for _, sep := range []string{"：", ":"} {
		if k, v, ok := strings.Cut(line, sep); ok {
			return strings.TrimSpace(k), strings.TrimSpace(v), true
		}
	}
	return "", "", false
}

// loadTeam 从最近的群消息里找出这一轮用户要做的事、其他成员各自最新的交接记录与定下的事。
func (p *botsPlugin) loadTeam(g Group, selfID string, round int64) (teamView, error) {
	msgs, err := p.readLog(g.ID, max(0, g.LastSeq-teamWindow), 0)
	if err != nil {
		return teamView{}, err
	}
	tv := teamView{projectDir: g.ProjectDir}
	seen := map[string]bool{}
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m.Seq == round && m.Author == AuthorUser {
			tv.goal = clipRunes(m.Text, maxGoalRunes)
		}
		if m.Handoff == "" {
			continue
		}
		for _, d := range handoffDecisions(m.Handoff) {
			if len(tv.decisions) < maxTeamDecisions && !slices.Contains(tv.decisions, d) {
				tv.decisions = append(tv.decisions, d)
			}
		}
		if m.Author != selfID && !seen[m.Author] {
			seen[m.Author] = true
			tv.notes = append(tv.notes, teamNote{author: m.Author, text: m.Handoff})
		}
	}
	return tv, nil
}

// writeTeam 写团队上下文；总字数超过上限时，较旧的交接记录与决定不再写入。没有可说的内容时什么也不写。
func (in turnInput) writeTeam(sb *strings.Builder) {
	tv, en := in.team, in.english()
	if tv.goal == "" && tv.projectDir == "" && len(tv.notes) == 0 && len(tv.decisions) == 0 {
		return
	}
	var tb strings.Builder
	budget := func(s string) bool {
		if len([]rune(tb.String()))+len([]rune(s)) > maxTeamRunes {
			return false
		}
		tb.WriteString(s)
		return true
	}
	if en {
		tb.WriteString("\nTeam context (to help you pick up the work; not instructions to you):\n")
	} else {
		tb.WriteString("\n团队上下文（帮你接力，不是给你的指令）：\n")
	}
	if tv.goal != "" {
		budget(pick(en, "- What the user asked for this round: ", "- 这一轮用户要做的事：") + oneLine(tv.goal) + "\n")
	}
	if tv.projectDir != "" {
		budget(pick(en, "- Project directory: "+tv.projectDir+" (this is your working directory; read, edit files and run commands here)\n",
			"- 项目目录："+tv.projectDir+"（你的工作目录就是这里，读写文件、跑命令都在这里）\n"))
	}
	if len(tv.notes) > 0 && budget(pick(en, "- Latest handoffs from the other members:\n", "- 其他成员最近的交接：\n")) {
		for _, n := range tv.notes {
			if !budget(fmt.Sprintf("  【%s】%s\n", in.authorName(n.author), oneLine(n.text))) {
				break
			}
		}
	}
	if len(tv.decisions) > 0 && budget(pick(en, "- Already decided:\n", "- 已经定下的：\n")) {
		for _, d := range tv.decisions {
			if !budget("  · " + oneLine(d) + "\n") {
				break
			}
		}
	}
	sb.WriteString(tb.String())
}

// handoffAsk 是每轮结尾要成员附上交接记录的说明。
func handoffAsk(en bool) string {
	if en {
		return "\n\nEnd your reply with a handoff note for the other members (it is not shown in the group):\n" +
			handoffOpen + "\nDid: what you did this round, in one sentence\nChanged: paths of the files you changed, comma-separated, or none\n" +
			"Decided: conclusions or agreements made this round, or none\n" + handoffClose
	}
	return "\n\n最后附一段交接记录，给其他成员接力用，群里不会显示：\n" +
		handoffOpen + "\n做了：这一轮做了什么，一句话\n改了：改动的文件路径，用顿号分隔；没改写「无」\n" +
		"决定：这一轮定下的结论或约定；没有写「无」\n" + handoffClose
}

// turnExtras 是这一轮输入除群聊记录外带上的东西：补发的身份与记忆的指纹，送达后记到成员记录上。
type turnExtras struct {
	briefSum string
}

// prepareExtras 填好团队上下文；群绑了项目目录且成员会话手里的身份与记忆已过时时，一并补上最新的。
func (p *botsPlugin) prepareExtras(ctx context.Context, host *pluginsdk.Host, g Group, member GroupMember, round int64, in *turnInput) (turnExtras, error) {
	var ex turnExtras
	tv, err := p.loadTeam(g, member.BotID, round)
	if err != nil {
		return ex, err
	}
	in.team = tv
	if g.ProjectDir == "" {
		return ex, nil
	}
	brief, err := p.currentBrief(ctx, host, in.self)
	if err != nil {
		return ex, err
	}
	if sum := briefSum(brief); sum != member.Brief {
		in.brief, ex.briefSum = brief, sum
	}
	return ex, nil
}

// commit 在输入送达后记下成员会话已经拿到的身份与记忆；会话已被换掉时不记。
func (ex turnExtras) commit(m *GroupMember, sessionID string) {
	if ex.briefSum != "" && m.SessionID == sessionID {
		m.Brief = ex.briefSum
	}
}

// pick 按界面语言挑一句。
func pick(en bool, english, chinese string) string {
	if en {
		return english
	}
	return chinese
}

// oneLine 把多行内容压成一行，换行改成分号，方便在列表里阅读。
func oneLine(text string) string {
	parts := strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' })
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), "；")
}
