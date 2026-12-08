// engine_context.go 负责外部插件执行引擎的通用回合上下文装配：
// 只读门控汇总、沙箱安全图片媒体引用解析、系统提示词增量（自定义指令/语气/钩子/Plan）与 fork/切换交接摘要。
package turnctl

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	shellbuiltin "plume/internal/app/shell/builtin"
	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

const (
	maxEngineSystemPromptAppendBytes = 60 * 1024
	maxEngineBriefingBytes           = 64 * 1024
	maxEngineBriefingEntryBytes      = 2048
	maxEngineBriefingEntries         = 40
)

var engineToneDirectives = map[prompt.Tone]string{
	prompt.ToneProfessional: "Tone and Style: Maintain a neutral, professional, matter-of-fact engineering tone.",
	prompt.ToneConcise:      "Tone and Style: Be extremely concise, direct, and terse. Skip unnecessary conversational filler and focus purely on action and code.",
	prompt.ToneCandid:       "Tone and Style: Be candid, pragmatic, and clear. Directly point out code flaws and architectural risks without sugarcoating.",
	prompt.ToneHumorous:     "Tone and Style: Be witty and subtly humorous while solving complex engineering problems effectively.",
}

// resolveEffectiveTurnReadOnly 汇总计划模式继承态与全部插件钩子声明的会话级只读约束（如只读子智能体角色），
// 只要任一来源要求只读即返回 true，确保审批包装、外部引擎与宿主工具上下文均强制收口为只读。
func resolveEffectiveTurnReadOnly(ctx context.Context, store *session.Store, turnAgent *agent.Kernel, sessionID string, baseReadOnly bool) bool {
	if workflow.EffectiveReadOnly(ctx, store, sessionID, baseReadOnly) {
		return true
	}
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

// resolveEngineEffectiveReadOnly 汇总外部引擎回合的有效只读态。
func resolveEngineEffectiveReadOnly(ctx context.Context, store *session.Store, turnAgent *agent.Kernel, req agent.TurnRequest) bool {
	return resolveEffectiveTurnReadOnly(ctx, store, turnAgent, req.SessionID, req.Prompt.ReadOnly)
}

// buildEngineSystemPromptAppend 按固定顺序收集外部引擎应遵循的宿主上下文增量：
// 自定义指令 -> 非默认语气 -> 活跃 SessionPromptHook 静态/动态段（含子智能体角色人设与派生汇报协议）-> 顶层 Plan 规划指引。
// 刻意不拼接面向裸模型的 8 段内置工具手册，避免污染或覆盖外部引擎自带系统提示词。
func buildEngineSystemPromptAppend(turnAgent *agent.Kernel, req agent.TurnRequest, effReadOnly bool) string {
	var parts []string
	if custom := strings.TrimSpace(req.Prompt.CustomInstructions); custom != "" {
		parts = append(parts, "<global_user_instructions>\nUser's personal instructions:\n"+custom+"\n</global_user_instructions>")
	}
	if tone := req.Prompt.Tone; tone != "" && tone != prompt.ToneFriendly {
		if directive, ok := engineToneDirectives[tone]; ok {
			parts = append(parts, directive)
		}
	}

	isTopLevel := !req.Prompt.IsSubsession && !req.Prompt.IsSidechat
	if turnAgent != nil && turnAgent.Registry() != nil {
		hooks := turnAgent.Registry().Hooks()
		for _, h := range hooks {
			if h.SystemPrompt == nil {
				continue
			}
			if text := strings.TrimSpace(h.SystemPrompt(req.Scope.CWD, req.Scope.ExtraRoots)); text != "" {
				parts = append(parts, text)
			}
		}
		pctx := agent.PromptHookContext{
			SessionID:  req.SessionID,
			CWD:        req.Scope.CWD,
			ParentID:   req.Prompt.ParentID,
			IsChild:    req.Prompt.IsSubsession || strings.TrimSpace(req.Prompt.ParentID) != "",
			ExtraRoots: slices.Clone(req.Scope.ExtraRoots),
		}
		for _, h := range hooks {
			if h.PromptHook == nil {
				continue
			}
			for _, sec := range h.PromptHook.StaticPromptSections(pctx) {
				if text := strings.TrimSpace(sec.Text); text != "" {
					parts = append(parts, text)
				}
			}
		}
		for _, h := range hooks {
			if h.PromptHook == nil {
				continue
			}
			for _, sec := range h.PromptHook.DynamicPromptSections(pctx) {
				if text := strings.TrimSpace(sec.Text); text != "" {
					parts = append(parts, text)
				}
			}
		}
	}

	if effReadOnly && isTopLevel {
		plansDir := ""
		if sdir := strings.TrimSpace(req.Prompt.ScratchDir); sdir != "" {
			plansDir = sdir + "/plans"
		}
		if planText := strings.TrimSpace(workflow.PlanSectionPrompt(plansDir)); planText != "" {
			parts = append(parts, planText)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return truncateUTF8ByBytes(strings.Join(parts, "\n\n"), maxEngineSystemPromptAppendBytes, "\n...[truncated]")
}

// buildEngineBriefing 从既有 SQLite 历史消息尾部反向采样，生成严格受 maxBytes 预算约束的紧凑交接摘要，
// 供 fork 派生会话或中途切入外部引擎的首轮衔接前文；无历史消息时返回空字符串且零开销。
func buildEngineBriefing(prior []llm.Message, maxBytes int) string {
	if len(prior) == 0 {
		return ""
	}
	if maxBytes <= 0 {
		maxBytes = maxEngineBriefingBytes
	}
	const (
		header = "<conversation_handoff_briefing>\nPrior conversation context carried into this session (oldest to newest excerpt):\n"
		footer = "\n</conversation_handoff_briefing>"
	)
	budget := maxBytes - len(header) - len(footer)
	if budget <= 64 {
		return ""
	}

	selected := make([]string, 0, min(len(prior), maxEngineBriefingEntries))
	used := 0
	for i := len(prior) - 1; i >= 0 && len(selected) < maxEngineBriefingEntries; i-- {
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
				line = truncateUTF8ByBytes(line, budget, "…")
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
	maxBody := maxEngineBriefingEntryBytes - len(prefix)
	var toolNote string
	if len(toolNames) > 0 {
		toolNote = "[Tools: " + strings.Join(toolNames, ", ") + "]"
		if len(toolNote) > maxBody {
			toolNote = truncateUTF8ByBytes(toolNote, maxBody, "…")
		}
	}
	var body string
	switch {
	case text == "":
		body = toolNote
	case toolNote == "":
		body = truncateUTF8ByBytes(text, maxBody, "…")
	default:
		textBudget := maxBody - len(toolNote) - 1
		if textBudget <= 0 {
			body = toolNote
		} else {
			body = truncateUTF8ByBytes(text, textBudget, "…") + " " + toolNote
		}
	}
	return prefix + body
}

func truncateUTF8ByBytes(s string, maxBytes int, suffix string) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	limit := maxBytes - len(suffix)
	if limit <= 0 {
		limit = maxBytes
		suffix = ""
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + suffix
}

// resolveEngineMediaRefs 将本轮图片与文件附件统一解析为外部引擎媒体引用：
// - 位于 session-media 的相对文件名补全为绝对 URI（供非沙箱或路径透传引擎使用），同时附带 `media://_session/<file>` 供严格 OS 沙箱引擎经 `media.rw` 读取；
// - 绝对路径位于 mediaDir 根目录内的文件同样附带只读 `media://_session/<file>`。
func resolveEngineMediaRefs(mediaDir string, atts []llm.Content, refs []llm.FileAttachment) []EngineMediaRef {
	if len(atts) == 0 && len(refs) == 0 {
		return nil
	}
	cleanMediaDir := strings.TrimSpace(mediaDir)
	if cleanMediaDir != "" {
		cleanMediaDir = filepath.Clean(cleanMediaDir)
	}
	seen := make(map[string]bool, len(atts)+len(refs))
	out := make([]EngineMediaRef, 0, len(atts)+len(refs))
	for _, a := range atts {
		uri, mediaURI := resolveAttachmentPaths(cleanMediaDir, strings.TrimSpace(a.Path), strings.TrimSpace(a.SourcePath))
		key := cmp.Or(mediaURI, uri)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, EngineMediaRef{Ref: uri, MediaURI: mediaURI, MIME: a.MediaType, Filename: a.Name})
	}
	for _, f := range refs {
		uri, mediaURI := resolveAttachmentPaths(cleanMediaDir, strings.TrimSpace(f.Path), "")
		key := cmp.Or(mediaURI, uri)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, EngineMediaRef{Ref: uri, MediaURI: mediaURI, MIME: f.MediaType, Filename: cmp.Or(f.Name, f.Label)})
	}
	return out
}

func resolveAttachmentPaths(mediaDir, rawPath, srcPath string) (uri, mediaURI string) {
	if rawPath != "" {
		if isBareSessionMediaFile(rawPath) {
			mediaURI = "media://" + sessionops.SessionAttachmentMediaNamespace + "/" + rawPath
			if mediaDir != "" {
				uri = filepath.Join(mediaDir, rawPath)
			} else {
				uri = cmp.Or(srcPath, rawPath)
			}
			return uri, mediaURI
		}
		uri = rawPath
		if mediaDir != "" && filepath.IsAbs(rawPath) {
			clean := filepath.Clean(rawPath)
			if filepath.Dir(clean) == mediaDir && isBareSessionMediaFile(filepath.Base(clean)) {
				mediaURI = "media://" + sessionops.SessionAttachmentMediaNamespace + "/" + filepath.Base(clean)
			}
		}
		return uri, mediaURI
	}
	if srcPath != "" {
		return srcPath, ""
	}
	return "", ""
}

func isBareSessionMediaFile(name string) bool {
	if name == "" || name == "." || name == ".." || filepath.IsAbs(name) {
		return false
	}
	if strings.ContainsAny(name, `/\`) {
		return false
	}
	return filepath.Base(name) == name
}

func trimContinueDuplicateUserMsg(prior []llm.Message, req agent.TurnRequest) []llm.Message {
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

func bindEngineTurnMCP(runner EngineRunner, req agent.TurnRequest, turnID string, effReadOnly bool, tc *agent.ToolContext) ([]EngineMCPServer, func()) {
	noop := func() {}
	bridge, ok := runner.(EngineMCPBridge)
	if !ok || strings.TrimSpace(req.SessionID) == "" {
		return nil, noop
	}
	isTopLevel := !req.Prompt.IsSubsession && !req.Prompt.IsSidechat
	srv, hasTools, err := bridge.BindTurnMCPBridge(req.SessionID, turnID, isTopLevel, effReadOnly, tc)
	if err != nil || !hasTools || strings.TrimSpace(srv.URL) == "" {
		return nil, noop
	}
	return []EngineMCPServer{srv}, func() { bridge.UnbindTurnMCPBridge(req.SessionID, turnID) }
}

func isToolResultOnlyMessage(m llm.Message) bool {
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

// appendEngineMCPCollabPrompt 在顶层外部引擎回合绑定了 Plume MCP 桥接时追加简明协作工具路由指引。
func appendEngineMCPCollabPrompt(base string, turnAgent *agent.Kernel, req agent.TurnRequest, effReadOnly, hasMCPBridge bool) string {
	if !hasMCPBridge || req.Prompt.IsSubsession || req.Prompt.IsSidechat || turnAgent == nil || turnAgent.Registry() == nil {
		return base
	}
	reg := turnAgent.Registry()
	taskTool, hasTask := reg.LookupFor(req.SessionID, "task", nil)
	spawnTool, hasSpawn := reg.LookupFor(req.SessionID, "spawn_session", nil)
	if effReadOnly {
		hasTask = hasTask && taskTool != nil && taskTool.ReadOnly()
		hasSpawn = hasSpawn && spawnTool != nil && spawnTool.ReadOnly()
	}
	note := strings.TrimSpace(shellbuiltin.ExternalEngineCollabPrompt(hasTask, hasSpawn))
	if note == "" {
		return base
	}
	if strings.TrimSpace(base) == "" {
		return truncateUTF8ByBytes(note, maxEngineSystemPromptAppendBytes, "\n...[truncated]")
	}
	return truncateUTF8ByBytes(base+"\n\n"+note, maxEngineSystemPromptAppendBytes, "\n...[truncated]")
}
