// runtime_phase6_memory.go 实现空闲 5 分钟自动记忆总结的生产 SessionSource/Summarizer 适配器与记忆文件有界只读预读。
package turnhost

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/core/commands/memory"
	"plume/internal/core/commands/skills"
	"plume/internal/core/llm"
)

const maxMemoryPreviewBytes int64 = 512 * 1024

type storeSessionSource struct {
	s *state.App
}

func newStoreSessionSource(s *state.App) memory.SessionSource {
	if s == nil {
		return nil
	}
	return &storeSessionSource{s: s}
}

func (src *storeSessionSource) ListEndedSessions(ctx context.Context) ([]memory.EndedSession, error) {
	if src == nil || src.s == nil || src.s.Store == nil {
		return nil, nil
	}
	summaries, err := src.s.Store.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]memory.EndedSession, 0, len(summaries))
	for _, sum := range summaries {
		if sum.ID == "" || sum.Archived {
			continue
		}
		running := false
		if src.s.Agent != nil {
			running = string(src.s.Agent.DeliveryBus().State(sum.ID)) == "running"
		}
		cwd := strings.TrimSpace(sum.CWD)
		if cwd == "" && src.s.AgentRuntime.ExtBundle != nil {
			cwd = src.s.AgentRuntime.ExtBundle.SessionCWD(sum.ID)
		}
		entry := memory.EndedSession{
			ID:           sum.ID,
			CWD:          cwd,
			IsSubsession: sum.IsSubsession(),
			IsRunning:    running,
			EndedAt:      time.UnixMilli(sum.UpdatedAt),
		}
		if !running {
			msgs, mErr := src.s.Store.Messages(ctx, sum.ID)
			if mErr == nil && len(msgs) > 0 {
				entry.Messages = convertToTranscriptMessages(msgs)
			}
		}
		out = append(out, entry)
	}
	return out, nil
}

func convertToTranscriptMessages(msgs []llm.Message) []memory.TranscriptMessage {
	out := make([]memory.TranscriptMessage, 0, len(msgs))
	for _, m := range msgs {
		if m.Role != llm.RoleUser && m.Role != llm.RoleAssistant {
			continue
		}
		blocks := make([]memory.TranscriptBlock, 0, len(m.Content))
		for _, blk := range m.Content {
			blocks = append(blocks, memory.TranscriptBlock{
				Type: blk.Type,
				Text: blk.Text,
			})
		}
		out = append(out, memory.TranscriptMessage{
			Role:      string(m.Role),
			Synthetic: m.Synthetic,
			Blocks:    blocks,
		})
	}
	return out
}

type appMemorySummarizer struct {
	s *state.App
}

func newAppMemorySummarizer(s *state.App) memory.Summarizer {
	if s == nil {
		return nil
	}
	return &appMemorySummarizer{s: s}
}

func (sum *appMemorySummarizer) Summarize(ctx context.Context, req memory.SummarizeRequest) (memory.SummarizeResult, error) {
	if sum == nil || sum.s == nil {
		return memory.SummarizeResult{Incomplete: true}, nil
	}
	model := resolveMemorySummarizeModel(sum.s, ctx, req.Model)
	if model == nil {
		// 单测或尚未配置可用模型时安全返回 Incomplete，不报错且不覆盖已有 MEMORY.md。
		return memory.SummarizeResult{Incomplete: true}, nil
	}

	reqCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()

	promptText := buildMemorySummarizePrompt(req)
	history := []llm.Message{{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "text", Text: promptText}},
		Timestamp: time.Now().UnixMilli(),
	}}

	var (
		reply llm.Message
		err   error
	)
	if rich, ok := model.(agent.RichModel); ok {
		noRetry := llm.NoRetryPolicy()
		reply, err = rich.StreamWithOptions(reqCtx, history, llm.StreamOptions{
			Thinking:  llm.ThinkingOff,
			MaxTokens: 2048,
			Retry:     &noRetry,
		}, llm.StreamCallbacks{})
	} else {
		reply, err = model.Stream(reqCtx, history, func(string) {})
	}
	if err != nil {
		return memory.SummarizeResult{Incomplete: true}, err
	}
	truncated := reply.StopReason == llm.StopLength
	incomplete := reply.StopReason != "" && reply.StopReason != llm.StopDone && !truncated
	return memory.SummarizeResult{
		Content:    strings.TrimSpace(reply.Text()),
		Truncated:  truncated,
		Incomplete: incomplete,
	}, nil
}

