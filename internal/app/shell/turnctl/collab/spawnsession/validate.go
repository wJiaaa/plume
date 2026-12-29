// validate.go 提供 plume.spawn-session 工具入参校验、短名规范化、提示词拼接、原生工具适配与 JSON Schema。
package spawnsession

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
)

type nativeTool struct {
	def  llm.ToolDefinition
	exec func(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput
}

func newNativeTool(
	name, desc string,
	schema map[string]any,
	exec func(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput,
) agent.Tool {
	return &nativeTool{
		def:  llm.ToolDefinition{Name: name, Description: desc, InputSchema: schema},
		exec: exec,
	}
}

func (t *nativeTool) Definition() llm.ToolDefinition { return t.def }
func (t *nativeTool) ReadOnly() bool                 { return false }
func (t *nativeTool) TopLevelOnly() bool             { return true }
func (t *nativeTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: t.def.Name, Plugin: ModuleID, Builtin: true}
}
func (t *nativeTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	return t.exec(ctx, tc, input)
}

func mustParseSchema(raw string) map[string]any {
	var out map[string]any
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		panic("spawnsession: invalid tool schema: " + err.Error())
	}
	return llm.CanonicalizeSchema(out)
}

func resolveSessionID(ctx context.Context, tc *agent.ToolContext) string {
	if tc != nil && strings.TrimSpace(tc.SessionID) != "" {
		return strings.TrimSpace(tc.SessionID)
	}
	return agent.SessionIDFromContext(ctx)
}

func toolErr(msg string) agent.ToolOutput {
	return agent.ToolOutput{Content: msg, IsError: true}
}

func parseAndValidateSpawnArgs(input json.RawMessage) (spawnToolArgs, *agent.ToolOutput) {
	var in spawnToolArgs
	if err := json.Unmarshal(input, &in); err != nil {
		out := toolErr("invalid spawn_session arguments: " + err.Error())
		return in, &out
	}
	in.Title = strings.TrimSpace(in.Title)
	in.Prompt = strings.TrimSpace(in.Prompt)
	in.Background = strings.TrimSpace(in.Background)
	in.Summary = strings.TrimSpace(in.Summary)
	in.Name = strings.TrimSpace(in.Name)
	in.Model = strings.TrimSpace(in.Model)
	in.ProposalID = strings.TrimSpace(in.ProposalID)
	eff, errOut := validateEffort(in.ThinkingEffort)
	if errOut != nil {
		return in, errOut
	}
	in.ThinkingEffort = eff
	if in.Context == "" {
		in.Context = ContextFresh
	}
	if in.Context != ContextFresh && in.Context != ContextFork {
		out := toolErr(`context must be "fresh" or "fork".`)
		return in, &out
	}
	if in.Name != "" && !IsValidSpawnName(in.Name) {
		out := toolErr("name must be lowercase letters, digits and hyphens, at most 24 characters.")
		return in, &out
	}
	if errOut := validateSpawnLengths(in); errOut != nil {
		return in, errOut
	}
	if in.Initiation != InitiationOffer && in.Initiation != InitiationUserAsked && in.Initiation != InitiationOwnInitiative {
		out := toolErr(`initiation must be "offer", "user_asked" or "own_initiative".`)
		return in, &out
	}
	return in, nil
}

type handOffToolArgs struct {
	Title          string `json:"title"`
	Plan           string `json:"plan,omitempty"`
	Prompt         string `json:"prompt,omitempty"`
	Name           string `json:"name,omitempty"`
	UseWorktree    bool   `json:"use_worktree,omitempty"`
	Model          string `json:"model,omitempty"`
	ThinkingEffort string `json:"thinking_effort,omitempty"`
}

func parseAndValidateHandOffArgs(input json.RawMessage) (handOffToolArgs, string, string, *agent.ToolOutput) {
	var in handOffToolArgs
	if err := json.Unmarshal(input, &in); err != nil {
		out := toolErr("invalid hand_off_to_session arguments: " + err.Error())
		return in, "", "", &out
	}
	in.Title = strings.TrimSpace(in.Title)
	in.Name = strings.TrimSpace(in.Name)
	in.Model = strings.TrimSpace(in.Model)
	plan := cmp.Or(strings.TrimSpace(in.Plan), strings.TrimSpace(in.Prompt))
	effort, errOut := validateEffort(in.ThinkingEffort)
	if errOut != nil {
		return in, "", "", errOut
	}
	if in.Title == "" || plan == "" {
		out := toolErr("title and plan are required and must be non-empty text.")
		return in, "", "", &out
	}
	if bad := checkMaxLen("title", in.Title, TitleMax); bad != nil {
		return in, "", "", bad
	}
	if bad := checkMaxLen("plan", plan, PromptMax); bad != nil {
		return in, "", "", bad
	}
	if bad := checkMaxLen("model", in.Model, ModelMax); bad != nil {
		return in, "", "", bad
	}
	if in.Name != "" && !IsValidSpawnName(in.Name) {
		out := toolErr("name must be lowercase letters, digits and hyphens, at most 24 characters.")
		return in, "", "", &out
	}
	return in, plan, effort, nil
}

