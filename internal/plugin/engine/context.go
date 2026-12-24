// context.go 负责外部引擎回合上下文装配：只读门控、媒体引用、系统提示词增量、工作区脏变更通告与交接摘要。
package engine

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/agent"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

// IsSessionHookReadOnly 报告是否存在声明目标会话永久只读的插件钩子（SessionReadOnly）。
func IsSessionHookReadOnly(turnAgent *agent.Kernel, sessionID string) bool {
	if turnAgent == nil || turnAgent.Registry() == nil || strings.TrimSpace(sessionID) == "" {
		return false
	}
	for _, h := range turnAgent.Registry().Hooks() {
		if h.SessionReadOnly != nil && h.SessionReadOnly(sessionID) {
			return true
		}
	}
	return false
}

// ResolveEffectiveTurnReadOnly 汇总计划模式继承态与全部插件钩子声明的会话级只读约束。
func ResolveEffectiveTurnReadOnly(ctx context.Context, store *session.Store, turnAgent *agent.Kernel, sessionID string, baseReadOnly bool) bool {
	if workflow.EffectiveReadOnly(ctx, store, sessionID, baseReadOnly) {
		return true
	}
	return IsSessionHookReadOnly(turnAgent, sessionID)
}

func filterToolNamesBySet(names []string, allowed map[string]struct{}) []string {
	if len(names) == 0 || len(allowed) == 0 {
		return nil
	}
	out := make([]string, 0, min(len(names), len(allowed)))
	for _, raw := range names {
		if _, ok := allowed[strings.TrimSpace(raw)]; ok {
			out = append(out, raw)
		}
	}
	return out
}

func invokeModelContextHookSafe(
	fn func(context.Context, agent.ModelContextInput) (agent.ModelContextResult, error),
	in agent.ModelContextInput,
) (res agent.ModelContextResult, ok bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
	defer cancel()
	defer func() {
		if recover() != nil {
			res, ok = agent.ModelContextResult{}, false
		}
	}()
	out, err := fn(ctx, in)
	if err != nil {
		return agent.ModelContextResult{}, false
	}
	return out, true
}

// BuildBriefing 从既有历史尾部反向采样，生成严格受 maxBytes 预算约束的紧凑交接摘要。
func BuildBriefing(prior []llm.Message, maxBytes int) string {
	if len(prior) == 0 {
		return ""
	}
	if maxBytes <= 0 {
		maxBytes = MaxBriefingBytes
	}
	const (
		header = "<conversation_handoff_briefing>\nPrior conversation context carried into this session (oldest to newest excerpt):\n"
		footer = "\n</conversation_handoff_briefing>"
	)
	budget := maxBytes - len(header) - len(footer)
	if budget <= 64 {
		return ""
	}

	selected := make([]string, 0, min(len(prior), maxBriefingEntries))
	used := 0
	for i := len(prior) - 1; i >= 0 && len(selected) < maxBriefingEntries; i-- {
		line := formatBriefingEntry(prior[i])
		if line == "" {
			continue
		}
		sep := 0
		if len(selected) > 0 {
			sep = 1
		}
		if used+sep+len(line) > budget {
			if len(selected) == 0 {
				line = TruncateUTF8ByBytes(line, budget, "…")
				selected = append(selected, line)
				used = len(line)
			}
			break
		}
		selected = append(selected, line)
		used += sep + len(line)
	}
	if len(selected) == 0 {
		return ""
	}
	slices.Reverse(selected)
	var b strings.Builder
	b.Grow(len(header) + used + len(footer))
	b.WriteString(header)
	for i, entry := range selected {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(entry)
	}
	b.WriteString(footer)
	return b.String()
}

