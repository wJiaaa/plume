// Package llm 调模型：把中立的消息发给服务商、把流式回复变回中立的消息。
//
// 消息的 JSON 字段名沿用旧实现 `packages/core/llm/src/types/message.ts`，以后读写旧会话库时不用再转一层。
// 现在只有纯文本：思考、图片、工具调用等用到时再加。
package llm

// 消息的角色。
const (
	RoleUser      = "user"
	RoleAssistant = "assistant"
)

// 一条回复为什么结束，取值和旧实现的 `stopReason` 一致。
const (
	StopDone    = "stop"
	StopLength  = "length"
	StopAborted = "aborted"
	StopError   = "error"
)

// Content 是消息里的一段内容，现在只有 `type: "text"`。
type Content struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// Usage 是一次回复用掉的 token。
type Usage struct {
	Input      int `json:"input"`
	Output     int `json:"output"`
	CacheRead  int `json:"cacheRead"`
	CacheWrite int `json:"cacheWrite"`
	Total      int `json:"total"`
}

// Message 是会话里的一条消息。助手消息才有 API 到 ErrorMessage 这几个字段。
type Message struct {
	Role    string    `json:"role"`
	Content []Content `json:"content"`
	// Timestamp 是 Unix 毫秒。
	Timestamp int64 `json:"timestamp"`

	API          string `json:"api,omitempty"`
	Provider     string `json:"provider,omitempty"`
	Model        string `json:"model,omitempty"`
	Usage        *Usage `json:"usage,omitempty"`
	StopReason   string `json:"stopReason,omitempty"`
	ErrorMessage string `json:"errorMessage,omitempty"`
}

// Text 把消息里的文本段连起来。
func (m Message) Text() string {
	text := ""
	for _, part := range m.Content {
		if part.Type == "text" {
			text += part.Text
		}
	}
	return text
}
