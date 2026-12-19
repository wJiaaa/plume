// timeline.go 在 <拍档根目录>/groups/<群组 ID>.jsonl 里按行追加与读取群消息，并提供列出群消息的 RPC。
// 每行一条 JSON；末行写到一半（崩溃或断电）时读取会跳过它，下一次追加从合法的最大序号继续。
// 同目录下的安排日志（见 journal.go）沿用这里的按行读写。
package bots

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

const (
	groupsDirName = "groups"
	// AuthorUser 是用户在群里发的消息的作者标识。
	AuthorUser = "user"
	// AuthorSystem 是群里系统提示的作者标识，提示内容见 Notice。
	AuthorSystem = "system"
	// NoticeProjectAdded 表示 Project 这个目录刚被自动加进群的工作项目。
	NoticeProjectAdded = "project_added"
	// NoticeProjectSuggest 表示 ReplyTo 那条用户消息只提到了 Project 这个还不在群里的项目，正等用户确认要不要加进来。
	NoticeProjectSuggest = "project_suggest"

	// StatusStopped 表示回复被用户停止，正文是停止前已经写出的部分。
	StatusStopped = "stopped"
	// StatusFailed 表示这一轮没有产生回复。
	StatusFailed = "failed"

	maxMessageRunes  = 40000
	maxLineBytes     = 1 << 20
	maxListedMessage = 400
)

var errGroupGone = errors.New("bots: group was deleted")

// GroupMessage 是群里的一条消息：用户发的、成员的回复，或系统提示。
type GroupMessage struct {
	Seq    int64  `json:"seq"`
	Author string `json:"author"`
	Text   string `json:"text"`
	// Attachments 是用户随消息附上的本机文件绝对路径，成员按路径用工具读取。
	Attachments []string `json:"attachments,omitempty"`
	At          int64    `json:"at"`
	// Round 是这条消息所属那一轮的用户消息序号。
	Round int64 `json:"round,omitempty"`
	// ReplyTo 是这条回复针对的消息序号。
	ReplyTo int64 `json:"replyTo,omitempty"`
	// By 是叫醒这次回复的人：user，或接力时发出 @ 的成员 botId。
	By        string `json:"by,omitempty"`
	StartedAt int64  `json:"startedAt,omitempty"`
	Status    string `json:"status,omitempty"`
	// Reason 是没回复成功的原因（见 Fail* 常量），Error 是出错时脱敏后的原文。
	Reason string `json:"reason,omitempty"`
	Error  string `json:"error,omitempty"`
	// Attempt 是写下这条回复的那次安排（见 journal.go），重启后据此认出哪些回复已经写回群里。
	Attempt string `json:"attempt,omitempty"`
	// Handoff 是成员这条回复结尾交的交接记录（见 team.go）：只进团队上下文，不在群里显示。
	Handoff string `json:"handoff,omitempty"`
	// Project 是这条回复在哪个工作项目里干的活（目录，空表示拍档自己的目录）；系统提示里是提到的项目。
	Project string `json:"project,omitempty"`
	// Notice 是系统提示的种类（见 Notice* 常量），只在 Author 为 AuthorSystem 时有，正文由界面按种类翻译。
	Notice string `json:"notice,omitempty"`
	// Worktree 非空时这条回复是拍档在自己的工作树里干的（别的拍档正占着项目目录），是那棵工作树的分支，由群主合回。
	Worktree string `json:"worktree,omitempty"`
	// Changed 是宿主记下的这一轮改动的文件（不是拍档自报的），团队上下文里的「改了」优先用它。
	Changed []string `json:"changed,omitempty"`
}

// userOnly 判断消息是否只给用户看：等用户确认项目的提示不进拍档和群主的上下文。
func (m GroupMessage) userOnly() bool { return m.Notice == NoticeProjectSuggest }

func logRel(groupID string) string {
	return groupsDirName + "/" + groupID + ".jsonl"
}

// appendLog 追加一条消息并分配序号；序号按文件里已有的最大值续上，进程内缓存避免每次重读。
func (p *botsPlugin) appendLog(groupID string, msg GroupMessage) (GroupMessage, error) {
	if p.homeRoot == "" {
		return GroupMessage{}, errHomeUnavailable()
	}
	if !validGroupID(groupID) {
		return GroupMessage{}, invalid("invalid group id")
	}
	msg.Text = clipRunes(strings.TrimSpace(strings.ReplaceAll(msg.Text, "\r\n", "\n")), maxMessageRunes)
	p.logMu.Lock()
	defer p.logMu.Unlock()
	if p.gone[groupID] {
		return GroupMessage{}, errGroupGone
	}
	r, err := openGroupsDir(p.homeRoot)
	if err != nil {
		return GroupMessage{}, err
	}
	defer r.Close()
	last, ok := p.logSeq[groupID]
	if !ok {
		msgs, err := readLogIn(r, groupID)
		if err != nil {
			return GroupMessage{}, err
		}
		if n := len(msgs); n > 0 {
			last = msgs[n-1].Seq
		}
	}
	msg.Seq = last + 1
	line, err := json.Marshal(msg)
	if err != nil {
		return GroupMessage{}, err
	}
	if err := appendLines(r, logRel(groupID), append(line, '\n')); err != nil {
		delete(p.logSeq, groupID)
		return GroupMessage{}, err
	}
	p.logSeq[groupID] = msg.Seq
	return msg, nil
}