func formatBriefingEntry(msg llm.Message) string {
	if msg.IsToolResultOnly() {
		return ""
	}
	roleLabel := "User"
	if msg.Role == llm.RoleAssistant {
		roleLabel = "Assistant"
	}
	text := strings.TrimSpace(msg.DisplayText)
	imageCount := 0
	if text == "" {
		var textParts []string
		for _, c := range msg.Content {
			switch c.Type {
			case "text":
				if t := strings.TrimSpace(c.Text); t != "" {
					textParts = append(textParts, t)
				}
			case "image":
				imageCount++
			}
		}
		text = strings.Join(textParts, "\n")
	}
	if text == "" && imageCount > 0 {
		if imageCount == 1 {
			text = "[Image]"
		} else {
			text = fmt.Sprintf("[%d Images]", imageCount)
		}
	}
	var toolNames []string
	seenTools := map[string]bool{}
	for _, c := range msg.Content {
		if c.Type == "tool_use" && c.Name != "" && !seenTools[c.Name] {
			seenTools[c.Name] = true
			toolNames = append(toolNames, c.Name)
		}
	}
	if text == "" && len(toolNames) == 0 {
		return ""
	}
	prefix := fmt.Sprintf("[%s] ", roleLabel)
	maxBody := maxBriefingEntryBytes - len(prefix)
	var toolNote string
	if len(toolNames) > 0 {
		toolNote = "[Tools: " + strings.Join(toolNames, ", ") + "]"
		if len(toolNote) > maxBody {
			toolNote = TruncateUTF8ByBytes(toolNote, maxBody, "…")
		}
	}
	var body string
	switch {
	case text == "":
		body = toolNote
	case toolNote == "":
		body = TruncateUTF8ByBytes(text, maxBody, "…")
	default:
		textBudget := maxBody - len(toolNote) - 1
		if textBudget <= 0 {
			body = toolNote
		} else {
			body = TruncateUTF8ByBytes(text, textBudget, "…") + " " + toolNote
		}
	}
	return prefix + body
}

// ResolveMediaRefs 将本轮图片与文件附件按当前会话作用域解析为标准 pluginapi.MediaRef 列表。
func ResolveMediaRefs(mediaRoot, sessionID string, atts []llm.Content, refs []llm.FileAttachment) []pluginapi.MediaRef {
	if len(atts) == 0 && len(refs) == 0 {
		return nil
	}
	sid := strings.TrimSpace(sessionID)
	cleanMediaRoot := strings.TrimSpace(mediaRoot)
	if cleanMediaRoot != "" {
		cleanMediaRoot = filepath.Clean(cleanMediaRoot)
	}
	seen := make(map[string]bool, len(atts)+len(refs))
	out := make([]pluginapi.MediaRef, 0, len(atts)+len(refs))
	for _, a := range atts {
		uri, mediaURI := resolveAttachmentPaths(cleanMediaRoot, sid, strings.TrimSpace(a.Path), strings.TrimSpace(a.SourcePath))
		key := cmp.Or(mediaURI, uri)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, pluginapi.MediaRef{URI: uri, MediaURI: mediaURI, MimeType: a.MediaType, Alt: a.Name})
	}
	for _, f := range refs {
		uri, mediaURI := resolveAttachmentPaths(cleanMediaRoot, sid, strings.TrimSpace(f.Path), "")
		key := cmp.Or(mediaURI, uri)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, pluginapi.MediaRef{URI: uri, MediaURI: mediaURI, MimeType: f.MediaType, Alt: cmp.Or(f.Name, f.Label)})
	}
	return out
}

func resolveAttachmentPaths(mediaRoot, sessionID, rawPath, srcPath string) (uri, mediaURI string) {
	if rawPath != "" {
		if objectID, ok := llm.ExtractManagedMediaObjectID(mediaRoot, rawPath); ok {
			if sessionID != "" {
				mediaURI = "media://" + sessionID + "/" + objectID
			}
			if filepath.IsAbs(rawPath) {
				uri = filepath.Clean(rawPath)
			} else if mediaRoot != "" {
				uri = filepath.Join(llm.MediaBlobsDir(mediaRoot), objectID)
			} else {
				uri = cmp.Or(srcPath, objectID)
			}
			return uri, mediaURI
		}
		return rawPath, ""
	}
	if srcPath != "" {
		return srcPath, ""
	}
	return "", ""
}

