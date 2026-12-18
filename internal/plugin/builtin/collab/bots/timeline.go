// timeline.go 在 <智能体根目录>/groups/<群组 ID>.jsonl 里按行追加与读取群消息。
// 每行一条 JSON；末行写到一半（崩溃或断电）时读取会跳过它，下一次追加从合法的最大序号继续。
package bots

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"strings"
	"unicode/utf8"
)

const (
	groupsDirName = "groups"
	// AuthorUser 是用户在群里发的消息的作者标识。
	AuthorUser = "user"

	// StatusStopped 表示回复被用户停止，正文是停止前已经写出的部分。
	StatusStopped = "stopped"
	// StatusFailed 表示这一轮没有产生回复。
	StatusFailed = "failed"

	maxMessageRunes  = 40000
	maxLineBytes     = 1 << 20
	maxListedMessage = 400
)

// GroupMessage 是群里的一条消息：用户发的，或成员的回复。
type GroupMessage struct {
	Seq    int64  `json:"seq"`
	Author string `json:"author"`
	Text   string `json:"text"`
	At     int64  `json:"at"`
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
}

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
	if err := os.MkdirAll(p.homeRoot, 0o700); err != nil {
		return GroupMessage{}, err
	}
	r, err := os.OpenRoot(p.homeRoot)
	if err != nil {
		return GroupMessage{}, err
	}
	defer r.Close()
	if err := r.Mkdir(groupsDirName, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return GroupMessage{}, err
	}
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
	f, err := r.OpenFile(logRel(groupID), os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o600)
	if err != nil {
		return GroupMessage{}, err
	}
	if !endsWithNewline(f) {
		line = append([]byte{'\n'}, line...) // 上次写到一半的行单独成行，不吞掉这一条
	}
	_, werr := f.Write(append(line, '\n'))
	cerr := f.Close()
	if werr != nil || cerr != nil {
		delete(p.logSeq, groupID)
		return GroupMessage{}, errors.Join(werr, cerr)
	}
	p.logSeq[groupID] = msg.Seq
	return msg, nil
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
	f, err := r.Open(logRel(groupID))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []GroupMessage
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), maxLineBytes)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var m GroupMessage
		if json.Unmarshal(line, &m) != nil || m.Seq <= 0 {
			continue
		}
		if n := len(out); n > 0 && m.Seq <= out[n-1].Seq {
			continue
		}
		out = append(out, m)
	}
	return out, sc.Err()
}

// removeLog 删除群消息文件；文件不存在视为成功。
func (p *botsPlugin) removeLog(groupID string) {
	if p.homeRoot == "" || !validGroupID(groupID) {
		return
	}
	p.logMu.Lock()
	defer p.logMu.Unlock()
	delete(p.logSeq, groupID)
	r, err := os.OpenRoot(p.homeRoot)
	if err != nil {
		return
	}
	defer r.Close()
	_ = r.Remove(logRel(groupID))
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
