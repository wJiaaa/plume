// commit_message_test.go 验证 Conventional Commits 提示词构造、输出清洗以及纯 llm/ops GenerateCommitMessage 契约与错误边界。
package ops

import (
	"context"
	"errors"
	"strings"
	"testing"

	"plume/internal/core/llm"
)

type commitRichModel struct {
	fn func(ctx context.Context, history []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error)
}

func (m *commitRichModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.fn(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *commitRichModel) StreamWithOptions(ctx context.Context, history []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
	return m.fn(ctx, history, opts, cb)
}

type commitBasicModel struct {
	fn func(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error)
}

func (m *commitBasicModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.fn(ctx, history, onText)
}

func TestBuildCommitPrompt(t *testing.T) {
	patch := "diff --git a/a.go b/a.go\n+fmt.Println(\"hi\")"

	cases := []struct {
		name           string
		source         string
		locale         string
		wantLangSubstr string
		wantUserPrefix string
	}{
		{
			name:           "staged zh-Hans",
			source:         "staged",
			locale:         "zh-Hans",
			wantLangSubstr: "Simplified Chinese",
			wantUserPrefix: "This patch is what is currently staged",
		},
		{
			name:           "unstaged zh",
			source:         "unstaged",
			locale:         "zh_CN",
			wantLangSubstr: "Simplified Chinese",
			wantUserPrefix: "Nothing is staged.",
		},
		{
			name:           "staged en",
			source:         "staged",
			locale:         "en-US",
			wantLangSubstr: "English",
			wantUserPrefix: "This patch is what is currently staged",
		},
		{
			name:           "unstaged ja",
			source:         "unstaged",
			locale:         "ja",
			wantLangSubstr: "Japanese",
			wantUserPrefix: "Nothing is staged.",
		},
		{
			name:           "empty locale defaults to English",
			source:         "unstaged",
			locale:         "",
			wantLangSubstr: "English",
			wantUserPrefix: "Nothing is staged.",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sys, user := BuildCommitPrompt(patch, tc.source, tc.locale)
			for _, rule := range []string{
				"Conventional Commits",
				"feat, fix, docs, style, refactor, perf, test, build, ci, chore",
				"72 characters",
				"markdown fences or quotes",
				"do not invent files",
				tc.wantLangSubstr,
			} {
				if !strings.Contains(sys, rule) {
					t.Errorf("systemPrompt 缺少约束 %q：\n%s", rule, sys)
				}
			}
			if !strings.HasPrefix(user, tc.wantUserPrefix) {
				t.Errorf("userPrompt 前缀不符：got=%q wantPrefix=%q", user, tc.wantUserPrefix)
			}
			if !strings.HasSuffix(user, "\n\n"+patch) {
				t.Errorf("userPrompt 未附带原始补丁：\n%s", user)
			}
		})
	}
}