// TrimContinueDuplicateUserMsg 在续跑场景下裁剪尾部与本次续跑文本重复的用户消息。
func TrimContinueDuplicateUserMsg(prior []llm.Message, req agent.TurnRequest) []llm.Message {
	if !req.Continue || len(prior) == 0 {
		return prior
	}
	last := prior[len(prior)-1]
	reqText := strings.TrimSpace(req.Text)
	if last.Role == llm.RoleUser && reqText != "" && strings.TrimSpace(last.Text()) == reqText {
		return prior[:len(prior)-1]
	}
	return prior
}

// UndeliveredContinuePayload 描述点击「继续」时从历史尾部提取的未送达原始用户消息及其之前的前置历史。
type UndeliveredContinuePayload struct {
	Text        string
	DisplayText string
	Attachments []llm.Content
	FileRefs    []llm.FileAttachment
	PriorBefore []llm.Message
}

// ResolveUndeliveredContinuePayload 在空文本续跑（Continue=true 且无新文本与附件）时检查历史尾部：
// 仅当上一轮在引擎未受理前即报错（TurnStop.PreStart=true，或首轮缺少停机元信息且尾部为空 StopError 占位）时，
// 才提取最近一条未推进的用户原文与附件补发，并裁出其之前历史供 Briefing 使用；
// 对于用户中止、静默停滞或已进入重试/执行期的非首轮空回复一律返回 false，交由外部引擎发送核查续跑指令，避免重复用户回合。
func ResolveUndeliveredContinuePayload(prior []llm.Message, prevStop *session.TurnStop) (UndeliveredContinuePayload, bool) {
	if len(prior) == 0 {
		return UndeliveredContinuePayload{}, false
	}
	if prevStop != nil && prevStop.Reason != "" && prevStop.Reason != session.StopReasonError {
		return UndeliveredContinuePayload{}, false
	}
	idx := len(prior) - 1
	for idx >= 0 {
		msg := prior[idx]
		if isEmptyErrorAssistantPlaceholder(msg) {
			idx--
			continue
		}
		break
	}
	if idx < 0 {
		return UndeliveredContinuePayload{}, false
	}
	cand := prior[idx]
	if cand.Role != llm.RoleUser || cand.IsToolResultOnly() {
		return UndeliveredContinuePayload{}, false
	}
	if prevStop != nil {
		if !prevStop.PreStart {
			return UndeliveredContinuePayload{}, false
		}
	} else if idx > 0 || idx == len(prior)-1 {
		// 缺少 TurnStop 元信息时仅对首轮紧跟空 StopError 占位的场景兜底补发，避免误重发已送达的非首轮消息。
		return UndeliveredContinuePayload{}, false
	}
	var (
		textParts []string
		atts      []llm.Content
	)
	for _, block := range cand.Content {
		if block.Type == "text" {
			if block.Text != "" {
				textParts = append(textParts, block.Text)
			}
			continue
		}
		atts = append(atts, block)
	}
	text := strings.Join(textParts, "\n")
	refs := append([]llm.FileAttachment(nil), cand.Attachments...)
	if strings.TrimSpace(text) == "" && len(atts) == 0 && len(refs) == 0 {
		return UndeliveredContinuePayload{}, false
	}
	return UndeliveredContinuePayload{
		Text:        text,
		DisplayText: cand.DisplayText,
		Attachments: atts,
		FileRefs:    refs,
		PriorBefore: prior[:idx],
	}, true
}

func isEmptyErrorAssistantPlaceholder(msg llm.Message) bool {
	if msg.Role != llm.RoleAssistant || len(msg.Content) > 0 || msg.FileChanges != nil {
		return false
	}
	return msg.StopReason == llm.StopError
}

// IsToolResultOnlyMessage 报告消息是否仅包含 tool_result 块。
func IsToolResultOnlyMessage(m llm.Message) bool {
	if len(m.Content) == 0 {
		return false
	}
	for _, c := range m.Content {
		if c.Type != "tool_result" {
			return false
		}
	}
	return true
}
