// extensions_memory.go 实现空闲 5 分钟自动记忆总结的生产 SessionSource/Summarizer 适配器与记忆文件有界只读预读。
package turnhost

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	chatfilelink "plume/internal/app/chat/filelink"
	chatmodelmenu "plume/internal/app/chat/modelmenu"
	"plume/internal/app/shell/turnhost/marketops"
	sidebarext "plume/internal/app/sidebar/extensions"
	"plume/internal/app/state"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent"
	"plume/internal/core/commands"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/core/commands/memory"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// LocalInspectInfo 转发 marketops.LocalInspectInfo，供 shell 装配 InspectLocalDir 而不越界直引 marketops。
type LocalInspectInfo = marketops.LocalInspectInfo

// PluginDetailInfo 转发 sidebarext.PluginDetailInfo，供 shell 装配 PluginDetailMeta 而不越界直引 sidebar/extensions。
type PluginDetailInfo = sidebarext.PluginDetailInfo

// InstalledPluginMeta 转发 stateext.InstalledPluginMeta，供 shell 装配目录快照元数据而不越界直引 state/extensions。
type InstalledPluginMeta = stateext.InstalledPluginMeta

// Host 声明 turnhost 包对跨业务域（面板、导航、轮次与模型）的显式回调依赖，取代隐式 state.Bus 访问。
type Host struct {
	FileLink                      *chatfilelink.Host
	ModelMenu                     *chatmodelmenu.Host
	ApplyCompactionProgress       func(sv *state.SessionView, stage string, manual bool, via, reason string, attempt int, errText string, beforeMsgs, afterMsgs int, run *session.CompactionRun)
	CreateTurnModel               func(m state.ComposerModel) agent.Model
	InvalidateAutocompleteCaches  func()
	OpenMemoryDocumentPreview     func(c *ui.Context, sessionID, docID, name string, raw []byte) error
	OpenPlanPanel                 func(c *ui.Context, sid, reqID, title, filePath, md string)
	OpenSession                   func(id string)
	RebindFilesPanel              func(st *state.FilesPanelState, cwd string, extra []string, force bool)
	RefreshGitPanel               func(st *state.GitPanelState)
	RefreshPreviewIfChanged       func(st *state.PreviewPanelState)
	SendMessageToViewWithDelivery func(v *state.SessionView, allowCreate bool, raw string, atts []state.PendingAttachment, qs []state.DraftQuote, deliver commands.Delivery, later bool)
	SyncOpenPanelsWorkspace       func(force bool)
	ApproveLocalTrust             func(ctx context.Context, pluginID string, devMode bool) error
	RevokeLocalTrust              func(ctx context.Context, pluginID string) error
	RefreshPlugins                func(ctx context.Context) error
	InspectLocalDir               func(dir string) (marketops.LocalInspectInfo, error)
	PluginDetailMeta              func(pluginID string) (sidebarext.PluginDetailInfo, bool)
	InstalledPluginMeta           func() map[string]stateext.InstalledPluginMeta
	OnPluginUninstalled           func(pluginID string)
	OnAssistantDelta              func(sessionID, delta string)
	ClaimSteward                  func(pluginID string) error
	StopSteward                   func()
	OpenPluginSettings            func(pluginID string)
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

const maxMemoryPreviewBytes int64 = 512 * 1024

type storeSessionSource struct {
	rt *state.Runtime
}

func newStoreSessionSource(rt *state.Runtime) memory.SessionSource {
	if rt == nil {
		return nil
	}
	return &storeSessionSource{rt: rt}
}

func (src *storeSessionSource) ListEndedSessions(ctx context.Context) ([]memory.EndedSession, error) {
	if src == nil || src.rt == nil || src.rt.Store == nil {
		return nil, nil
	}
	summaries, err := src.rt.Store.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]memory.EndedSession, 0, len(summaries))
	for _, sum := range summaries {
		if sum.ID == "" || sum.Archived {
			continue
		}
		running := false
		if src.rt.Agent != nil {
			running = string(src.rt.Agent.DeliveryBus().State(sum.ID)) == "running"
		}
		cwd := strings.TrimSpace(sum.CWD)
		if cwd == "" && src.rt.ExtBundle != nil {
			cwd = src.rt.ExtBundle.SessionCWD(sum.ID)
		}
		entry := memory.EndedSession{
			ID:           sum.ID,
			CWD:          cwd,
			IsSubsession: sum.IsSubsession(),
			IsRunning:    running,
			EndedAt:      time.UnixMilli(sum.UpdatedAt),
		}
		if !running {
			msgs, mErr := src.rt.Store.Messages(ctx, sum.ID)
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
	h *Host
}

func newAppMemorySummarizer(s *state.App, h *Host) memory.Summarizer {
	if s == nil {
		return nil
	}
	return &appMemorySummarizer{s: s, h: h}
}

func (sum *appMemorySummarizer) Summarize(ctx context.Context, req memory.SummarizeRequest) (memory.SummarizeResult, error) {
	if sum == nil || sum.s == nil {
		return memory.SummarizeResult{Incomplete: true}, nil
	}
	model := resolveMemorySummarizeModel(sum.s, sum.h, ctx, req.Model)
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

func resolveMemorySummarizeModel(s *state.App, h *Host, ctx context.Context, preferredID string) agent.Model {
	if s == nil {
		return nil
	}
	createTurnModel := h.orEmpty().CreateTurnModel
	pick := func() agent.Model {
		if createTurnModel == nil || len(s.Models) == 0 {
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
			return createTurnModel(m)
		}
		if m, ok := findModel(s.Prefs.TitleModel); ok {
			return createTurnModel(m)
		}
		if m, ok := s.ActiveModel(); ok {
			return createTurnModel(m)
		}
		return nil
	}
	var picked agent.Model
	if !s.RT.CallUI(ctx, func() {
		picked = pick()
	}) {
		return nil
	}
	return picked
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

// collectInstalledPluginMeta 直接从宿主外部插件目录快照与内置注册表汇总元数据，不再重复手读磁盘 manifest.json。
func collectInstalledPluginMeta(s *state.App, th *Host, sources []coremarket.ResolvedPluginSource) map[string]stateext.InstalledPluginMeta {
	out := map[string]stateext.InstalledPluginMeta{}
	if th != nil && th.InstalledPluginMeta != nil {
		for id, meta := range th.InstalledPluginMeta() {
			out[id] = meta
		}
	}
	for _, src := range sources {
		meta := out[src.ID]
		meta.ID = src.ID
		if meta.Dir == "" {
			meta.Dir = src.Dir
		}
		if meta.Origin == "" {
			meta.Origin = string(src.Origin)
		}
		out[src.ID] = meta
	}
	if s != nil && s.RT != nil && s.RT.Plugins != nil {
		for id, meta := range out {
			if s.RT.Plugins.SettingsContributorFor(id) != nil {
				meta.HasSettings = true
				meta.HasInlineSettings = true
				out[id] = meta
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func wirePluginHubCallbacks(s *state.App, th *Host, h *sidebarext.HubHost, mktDeps marketops.Deps, notify func()) {
	h.OnPickLocalPluginDir = func(cb func(string)) { marketops.PickLocalPluginDirAsync(s, cb) }
	h.OnInspectLocalDir = func(dir string) { marketops.InspectLocalDirAsync(s, mktDeps, dir) }
	h.OnConfirmLocalUpload = func(approval sidebarext.LocalUploadApproval) error {
		return marketops.InstallLocalPluginAsync(s, mktDeps, marketops.LocalUploadApproval{
			Dir:            approval.Dir,
			PluginID:       approval.PluginID,
			ManifestSHA256: approval.ManifestSHA256,
			ArtifactSHA256: approval.ArtifactSHA256,
			UIAssetsDigest: approval.UIAssetsDigest,
			DevMode:        approval.DevMode,
		})
	}
	h.OnInstallLocalPlugin = func(dir string) error {
		return marketops.InstallLocalPluginAsync(s, mktDeps, marketops.LocalUploadApproval{Dir: dir})
	}
	h.OnUninstallLocalPlugin = func(id string) error { return marketops.UninstallLocalPluginAsync(s, mktDeps, id) }
	if th != nil && th.PluginDetailMeta != nil {
		h.PluginDetailMeta = th.PluginDetailMeta
	}
	h.OnClaimSteward = func(pluginID string) error {
		if th == nil || th.ClaimSteward == nil {
			return errors.New("当前宿主尚未接入插件代管运行时")
		}
		err := th.ClaimSteward(pluginID)
		if err == nil {
			notify()
		}
		return err
	}
	h.OnStopSteward = func() {
		if th != nil && th.StopSteward != nil {
			th.StopSteward()
		}
		s.AgentRuntime.Steward = state.StewardBannerState{}
		notify()
	}
	h.OnOpenPluginSettings = func(pluginID string) {
		if th != nil && th.OpenPluginSettings != nil {
			th.OpenPluginSettings(pluginID)
			return
		}
		s.Settings.SettingsSection = state.SecPlugins
		s.Settings.SettingsOpen = true
		notify()
	}
	h.BuildPluginInlineSettings = func(pluginID string, ctx *ui.Context, pal theme.Palette) bool {
		if s.RT == nil || s.RT.Plugins == nil {
			return false
		}
		sc := s.RT.Plugins.SettingsContributorFor(pluginID)
		if sc == nil {
			return false
		}
		sc.BuildSettingsBody(ctx, pal, locales.In(ctx.Locale()))
		return true
	}
	if s.AgentRuntime.Steward.Active {
		h.StewardActivePluginID = s.AgentRuntime.Steward.PluginID
		h.StewardDisplayName = s.AgentRuntime.Steward.DisplayName
	}
}