func TestCleanCommitMessage(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "plain subject",
			raw:  "  feat(env): 新增环境卡片提交补丁采集  \n",
			want: "feat(env): 新增环境卡片提交补丁采集",
		},
		{
			name: "markdown fence with language",
			raw:  "```text\nfix(git): 修复空仓库暂存补丁读取\n```",
			want: "fix(git): 修复空仓库暂存补丁读取",
		},
		{
			name: "markdown fence without language and multiline body",
			raw:  "```\nfeat(git): 支持自动生成提交说明\n\n- 优先读取暂存区 diff\n- 截断超长补丁并保留 UTF-8\n```",
			want: "feat(git): 支持自动生成提交说明\n\n- 优先读取暂存区 diff\n- 截断超长补丁并保留 UTF-8",
		},
		{
			name: "double quotes",
			raw:  "\"chore: update deps\"",
			want: "chore: update deps",
		},
		{
			name: "single quotes",
			raw:  "'refactor(env): extract pure git logic'",
			want: "refactor(env): extract pure git logic",
		},
		{
			name: "fence wrapping quoted message",
			raw:  "```gitcommit\r\n\"feat(env): add quick action state machine\"\r\n```",
			want: "feat(env): add quick action state machine",
		},
		{
			name: "interior quotes preserved",
			raw:  "fix(env): handle 'detached' HEAD state",
			want: "fix(env): handle 'detached' HEAD state",
		},
		{
			name: "single quote char safe",
			raw:  "\"",
			want: "\"",
		},
		{
			name: "empty fence",
			raw:  "```\n   \n```",
			want: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := CleanCommitMessage(tc.raw); got != tc.want {
				t.Fatalf("CleanCommitMessage(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestGenerateCommitMessageRichModelReplyAndClean(t *testing.T) {
	ctx := context.Background()

	var seenOpts llm.StreamOptions
	var seenHistory []llm.Message
	model := &commitRichModel{
		fn: func(callCtx context.Context, history []llm.Message, opts llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
			if _, hasDeadline := callCtx.Deadline(); !hasDeadline {
				t.Error("GenerateCommitMessage 必须设置超时 deadline")
			}
			seenOpts = opts
			seenHistory = history
			return llm.Message{
				Role:       llm.RoleAssistant,
				Provider:   "anthropic",
				Model:      "claude-sonnet",
				Content:    []llm.Content{{Type: "text", Text: "```text\n\"feat(env): 接入环境卡片 Git 后端逻辑\"\n```"}},
				StopReason: llm.StopDone,
				Usage:      &llm.Usage{Input: 400, Output: 24},
			}, nil
		},
	}

	got, reply, err := GenerateCommitMessage(ctx, model, "sess-1", "diff --git a/x.go b/x.go\n+ok", "staged", "zh-Hans")
	if err != nil {
		t.Fatalf("GenerateCommitMessage 失败：%v", err)
	}
	if got != "feat(env): 接入环境卡片 Git 后端逻辑" {
		t.Fatalf("清洗结果不符：got=%q", got)
	}
	if reply.Usage == nil || reply.Usage.Input != 400 || reply.Usage.Output != 24 || reply.Provider != "anthropic" {
		t.Fatalf("返回 reply 应完整携带用量供上层记账：%+v", reply)
	}
	if seenOpts.Thinking != llm.ThinkingOff || seenOpts.MaxTokens != 256 || len(seenOpts.Tools) != 0 || seenOpts.Retry == nil || seenOpts.SessionID != "sess-1" {
		t.Fatalf("StreamOptions 不符合契约：%+v", seenOpts)
	}
	if !strings.Contains(llm.JoinSystemSegments(seenOpts.System), "Simplified Chinese") || len(seenHistory) != 1 || !strings.Contains(seenHistory[0].Text(), "+ok") {
		t.Fatalf("提示词入参异常：sys=%+v history=%+v", seenOpts.System, seenHistory)
	}
}

func TestGenerateCommitMessageBasicModelFallback(t *testing.T) {
	var seenPrompt string
	basic := &commitBasicModel{
		fn: func(_ context.Context, history []llm.Message, _ func(string)) (llm.Message, error) {
			if len(history) == 1 {
				seenPrompt = history[0].Text()
			}
			return llm.Message{
				Role:       llm.RoleAssistant,
				Content:    []llm.Content{{Type: "text", Text: "fix(git): handle basic model fallback"}},
				StopReason: llm.StopDone,
			}, nil
		},
	}

	got, _, err := GenerateCommitMessage(context.Background(), basic, "", "diff --git a/a.go b/a.go\n+x", "unstaged", "en")
	if err != nil {
		t.Fatalf("基础 Model 降级失败：%v", err)
	}
	if got != "fix(git): handle basic model fallback" {
		t.Fatalf("结果不符：got=%q", got)
	}
	if !strings.Contains(seenPrompt, "Conventional Commits") || !strings.Contains(seenPrompt, "Nothing is staged.") {
		t.Fatalf("基础 Model 降级提示词缺少系统约束或补丁范围：%q", seenPrompt)
	}
}

func TestGenerateCommitMessageErrorCases(t *testing.T) {
	ctx := context.Background()

	if _, _, err := GenerateCommitMessage(ctx, nil, "", "diff", "staged", "zh-Hans"); err == nil {
		t.Fatal("client=nil 应返回错误")
	}

	okModel := &commitRichModel{
		fn: func(_ context.Context, _ []llm.Message, _ llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
			return llm.Message{Content: []llm.Content{{Type: "text", Text: "feat: ok"}}, StopReason: llm.StopDone}, nil
		},
	}
	if _, _, err := GenerateCommitMessage(ctx, okModel, "", "   \n\t ", "staged", "zh-Hans"); err == nil {
		t.Fatal("空补丁应返回错误")
	}

	errCases := []struct {
		name  string
		reply llm.Message
		err   error
	}{
		{
			name:  "model stream error preserves reply usage",
			reply: llm.Message{Usage: &llm.Usage{Input: 10, Output: 2}},
			err:   errors.New("upstream unavailable"),
		},
		{
			name: "stop length truncation",
			reply: llm.Message{
				Content:    []llm.Content{{Type: "text", Text: "feat: partial"}},
				StopReason: llm.StopLength,
				Usage:      &llm.Usage{Input: 50, Output: 256},
			},
		},
		{
			name: "stop error with message",
			reply: llm.Message{
				StopReason:   llm.StopError,
				ErrorMessage: "rate limit exceeded",
			},
		},
		{
			name: "stop error without message",
			reply: llm.Message{
				StopReason: llm.StopError,
			},
		},
		{
			name: "stop aborted",
			reply: llm.Message{
				StopReason: llm.StopAborted,
			},
		},
		{
			name: "empty after clean",
			reply: llm.Message{
				Content:    []llm.Content{{Type: "text", Text: "```\n  \n```"}},
				StopReason: llm.StopDone,
			},
		},
	}

	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			m := &commitRichModel{
				fn: func(_ context.Context, _ []llm.Message, _ llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
					return tc.reply, tc.err
				},
			}
			got, reply, err := GenerateCommitMessage(ctx, m, "", "diff --git a/a.go b/a.go\n+x", "staged", "zh-Hans")
			if err == nil {
				t.Fatalf("期望返回错误，但成功得到 %q", got)
			}
			if tc.reply.Usage != nil && (reply.Usage == nil || reply.Usage.Input != tc.reply.Usage.Input) {
				t.Fatalf("失败场景也必须返回 reply 以便调用方记账：got=%+v", reply.Usage)
			}
		})
	}

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	abortModel := &commitRichModel{
		fn: func(_ context.Context, _ []llm.Message, _ llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
			return llm.Message{StopReason: llm.StopAborted}, nil
		},
	}
	if _, _, err := GenerateCommitMessage(canceledCtx, abortModel, "", "diff", "staged", "en"); !errors.Is(err, context.Canceled) {
		t.Fatalf("取消上下文时应返回 context.Canceled，实际：%v", err)
	}
}