func checkMaxLen(name, val string, maxLen int) *agent.ToolOutput {
	if n := utf8.RuneCountInString(val); n > maxLen {
		out := toolErr(fmt.Sprintf("%s is %d characters; keep it to %d.", name, n, maxLen))
		return &out
	}
	return nil
}

func validateSpawnLengths(in spawnToolArgs) *agent.ToolOutput {
	return cmp.Or(
		checkMaxLen("title", in.Title, TitleMax),
		checkMaxLen("summary", in.Summary, SummaryMax),
		checkMaxLen("prompt", in.Prompt, PromptMax),
		checkMaxLen("background", in.Background, PromptMax),
		checkMaxLen("model", in.Model, ModelMax),
	)
}

func validateEffort(raw string) (string, *agent.ToolOutput) {
	v := normalizeEffort(raw)
	switch v {
	case "", "off", "minimal", "low", "medium", "high", "xhigh", "max", "ultra":
		return v, nil
	default:
		out := toolErr(`thinking_effort must be one of "off", "minimal", "low", "medium", "high", "xhigh", "max", or "ultra".`)
		return "", &out
	}
}

func validateSpawnBriefing(in spawnToolArgs, requireSummary bool) *agent.ToolOutput {
	if in.Prompt == "" {
		out := toolErr("prompt is required and must be non-empty text.")
		return &out
	}
	if requireSummary && in.Summary == "" {
		out := toolErr("summary is required and must be non-empty text.")
		return &out
	}
	if in.Context != ContextFork {
		if in.Background == "" {
			out := toolErr(`background is required with context "fresh": the goal, decisions and constraints so far, and where this piece fits.`)
			return &out
		}
		if utf8.RuneCountInString(in.Background) < BackgroundMin {
			out := toolErr(fmt.Sprintf("background is too short to act on; give at least %d characters of context.", BackgroundMin))
			return &out
		}
	}
	return nil
}

func resolveProposalOverrides(prop proposalRecord, in spawnToolArgs) launchOverrides {
	model := prop.Model
	effort := prop.ThinkingEffort
	useWT := prop.UseWorktree
	if !prop.ModelExplicit && model == "" {
		model = in.Model
	}
	if !prop.EffortExplicit && effort == "" {
		effort = in.ThinkingEffort
	}
	if !prop.WorktreeExplicit && !useWT {
		useWT = in.UseWorktree
	}
	return launchOverrides{model: model, effort: effort, useWT: useWT}
}

func buildApprovedProposalPrompt(prop proposalRecord) string {
	switch {
	case prop.Context == string(ContextFork):
		return cmp.Or(prop.Prompt, prop.Summary, prop.Title)
	case strings.TrimSpace(prop.Background) != "" && strings.TrimSpace(prop.Prompt) != "":
		return FreshMessage(prop.Background, prop.Prompt)
	default:
		return cmp.Or(prop.Prompt, prop.Background, prop.Summary, prop.Title)
	}
}

// IsValidSpawnName 校验派生会话短名仅含小写 ASCII 字母、数字与连字符，首尾为字母数字且长度 <= 24。
func IsValidSpawnName(name string) bool {
	if len(name) == 0 || len(name) > 24 {
		return false
	}
	prevDash := false
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			prevDash = false
			continue
		}
		if c == '-' && i > 0 && i < len(name)-1 && !prevDash {
			prevDash = true
			continue
		}
		return false
	}
	return true
}

// DeriveSpawnName 在未提供显式短名时从标题派生合法 ASCII 短名（至多 24 字符）。
func DeriveSpawnName(explicit, title string) string {
	if s := strings.TrimSpace(explicit); s != "" {
		return s
	}
	var b strings.Builder
	prevDash := true
	for _, r := range strings.ToLower(title) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if unicode.IsLetter(r) || unicode.IsDigit(r) || !prevDash {
			if !prevDash {
				b.WriteByte('-')
				prevDash = true
			}
		}
		if b.Len() >= 24 {
			break
		}
	}
	return strings.TrimRight(strings.Trim(b.String(), "-"), "-")
}

// FreshMessage 按背景在前、任务在后的约定拼接 fresh 模式派生会话首条提示词。
func FreshMessage(background, task string) string {
	bg := strings.TrimSpace(background)
	t := strings.TrimSpace(task)
	if bg == "" {
		return t
	}
	if t == "" {
		return bg
	}
	return "Background (from the session that started this one):\n" + bg + "\n\nTask:\n" + t
}