func resolveMemorySummarizeModel(s *state.App, ctx context.Context, preferredID string) agent.Model {
	if s == nil {
		return nil
	}
	pick := func() agent.Model {
		if s.Bus.CreateTurnModel == nil || len(s.Models) == 0 {
			return nil
		}
		findModel := func(want string) (state.ComposerModel, bool) {
			w := strings.TrimSpace(want)
			if w == "" {
				return state.ComposerModel{}, false
			}
			for _, m := range s.Models {
				if m.Id == w || m.ModelID == w {
					return m, true
				}
			}
			return state.ComposerModel{}, false
		}
		if m, ok := findModel(preferredID); ok {
			return s.Bus.CreateTurnModel(m)
		}
		if m, ok := findModel(s.Prefs.TitleModel); ok {
			return s.Bus.CreateTurnModel(m)
		}
		if m, ok := s.ActiveModel(); ok {
			return s.Bus.CreateTurnModel(m)
		}
		return nil
	}
	if s.Update == nil {
		return pick()
	}
	ch := make(chan agent.Model, 1)
	var canceled atomic.Bool
	s.Update(func() {
		if canceled.Load() {
			return
		}
		ch <- pick()
	})
	var lifeDone <-chan struct{}
	if s.LifeCtx != nil {
		lifeDone = s.LifeCtx.Done()
	}
	select {
	case m := <-ch:
		return m
	case <-ctx.Done():
		canceled.Store(true)
		return nil
	case <-lifeDone:
		canceled.Store(true)
		return nil
	}
}

func buildMemorySummarizePrompt(req memory.SummarizeRequest) string {
	var b strings.Builder
	b.WriteString("你是项目长期记忆整理助手。请根据近期会话对话材料，增量更新项目的 MEMORY.md。\n")
	b.WriteString("要求：\n")
	b.WriteString("1. 只保留稳定、可复用的项目架构约定、关键命令、依赖偏好与踩坑结论；\n")
	b.WriteString("2. 不要重复已记录在 learned.md 中的条目；\n")
	b.WriteString("3. 严禁输出任何密钥、Token、密码或本机绝对路径；\n")
	b.WriteString("4. 直接输出整理后的 Markdown 正文，不要包裹代码块围栏。\n")
	if strings.TrimSpace(req.ExistingMemory) != "" {
		b.WriteString("\n<existing_memory>\n")
		b.WriteString(req.ExistingMemory)
		b.WriteString("\n</existing_memory>\n")
	}
	if strings.TrimSpace(req.LearnedMemory) != "" {
		b.WriteString("\n<learned_memory>\n")
		b.WriteString(req.LearnedMemory)
		b.WriteString("\n</learned_memory>\n")
	}
	b.WriteString("\n<recent_transcripts>\n")
	b.WriteString(req.Transcripts)
	b.WriteString("\n</recent_transcripts>\n")
	return b.String()
}

