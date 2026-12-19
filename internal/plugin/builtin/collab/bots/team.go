// team.go 生成成员每轮输入开头的「团队上下文」：这一轮用户要做的事、这次在哪个项目里干活、群里的工作项目、
// 拿不准时的候选项目、每位拍档最近的交接记录（在哪个项目、做了什么、改了哪些文件、开了哪些终端和网页、定了什么）
// 与已经定下的事；并从回复里收走交接记录，不让它出现在群消息里。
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

// teamNote 是某个成员最近一次交的交接记录，project 是那次在哪个项目里干活（空表示它自己的目录），
// changed 是宿主记下的那一轮改动的文件。
type teamNote struct {
	author  string
	project string
	text    string
	changed []string
}

// teamView 是从群消息里找出的团队上下文材料。
type teamView struct {
	goal      string
	notes     []teamNote // 每位成员各自最新的一条，新的在前
	decisions []string   // 交接记录里定下的事，新的在前、去重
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

// handoffWithChanged 把交接记录里自报的「改了」换成宿主记下的改动文件，记录里没有这一行就补上；
// 宿主没记到改动时照旧用自报的。换完按单条交接记录的字数上限截断，文件多也不挤掉其他成员的进展。
func handoffWithChanged(note string, changed []string, en bool) string {
	if len(changed) == 0 {
		return note
	}
	line := pick(en, "Changed: ", "改了：") + strings.Join(changed, pick(en, ", ", "、"))
	lines := strings.Split(note, "\n")
	i := slices.IndexFunc(lines, func(l string) bool {
		key, _, ok := cutHandoffField(l)
		return ok && (key == "改了" || strings.EqualFold(key, "changed"))
	})
	if i >= 0 {
		lines[i] = line
	} else {
		lines = append(lines, line)
	}
	return clipRunes(strings.TrimSpace(strings.Join(lines, "\n")), maxHandoffRunes)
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

// loadTeam 从最近的群消息里找出这一轮用户要做的事、每位成员各自最新的交接记录与定下的事。
func (p *botsPlugin) loadTeam(g Group, round int64) (teamView, error) {
	msgs, err := p.readLog(g.ID, max(0, g.LastSeq-teamWindow), 0)
	if err != nil {
		return teamView{}, err
	}
	var tv teamView
	seen := map[string]bool{}
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m.Seq == round && m.Author == AuthorUser {
			tv.goal = clipRunes(m.Text, maxGoalRunes)
		}
		// 没交交接记录但宿主记到了改动的回复也算进展，免得拍档忘了写记录时别人不知道它动了哪些文件。
		if m.Handoff == "" && len(m.Changed) == 0 {
			continue
		}
		for _, d := range handoffDecisions(m.Handoff) {
			if len(tv.decisions) < maxTeamDecisions && !slices.Contains(tv.decisions, d) {
				tv.decisions = append(tv.decisions, d)
			}
		}
		if !seen[m.Author] {
			seen[m.Author] = true
			tv.notes = append(tv.notes, teamNote{author: m.Author, project: m.Project, text: m.Handoff, changed: m.Changed})
		}
	}
	return tv, nil
}

// writeTeam 写团队上下文；总字数超过上限时，较旧的交接记录与决定不再写入。没有可说的内容时什么也不写。
func (in turnInput) writeTeam(sb *strings.Builder) {
	tv, en, g := in.team, in.english(), in.group
	if tv.goal == "" && in.place.dir == "" && len(g.Projects) == 0 && len(tv.notes) == 0 && len(tv.decisions) == 0 {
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
	if pr, _ := g.project(in.place.dir); in.place.dir != "" && in.worktree != "" {
		budget(fmt.Sprintf(pick(en, "- You are working in project \"%s\" (%s), in your own worktree on branch %s, because another member is "+
			"editing the project directory. Your working directory is this worktree, not the project directory. Before you start, merge "+
			"new commits on the project's current branch into your branch; when you finish, commit your changes to your branch, and "+
			"the group owner will merge it back.\n",
			"- 你这次在项目「%s」（%s）的独立工作树里干活，分支 %s：别的拍档正在项目目录里改。工作目录是这棵工作树，不是项目目录。"+
				"开工前先把项目当前分支上的新提交合进你的分支；干完把改动提交到你的分支，群主会把它合回项目。\n"), pr.Name, pr.Dir, in.worktree))
	} else if in.place.dir != "" {
		budget(fmt.Sprintf(pick(en, "- You are working in project \"%s\": %s (your working directory; read, edit files and run commands here)\n",
			"- 你这次在项目「%s」里干活：%s（工作目录就是这里，读写文件、跑命令都在这里）\n"), pr.Name, pr.Dir))
	} else if len(g.Projects) > 0 {
		budget(pick(en, "- You are working in your own directory this time, not in a project.\n", "- 你这次在自己的目录里，没进项目。\n"))
	}
	if len(g.Projects) > 0 {
		budget(pick(en, "- Work projects of the group: ", "- 群里的工作项目：") + in.projectList(g.Projects) + "\n")
	}
	if len(in.place.candidates) > 0 {
		budget(pick(en, "- This message may refer to these projects: ", "- 这条消息可能指这几个项目：") + in.projectList(in.place.candidates) +
			pick(en, ". Ask the user which one before you start.\n", "。先问用户是哪一个，确认了再动手。\n"))
	}
	if len(tv.notes) > 0 && budget(pick(en, "- Latest progress of each member:\n", "- 各位拍档最近的进展：\n")) {
		for _, n := range tv.notes {
			if !budget(fmt.Sprintf("  【%s】%s%s\n", in.noteAuthor(n.author), in.noteWhere(n.project), oneLine(handoffWithChanged(n.text, n.changed, en)))) {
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

// mergeAsk 是群主合回任务的说明：把 trigger 这条回复所在工作树的分支合回项目；不是合回任务时为空。
func (in turnInput) mergeAsk() string {
	branch := in.trigger.Worktree
	if !in.merge || branch == "" {
		return ""
	}
	en := in.english()
	pr, _ := in.group.project(in.trigger.Project)
	return fmt.Sprintf(pick(en, "\n\nMerge-back task: %s finished work in a separate worktree of project \"%s\"; the changes are on branch %s. First make "+
		"sure everything in that worktree is committed (find it with git worktree list; commit there what is not), then merge the "+
		"branch into the current branch in the project directory (%s). If there are conflicts, say in the group which files conflict "+
		"and how you plan to resolve them; when the merge is done, say so in the group too.",
		"\n\n合回任务：%s 在项目「%s」的独立工作树里干完了，改动在分支 %s 上。先确认那棵工作树里的改动都已提交（用 git worktree list "+
			"找到它，没提交的在那边提交），再在项目目录（%s）里把这个分支合进当前分支。有冲突就在群里说明冲突在哪些文件、打算怎么处理；"+
			"合好了也在群里说一声。"), in.noteAuthor(in.trigger.Author), pr.Name, branch, pr.Dir)
}

// projectList 把项目写成「名字（目录）」并用顿号或逗号连起来。
func (in turnInput) projectList(list []GroupProject) string {
	en := in.english()
	parts := make([]string, 0, len(list))
	for _, pr := range list {
		parts = append(parts, fmt.Sprintf(pick(en, "%s (%s)", "%s（%s）"), pr.Name, pr.Dir))
	}
	return strings.Join(parts, pick(en, ", ", "、"))
}

func (in turnInput) noteAuthor(author string) string {
	if author == in.self.ID {
		return pick(in.english(), "you", "你自己")
	}
	return in.authorName(author)
}

// noteWhere 写交接记录是在哪干的活：项目写名字，拍档自己的目录另说。
func (in turnInput) noteWhere(dir string) string {
	if dir == "" {
		return pick(in.english(), "in own directory: ", "在自己的目录：")
	}
	pr, _ := in.group.project(dir)
	return fmt.Sprintf(pick(in.english(), "in \"%s\": ", "在「%s」："), pr.Name)
}

// handoffAsk 是每轮结尾要成员附上交接记录的说明。
func handoffAsk(en bool) string {
	if en {
		return "\n\nEnd your reply with a handoff note for the other members (it is not shown in the group):\n" +
			handoffOpen + "\nDid: what you did this round, in one sentence\nChanged: paths of the files you changed, comma-separated, or none\n" +
			"Terminals: terminals or commands you left running, or none\nPages: web pages you opened, or none\n" +
			"Decided: conclusions or agreements made this round, or none\n" + handoffClose
	}
	return "\n\n最后附一段交接记录，给其他成员接力用，群里不会显示：\n" +
		handoffOpen + "\n做了：这一轮做了什么，一句话\n改了：改动的文件路径，用顿号分隔；没改写「无」\n" +
		"终端：开着的终端或还在跑的命令；没有写「无」\n网页：打开过的网页地址；没有写「无」\n" +
		"决定：这一轮定下的结论或约定；没有写「无」\n" + handoffClose
}

// turnExtras 是这一轮输入除群聊记录外带上的东西：补发的身份说明的指纹，送达后记到会话上。
type turnExtras struct {
	briefSum string
}

// prepareExtras 填好团队上下文与这次干活的位置；在项目会话里且它手里的身份说明已过时时，一并补上最新的。
func (p *botsPlugin) prepareExtras(ctx context.Context, host *pluginsdk.Host, g Group, seat MemberSession, job *ReplyJob, in *turnInput) (turnExtras, error) {
	var ex turnExtras
	tv, err := p.loadTeam(g, job.Round)
	if err != nil {
		return ex, err
	}
	in.team, in.place = tv, jobPlace{dir: job.Project, candidates: job.candidates}
	in.worktree, in.merge = seat.Worktree, job.merge
	if job.Project == "" {
		return ex, nil
	}
	brief, err := p.currentBrief(ctx, host, in.self)
	if err != nil {
		return ex, err
	}
	if sum := briefSum(brief); sum != seat.Brief {
		in.brief, ex.briefSum = brief, sum
	}
	return ex, nil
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