// HandOffMessage 包装移交新会话的首条提示词，明确告知忽略源会话最新跑题消息并延续剩余计划。
func HandOffMessage(plan string) string {
	return strings.Join([]string{
		"The conversation above was handed off to you: the person has moved on to something else in the original session, and you carry on the task that was in progress.",
		"Remaining plan:\n" + strings.TrimSpace(plan),
		"Continue from where it stopped; do not answer the person's latest message there, it is being handled in the original session.",
	}, "\n\n")
}

func compareLinkPriority(a, b Link) int {
	rank := func(l Link) int {
		if l.WaitingApproval || strings.EqualFold(l.Status, "waiting") {
			return 0
		}
		if strings.EqualFold(l.Status, "running") {
			return 1
		}
		if strings.EqualFold(l.Status, "archived") {
			return 3
		}
		return 2
	}
	return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(b.CreatedAt, a.CreatedAt), strings.Compare(a.ChildSessionID, b.ChildSessionID))
}

func normalizeEffort(raw string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" || v == "default" {
		return ""
	}
	return v
}

func canonicalToolShortName(raw string) string {
	name := strings.TrimSpace(raw)
	if idx := strings.LastIndex(name, "/"); idx >= 0 {
		name = name[idx+1:]
	}
	return strings.TrimSpace(name)
}

func toolCallIDFrom(tc *agent.ToolContext) string {
	if tc == nil {
		return ""
	}
	return strings.TrimSpace(tc.CallID)
}

func formatHandle(name, sessionID string) string {
	name = strings.TrimSpace(name)
	sessionID = strings.TrimSpace(sessionID)
	if name != "" && sessionID != "" && name != sessionID {
		return fmt.Sprintf("%s (%s)", name, sessionID)
	}
	return cmp.Or(name, sessionID)
}

func sanitizeSingleLine(s string, maxRunes int) string {
	var b strings.Builder
	prevSpace := true
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r == ' ' || r == '\t' {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		b.WriteRune(r)
		prevSpace = false
	}
	out := strings.TrimSpace(b.String())
	if maxRunes <= 0 || utf8.RuneCountInString(out) <= maxRunes {
		return out
	}
	return strings.TrimSpace(string([]rune(out)[:maxRunes-1])) + "…"
}

var (
	spawnSessionToolSchema   = mustParseSchema(`{"type":"object","properties":{"initiation":{"type":"string","enum":["offer","user_asked","own_initiative"],"description":"Whose idea the session is: offer, user_asked, or own_initiative."},"title":{"type":"string","description":"Imperative phrase starting with a verb, at most 60 characters."},"name":{"type":"string","description":"Short handle (lowercase letters, digits, hyphens, max 24 chars). Derived from title if omitted."},"summary":{"type":"string","description":"own_initiative only: one or two plain sentences explaining why now and what it will do."},"prompt":{"type":"string","description":"Task briefing: what to do, scope, and done criteria. Required except for offer step 1."},"context":{"type":"string","enum":["fresh","fork"],"description":"Context mode: fresh (default) or fork."},"background":{"type":"string","description":"Required with context fresh (at least 80 chars): goal, decisions, constraints, and how this piece fits."},"use_worktree":{"type":"boolean","description":"Run the new session in an isolated Git worktree when editing files concurrently."},"model":{"type":"string","description":"Optional model or external CLI engine ID for the new session (read agent://models first to look up exact IDs). Used directly on user_asked; pre-fills the card for user confirmation on offer or own_initiative."},"thinking_effort":{"type":"string","enum":["off","minimal","low","medium","high","xhigh","max","ultra"],"description":"Optional thinking effort override for the new session."},"proposal_id":{"type":"string","description":"Start an accepted offer (with prompt/background or fork) or an existing suggestion card."}},"required":["initiation"],"additionalProperties":false}`)
	handOffSessionToolSchema = mustParseSchema(`{"type":"object","properties":{"title":{"type":"string","description":"The in-progress task being handed off, at most 60 characters."},"name":{"type":"string","description":"Short handle (lowercase letters, digits, hyphens, max 24 chars)."},"plan":{"type":"string","description":"What is done and what remains step by step so the forked session can continue."},"prompt":{"type":"string","description":"Alias for plan."},"use_worktree":{"type":"boolean","description":"True when the handed-off task will edit files concurrently with this conversation."},"model":{"type":"string","description":"Optional model or external CLI engine ID for the forked session (read agent://models first to look up exact IDs)."},"thinking_effort":{"type":"string","enum":["off","minimal","low","medium","high","xhigh","max","ultra"],"description":"Optional thinking effort override for the forked session."}},"required":["title"],"additionalProperties":false}`)
	dismissTaskToolSchema    = mustParseSchema(`{"type":"object","properties":{"proposal_id":{"type":"string","description":"The proposal_id or spawn_session call id of the suggestion card to withdraw."}},"required":["proposal_id"],"additionalProperties":false}`)
	archiveSessionToolSchema = mustParseSchema(`{"type":"object","properties":{"reason":{"type":"string","description":"Optional brief summary of what finished (max 200 chars)."}},"additionalProperties":false}`)
)