// readBoundedMemoryPreview 以 maxBytes 上限只读加载记忆预览文本，超限时按 UTF-8 字符边界截断并附加提示。
func readBoundedMemoryPreview(path string, maxBytes int64) (string, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", false, err
	}
	defer func() { _ = f.Close() }()
	if maxBytes <= 0 {
		maxBytes = maxMemoryPreviewBytes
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

func ensureMissingMarketIconsAsync(s *state.App, entries []coremarket.Entry) {
	if s == nil || s.Update == nil || s.AgentRuntime.MarketClient == nil || len(entries) == 0 {
		return
	}
	mkt := &s.AgentRuntime.ExtensionsHub.Market
	mkt.EnsureInit()
	wantKind := coremarket.KindPlugin
	switch s.AgentRuntime.ExtensionsHub.ActiveTab {
	case stateext.TabSkills:
		wantKind = coremarket.KindSkill
	case stateext.TabConnectors:
		wantKind = coremarket.KindConnector
	}
	var primary, rest []coremarket.Entry
	for _, e := range entries {
		u := strings.TrimSpace(e.IconURL)
		if u == "" || mkt.Icons[u] != nil || mkt.IconsLoading[u] || mkt.IconsFailed[u] {
			continue
		}
		mkt.IconsLoading[u] = true
		if e.Kind == wantKind {
			primary = append(primary, e)
		} else {
			rest = append(rest, e)
		}
	}
	missing := append(primary, rest...)
	if len(missing) == 0 {
		return
	}
	client, pctx := s.AgentRuntime.MarketClient, lifeCtxOrBg(s)
	go func() {
		var mu sync.Mutex
		batch := make(map[string]*ui.Bitmap, 8)
		succeeded := make(map[string]bool, len(missing))
		flush := func() {
			mu.Lock()
			if len(batch) == 0 {
				mu.Unlock()
				return
			}
			out := batch
			batch = make(map[string]*ui.Bitmap, 8)
			mu.Unlock()
			keys := make([]string, 0, len(out))
			for k := range out {
				keys = append(keys, k)
			}
			commitDecodedMarketIcons(s, keys, out)
		}
		client.FetchIconsStream(pctx, missing, func(u string, raw []byte) {
			bmp, err := ui.DecodeBitmap(raw)
			if err != nil || bmp == nil {
				return
			}
			mu.Lock()
			batch[u] = bmp
			succeeded[u] = true
			needFlush := len(batch) >= 6
			mu.Unlock()
			if needFlush {
				flush()
			}
		})
		flush()
		var failed []string
		mu.Lock()
		for _, e := range missing {
			u := strings.TrimSpace(e.IconURL)
			if !succeeded[u] {
				failed = append(failed, u)
			}
		}
		mu.Unlock()
		commitDecodedMarketIcons(s, failed, nil)
	}()
}

func loadLocalBundleIconsAsync(s *state.App, skillRes skills.SkillLoadResult, pluginSources []coremarket.ResolvedPluginSource) {
	if s == nil || s.Update == nil {
		return
	}
	mkt := &s.AgentRuntime.ExtensionsHub.Market
	mkt.EnsureInit()
	var missing []string
	seen := map[string]bool{}
	collect := func(root string) {
		if strings.TrimSpace(root) == "" {
			return
		}
		clean := filepath.Clean(root)
		key := "file:" + clean
		if seen[clean] || mkt.Icons[key] != nil || mkt.IconsLoading[key] || mkt.IconsFailed[key] {
			return
		}
		seen[clean] = true
		mkt.IconsLoading[key] = true
		missing = append(missing, clean)
	}
	for _, sk := range skillRes.Skills {
		if sk.Plugin != nil {
			collect(sk.Plugin.Root)
		}
		if strings.TrimSpace(sk.Path) != "" {
			collect(filepath.Dir(sk.Path))
		}
	}
	for _, src := range pluginSources {
		collect(src.Dir)
	}
	if len(missing) == 0 {
		return
	}
	go func() {
		decoded := make(map[string]*ui.Bitmap, len(missing))
		keys := make([]string, 0, len(missing))
		for _, root := range missing {
			key := "file:" + root
			keys = append(keys, key)
			raw, err := os.ReadFile(filepath.Join(root, "icon.png"))
			if err != nil || len(raw) == 0 {
				continue
			}
			if bmp, err := ui.DecodeBitmap(raw); err == nil && bmp != nil {
				decoded[key] = bmp
			}
		}
		commitDecodedMarketIcons(s, keys, decoded)
	}()
}
