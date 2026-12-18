// records.go 定义智能体记录、字段校验规范化与插件 KV 读写。
package bots

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

const (
	// RecordsKVKey 为智能体记录在插件 KV 中的持久键名。
	RecordsKVKey = "bots.records.v1"

	// PermissionFollow 表示跟随全局权限设置（不写 permissionMode）。
	PermissionFollow = ""
	// PermissionAuto 对应「帮我批准」。
	PermissionAuto = "auto"
	// PermissionAsk 对应「请求批准」。
	PermissionAsk = "ask"

	maxNameRunes         = 40
	maxDescriptionRunes  = 120
	maxInstructionsRunes = 20000
	maxAvatarLen         = 32
	maxModelLen          = 256
)

// Bot 是单个智能体的持久记录。
type Bot struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Avatar       string `json:"avatar"`
	Description  string `json:"description,omitempty"`
	Instructions string `json:"instructions,omitempty"`
	Permission   string `json:"permission,omitempty"`
	// Model 是它用的模型（宿主里的模型 ID），私聊和群聊都用它；新建时必填，更新前建的旧记录可能为空。
	Model string `json:"model,omitempty"`
	// MemoryOff 为 true 表示用户关掉了它的记忆：不再记新的事，也不把记得的事写进指令。
	MemoryOff bool `json:"memoryOff,omitempty"`
	// Pinned 在左栏置顶；Muted 有新回复也不加粗提醒。两者只影响「智能体」左栏。
	Pinned    bool   `json:"pinned,omitempty"`
	Muted     bool   `json:"muted,omitempty"`
	SessionID string `json:"sessionId"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
}

type recordsDoc struct {
	Bots []Bot `json:"bots"`
}

// botFields 汇总可由界面修改的字段；指针为 nil 表示本次不修改该字段。
type botFields struct {
	Name         *string `json:"name,omitempty"`
	Avatar       *string `json:"avatar,omitempty"`
	Description  *string `json:"description,omitempty"`
	Instructions *string `json:"instructions,omitempty"`
	Permission   *string `json:"permission,omitempty"`
	Model        *string `json:"model,omitempty"`
	MemoryOff    *bool   `json:"memoryOff,omitempty"`
	Pinned       *bool   `json:"pinned,omitempty"`
	Muted        *bool   `json:"muted,omitempty"`
}

// apply 校验并把非空字段写入 b；任一字段非法时返回参数错误且不修改 b。
func (f botFields) apply(b *Bot) error {
	next := *b
	if f.Name != nil {
		name := singleLine(*f.Name)
		if name == "" {
			return invalid("name is required")
		}
		if utf8.RuneCountInString(name) > maxNameRunes {
			return invalid("name is too long")
		}
		next.Name = name
	}
	if f.Avatar != nil {
		avatar := strings.TrimSpace(*f.Avatar)
		if !validAvatar(avatar) {
			return invalid("invalid avatar")
		}
		next.Avatar = avatar
	}
	if f.Description != nil {
		desc := singleLine(*f.Description)
		if utf8.RuneCountInString(desc) > maxDescriptionRunes {
			return invalid("description is too long")
		}
		next.Description = desc
	}
	if f.Instructions != nil {
		text := strings.TrimSpace(strings.ReplaceAll(*f.Instructions, "\r\n", "\n"))
		if utf8.RuneCountInString(text) > maxInstructionsRunes {
			return invalid("instructions are too long")
		}
		next.Instructions = text
	}
	if f.Permission != nil {
		perm := strings.TrimSpace(*f.Permission)
		if perm != PermissionFollow && perm != PermissionAuto && perm != PermissionAsk {
			return invalid("invalid permission")
		}
		next.Permission = perm
	}
	if f.Model != nil {
		model := strings.TrimSpace(*f.Model)
		if model == "" {
			return invalid("model is required")
		}
		if len(model) > maxModelLen || strings.ContainsFunc(model, unicode.IsControl) {
			return invalid("invalid model")
		}
		next.Model = model
	}
	if f.MemoryOff != nil {
		next.MemoryOff = *f.MemoryOff
	}
	if f.Pinned != nil {
		next.Pinned = *f.Pinned
	}
	if f.Muted != nil {
		next.Muted = *f.Muted
	}
	*b = next
	return nil
}

// singleLine 去掉首尾空白，把换行与其他控制字符折叠为单个空格。
func singleLine(raw string) string {
	var sb strings.Builder
	space := false
	for _, r := range strings.TrimSpace(raw) {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			space = true
			continue
		}
		if space && sb.Len() > 0 {
			sb.WriteByte(' ')
		}
		space = false
		sb.WriteRune(r)
	}
	return sb.String()
}

func validAvatar(s string) bool {
	if s == "" || len(s) > maxAvatarLen || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}

func invalid(msg string) error {
	return pluginapi.NewError(pluginapi.CodeInvalidArgument, msg)
}

// newBotID 生成 "b" 加 12 位十六进制的随机标识，同时用作智能体目录名。
func newBotID() (string, error) {
	var buf [6]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return "b" + hex.EncodeToString(buf[:]), nil
}

// validBotID 只接受 newBotID 生成的格式，杜绝把外部输入拼进目录路径。
func validBotID(id string) bool {
	if len(id) != 13 || id[0] != 'b' {
		return false
	}
	_, err := hex.DecodeString(id[1:])
	return err == nil && strings.ToLower(id) == id
}

func (p *botsPlugin) loadRecords(ctx context.Context, host *pluginsdk.Host) ([]Bot, error) {
	raw, found, err := p.kv.get(ctx, host, RecordsKVKey)
	if err != nil {
		return nil, err
	}
	if !found || len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	var doc recordsDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "bot records are corrupted: "+err.Error())
	}
	out := doc.Bots[:0]
	for _, b := range doc.Bots {
		if validBotID(b.ID) {
			out = append(out, b)
		}
	}
	return out, nil
}

func (p *botsPlugin) saveRecords(ctx context.Context, host *pluginsdk.Host, bots []Bot) error {
	if bots == nil {
		bots = []Bot{}
	}
	return p.kv.set(ctx, host, RecordsKVKey, recordsDoc{Bots: bots})
}

func indexOfBot(bots []Bot, id string) int {
	for i := range bots {
		if bots[i].ID == id {
			return i
		}
	}
	return -1
}
