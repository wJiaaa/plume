// prompt.go 负责按 ToolMeta.Kind=="delegate" 动态发现派发工具并生成三档审阅编排提示词（含无子智能体单路降级）。
package review

import (
	"fmt"
	"path/filepath"
	"strings"

	"plume/internal/core/agent/prompt"
)

// PromptOptions 是生成审阅编排提示词的输入参数。
type PromptOptions struct {
	Request    ReviewRequest
	Tools      []prompt.ToolMeta
	ScratchDir string
}

// FindDelegateTools 从当前会话可用的工具元数据中动态发现全部 Kind=="delegate" 的子智能体派发工具名称。
// 按输入顺序去重返回，严禁硬编码具体工具名或插件名。
func FindDelegateTools(metas []prompt.ToolMeta) []string {
	if len(metas) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, 2)
	var out []string
	for _, m := range metas {
		if !strings.EqualFold(strings.TrimSpace(string(m.Kind)), string(DelegateToolKind)) {
			continue
		}
		name := strings.TrimSpace(m.Name)
		if name == "" {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	return out
}

// PrimaryDelegateTool 返回当前会话可用的首个 delegate 工具名；若未启用子智能体派发则返回 false。
func PrimaryDelegateTool(metas []prompt.ToolMeta) (string, bool) {
	names := FindDelegateTools(metas)
	if len(names) == 0 {
		return "", false
	}
	return names[0], true
}

// BuildReviewPrompt 按审阅目标、三档力度、--comment 选项及动态发现的 delegate 工具生成结构化审阅编排提示词。
// 当会话未启用 delegate 工具时，自动降级为主会话内单路分档审阅流程。
func BuildReviewPrompt(opts PromptOptions) string {
	req := opts.Request
	eff := NormalizeEffort(string(req.Effort))
	delegates := FindDelegateTools(opts.Tools)

	intentHint := "`<scratchDir>/review/intent.md`"
	if sd := strings.TrimSpace(opts.ScratchDir); sd != "" {
		intentHint = fmt.Sprintf("`%s`", filepath.ToSlash(filepath.Join(sd, IntentRelPath)))
	}

	var b strings.Builder
	b.WriteString("Perform a structured code review.\n\n")
	b.WriteString("## Review Parameters\n")
	b.WriteString("- Scope: " + describeTarget(req) + "\n")
	b.WriteString("- Effort: `" + string(eff) + "`\n")
	if req.PostComment {
		b.WriteString("- Comment mode: enabled (`--comment`) — format verified findings as review-ready inline/summary comments (file, line range, severity, rationale, concrete fix) and ask for confirmation before posting externally.\n")
	}

	b.WriteString("\n## Phase 1: Establish Context & Write Review Brief\n")
	b.WriteString("1. Inspect the diff, changed files, surrounding callers, and relevant tests for the scope above.\n")
	b.WriteString(fmt.Sprintf("2. Call `%s` before deep review to persist the review context to %s (covering `background`, `decisions`, `implementation`, `files`, `out_of_scope`, `unverified`, and `focus`). User utterances and any approved plan in this session are appended automatically.\n", BriefToolName, intentHint))

	b.WriteString("\n## Phase 2: Execute Review (")
	if len(delegates) > 0 {
		primary := delegates[0]
		b.WriteString(fmt.Sprintf("Delegated via `%s`", primary))
		if len(delegates) > 1 {
			b.WriteString(" / available: `" + strings.Join(delegates, "`, `") + "`")
		}
		b.WriteString(")\n")
		b.WriteString(buildDelegatedGuidance(eff, primary, intentHint))
	} else {
		b.WriteString("Single-Session Fallback — no delegate tool available)\n")
		b.WriteString(buildFallbackGuidance(eff, intentHint))
	}

	b.WriteString("\n## Phase 3: Synthesize, Decide & Remediate\n")
	b.WriteString("- Deduplicate findings, discard unverified claims or style nitpicks, and rank confirmed issues by severity (`Critical` / `High` / `Medium` / `Low`) with exact `file:line` references.\n")
	b.WriteString("- Summarize key architectural trade-offs and any remaining `unverified` verification gaps.\n")
	if req.PostComment {
		b.WriteString("- Produce ready-to-post review comments for each confirmed finding, and clearly separate optional suggestions from blocking defects.\n")
	} else {
		b.WriteString("- Fix confirmed defects directly when the resolution is clear and within scope, re-run targeted verification, or present concise options where product/design decisions are required.\n")
	}
	return b.String()
}

func describeTarget(req ReviewRequest) string {
	switch req.TargetKind {
	case TargetPR:
		return fmt.Sprintf("Pull Request `%s` (inspect PR metadata, commits, and full diff)", req.Target)
	case TargetRef:
		return fmt.Sprintf("Git ref / range `%s` (inspect commits and diff against base)", req.Target)
	case TargetFiles:
		quoted := make([]string, len(req.Files))
		for i, f := range req.Files {
			quoted[i] = "`" + f + "`"
		}
		return fmt.Sprintf("Specified files: %s (inspect these files, callers, and tests)", strings.Join(quoted, ", "))
	case TargetCustom:
		return fmt.Sprintf("Targeted focus: %s (identify matching changes and related code)", req.Target)
	default:
		return "Local uncommitted changes (staged, unstaged, and untracked files in working tree)"
	}
}

func buildDelegatedGuidance(eff Effort, delegateTool, intentHint string) string {
	switch eff {
	case EffortLow:
		return fmt.Sprintf(
			"- Dispatch 1 `review` subagent using `%s`, instructing it to read %s first and run a fast, high-signal pass focused on clear bugs, broken invariants, and regressions.\n"+
				"- Skip cross-rebuttal passes; verify any reported issue directly in code before reporting or fixing.\n",
			delegateTool, intentHint,
		)
	case EffortHigh:
		return fmt.Sprintf(
			"- Dispatch multiple specialized `review` subagents in parallel using `%s` (each reading %s first): (1) correctness, edge cases & regressions; (2) concurrency, lifecycle & error handling; (3) security boundaries, path/input validation & contracts.\n"+
				"- After initial findings return, dispatch a `verify` subagent (or cross-rebuttal pass) via `%s` to adversarially challenge each candidate issue against actual source code, callers, and targeted test execution so false positives are eliminated.\n",
			delegateTool, intentHint, delegateTool,
		)
	default:
		return fmt.Sprintf(
			"- Dispatch 2 parallel `review` subagents using `%s` (each reading %s first): (1) functional correctness, edge cases & regressions; (2) architecture boundaries, error handling & test coverage.\n"+
				"- Use a `verify` subagent pass via `%s` on the highest-severity findings to confirm reproducibility and filter out false positives.\n",
			delegateTool, intentHint, delegateTool,
		)
	}
}

func buildFallbackGuidance(eff Effort, intentHint string) string {
	head := fmt.Sprintf("- Subagent delegation is not enabled in this session; execute the review directly in the main session while anchoring decisions on %s.\n", intentHint)
	switch eff {
	case EffortLow:
		return head +
			"- Run a concise single-pass review focused on functional bugs, nil/error mishandling, and obvious regressions.\n"
	case EffortHigh:
		return head +
			"- Run a multi-pass self-review covering (1) correctness & edge cases, (2) concurrency/state lifecycle & error paths, and (3) security boundaries & contract regressions.\n" +
			"- Perform an explicit adversarial self-challenge pass: attempt to disprove every candidate issue against callers and run targeted verification checks before keeping it.\n"
	default:
		return head +
			"- Run a structured two-pass self-review: Pass 1 for correctness, edge cases, and error handling; Pass 2 for architecture boundaries, callers, and test coverage, verifying each finding directly against source code.\n"
	}
}
