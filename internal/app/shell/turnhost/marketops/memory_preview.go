// memory_preview.go 实现记忆文件有界只读预读与 MEMORY.md 整理提示词拼接辅助。
package marketops

import (
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"
)

// MaxMemoryPreviewBytes 限制记忆预览单次从磁盘读取的最大字节数。
const MaxMemoryPreviewBytes int64 = 512 * 1024

// ReadBoundedMemoryPreview 以 maxBytes 上限只读加载记忆预览文本，超限时按 UTF-8 字符边界截断并附加提示。
func ReadBoundedMemoryPreview(path string, maxBytes int64) (string, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", false, err
	}
	defer func() { _ = f.Close() }()
	if maxBytes <= 0 {
		maxBytes = MaxMemoryPreviewBytes
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return "", false, err
	}
	if int64(len(raw)) <= maxBytes {
		return string(raw), false, nil
	}
	cut := raw[:maxBytes]
	for len(cut) > 0 && !utf8.Valid(cut) {
		cut = cut[:len(cut)-1]
	}
	notice := fmt.Sprintf("\n\n[… 文件超过 %d KiB，预览已截断；请使用「在系统中打开」查看完整内容 …]", maxBytes/1024)
	return string(cut) + notice, true, nil
}

// BuildMemorySummarizePrompts 构造 MEMORY.md 增量整理使用的系统提示词与用户提示词。
func BuildMemorySummarizePrompts(existingMemory, learnedMemory, transcripts string) (sysPrompt, userPrompt string) {
	sysPrompt = "你是项目长期记忆整理助手。请根据近期会话对话材料，增量更新项目的 MEMORY.md。\n要求：\n1. 只保留稳定、可复用的项目架构约定、关键命令、依赖偏好与踩坑结论；\n2. 不要重复已记录在 learned.md 中的条目；\n3. 严禁输出任何密钥、Token、密码或本机绝对路径；\n4. 直接输出整理后的 Markdown 正文，不要包裹代码块围栏。"
	var b strings.Builder
	if strings.TrimSpace(existingMemory) != "" {
		b.WriteString("<existing_memory>\n" + existingMemory + "\n</existing_memory>\n\n")
	}
	if strings.TrimSpace(learnedMemory) != "" {
		b.WriteString("<learned_memory>\n" + learnedMemory + "\n</learned_memory>\n\n")
	}
	b.WriteString("<recent_transcripts>\n" + transcripts + "\n</recent_transcripts>\n")
	return sysPrompt, b.String()
}