// openGroupsDir 打开拍档根目录，并确保 groups 子目录存在。
func openGroupsDir(home string) (*os.Root, error) {
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, err
	}
	r, err := os.OpenRoot(home)
	if err != nil {
		return nil, err
	}
	if err := r.Mkdir(groupsDirName, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		r.Close()
		return nil, err
	}
	return r, nil
}

// appendLines 把以换行结尾的若干行追加到 rel；上次写到一半的行先单独成行，不吞掉这次写的内容。
func appendLines(r *os.Root, rel string, lines []byte) error {
	f, err := r.OpenFile(rel, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if !endsWithNewline(f) {
		lines = append([]byte{'\n'}, lines...)
	}
	_, werr := f.Write(lines)
	return errors.Join(werr, f.Close())
}

func endsWithNewline(f *os.File) bool {
	fi, err := f.Stat()
	if err != nil || fi.Size() == 0 {
		return true
	}
	var last [1]byte
	if _, err := f.ReadAt(last[:], fi.Size()-1); err != nil {
		return true
	}
	return last[0] == '\n'
}

// readLog 读取群里序号大于 after 的消息，最多返回最近的 limit 条。
func (p *botsPlugin) readLog(groupID string, after int64, limit int) ([]GroupMessage, error) {
	if p.homeRoot == "" || !validGroupID(groupID) {
		return nil, nil
	}
	p.logMu.Lock()
	defer p.logMu.Unlock()
	r, err := os.OpenRoot(p.homeRoot)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer r.Close()
	msgs, err := readLogIn(r, groupID)
	if err != nil {
		return nil, err
	}
	start := len(msgs)
	for start > 0 && msgs[start-1].Seq > after {
		start--
	}
	msgs = msgs[start:]
	if limit > 0 && len(msgs) > limit {
		msgs = msgs[len(msgs)-limit:]
	}
	return msgs, nil
}

// readLogIn 读出整份消息文件，跳过无法解析或序号倒退的行。
func readLogIn(r *os.Root, groupID string) ([]GroupMessage, error) {
	var out []GroupMessage
	err := scanLines(r, logRel(groupID), func(line []byte) {
		var m GroupMessage
		if json.Unmarshal(line, &m) != nil || m.Seq <= 0 {
			return
		}
		if n := len(out); n > 0 && m.Seq <= out[n-1].Seq {
			return
		}
		out = append(out, m)
	})
	return out, err
}

// scanLines 逐行读 rel 里的非空行；文件不存在时什么都不读。
func scanLines(r *os.Root, rel string, each func(line []byte)) error {
	f, err := r.Open(rel)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), maxLineBytes)
	for sc.Scan() {
		if line := bytes.TrimSpace(sc.Bytes()); len(line) > 0 {
			each(line)
		}
	}
	return sc.Err()
}

// removeLog 删除群消息文件与安排日志，并拒绝之后迟到的写入；文件不存在视为成功。
func (p *botsPlugin) removeLog(groupID string) {
	if p.homeRoot == "" || !validGroupID(groupID) {
		return
	}
	p.logMu.Lock()
	defer p.logMu.Unlock()
	if p.gone == nil {
		p.gone = map[string]bool{}
	}
	p.gone[groupID] = true
	delete(p.logSeq, groupID)
	delete(p.plans, groupID)
	r, err := os.OpenRoot(p.homeRoot)
	if err != nil {
		return
	}
	defer r.Close()
	_ = r.Remove(logRel(groupID))
	_ = r.Remove(planRel(groupID))
}

func clipRunes(text string, limit int) string {
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	return string([]rune(text)[:limit])
}

// previewOf 把消息压成左栏用的一行摘要。
func previewOf(text string) string {
	line := singleLine(text)
	if utf8.RuneCountInString(line) > maxPreviewRunes {
		return string([]rune(line)[:maxPreviewRunes]) + "…"
	}
	return line
}

type messagesArgs struct {
	ID    string `json:"id"`
	After int64  `json:"after,omitempty"`
}

// rpcGroupMessages 返回序号大于 after 的群消息，最多最近 400 条。
func (p *botsPlugin) rpcGroupMessages(ctx context.Context, host *pluginsdk.Host, raw json.RawMessage) (map[string][]GroupMessage, error) {
	var in messagesArgs
	if err := decodeArgs(raw, &in); err != nil {
		return nil, err
	}
	g, _, err := p.readGroup(ctx, host, strings.TrimSpace(in.ID))
	if err != nil {
		return nil, err
	}
	msgs, err := p.readLog(g.ID, in.After, maxListedMessage)
	if err != nil {
		return nil, err
	}
	if msgs == nil {
		msgs = []GroupMessage{}
	}
	return map[string][]GroupMessage{"messages": msgs}, nil
}
