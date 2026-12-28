// toolkit.go 定义原生浏览器与交互网页预览工具集 Toolkit、无锁原子状态机、
// 模块热开关、工具列表装配、模型上下文提示词与多模态截图块构造。
package tools

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	deskweb "plume/internal/app/desktop/bridge/web"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
)

// 工具名与上下文常量。
const (
	ToolBrowserOpen       = "browser_open"
	ToolBrowserRead       = "browser_read"
	ToolBrowserAct        = "browser_act"
	ToolBrowserTabs       = "browser_tabs"
	ToolBrowserViewport   = "browser_viewport"
	ToolBrowserScreenshot = "browser_screenshot"
	ToolPreview           = "preview"

	waitStableLimit        = 8 * time.Second
	maxPreviewContextBytes = 8192
	previewGuidePromptText = "Interactive HTML previews via `preview` support `window.plume.state` (<=16KB JSON, persisted & auto-injected on the user's next message), `window.plume.tweak(schema, onChange)` (<=12 groups x <=12 controls x <=12 options), and `window.plume.send(text)` (<=2000 chars, real click/submit only). Always test complex widgets with `check: true` before publishing by `id`."
)

//go:embed skill_browser.md
var browserSkillMarkdown string

// BrowserSkillMarkdown 返回内置浏览器技能的 Markdown 提示正文，供系统上下文按需注入。
func BrowserSkillMarkdown() string {
	return strings.TrimSpace(browserSkillMarkdown)
}

// PreviewGuideText 返回交互网页预览工具的简洁模型使用指引。
func PreviewGuideText() string {
	return previewGuidePromptText
}

// PendingApproval 描述单个待用户在浏览器面板或审批卡中处理的受阻站点/文件/脚本审批项。
type PendingApproval struct {
	ApprovalID  string `json:"approvalId"`
	Kind        string `json:"kind"`
	Title       string `json:"title"`
	Summary     string `json:"summary"`
	Origin      string `json:"origin"`
	Subject     string `json:"subject,omitempty"`
	AllowAlways bool   `json:"allowAlways"`
	CreatedAt   int64  `json:"createdAt"`
}

// Options 配置 Toolkit 所需的底层桌面服务、租约解析器与可选 UI 回调（零互斥锁、零双轨字段）。
type Options struct {
	Service        *deskweb.Service
	DataDir        string
	HomeDir        string
	BrowserLease   func() deskweb.Lease
	PreviewLease   func() deskweb.Lease
	BrowserEnabled func() bool
	PreviewEnabled func() bool

	ResolveSurfaceID     func(poolSID string) string
	ResolveApprovalScope func(sessionID string) string
	ResolveSessionCWD    func(sessionID string) string

	OnStopInspectForAgent func(poolSID string)
	OnRevealBrowserPanel  func(poolSID string)
	OnStartNewBlankTab    func(poolSID string)
	OnToggleDevTools      func(poolSID string)
	OnOpenBrowserSettings func()
	OnOpenPreviewPanel    func(sessionID, snapshotID string)
	OnBrowserMutated      func(poolSID, tabID string)
	OnPreviewMutated      func(sessionID, snapshotID string)
	OnPendingChanged      func(poolSID string)
}

type sessionToolState struct {
	shortCircuitReason string
	approvedOrigins    map[string]bool
	approvedFiles      map[string]bool
	pendingApprovals   []PendingApproval
	drainedPreviewTurn string
}

func (s *sessionToolState) clone() *sessionToolState {
	if s == nil {
		return &sessionToolState{
			approvedOrigins: map[string]bool{},
			approvedFiles:   map[string]bool{},
		}
	}
	out := &sessionToolState{
		shortCircuitReason: s.shortCircuitReason,
		approvedOrigins:    maps.Clone(s.approvedOrigins),
		approvedFiles:      maps.Clone(s.approvedFiles),
		pendingApprovals:   append([]PendingApproval(nil), s.pendingApprovals...),
		drainedPreviewTurn: s.drainedPreviewTurn,
	}
	if out.approvedOrigins == nil {
		out.approvedOrigins = map[string]bool{}
	}
	if out.approvedFiles == nil {
		out.approvedFiles = map[string]bool{}
	}
	return out
}

type toolkitState struct {
	sessions     map[string]*sessionToolState
	scopeOrigins map[string]map[string]bool // approvalScope -> canonical origin -> true
	approvalSeq  uint64
}

func newToolkitState() *toolkitState {
	return &toolkitState{
		sessions:     map[string]*sessionToolState{},
		scopeOrigins: map[string]map[string]bool{},
	}
}

func (s *toolkitState) clone() *toolkitState {
	out := &toolkitState{
		sessions:     make(map[string]*sessionToolState, len(s.sessions)),
		scopeOrigins: make(map[string]map[string]bool, len(s.scopeOrigins)),
		approvalSeq:  s.approvalSeq,
	}
	for k, v := range s.sessions {
		out.sessions[k] = v.clone()
	}
	for scope, origins := range s.scopeOrigins {
		out.scopeOrigins[scope] = maps.Clone(origins)
	}
	return out
}

func (s *toolkitState) ensureSession(key string) *sessionToolState {
	st := s.sessions[key]
	if st == nil {
		st = &sessionToolState{
			approvedOrigins: map[string]bool{},
			approvedFiles:   map[string]bool{},
		}
		s.sessions[key] = st
	}
	return st
}

// Toolkit 汇总内置浏览器与交互网页预览的全部原生 agent.Tool、审批态、批处理短路状态与斜杠命令。
// 内部采用 copy-on-write atomic.Pointer CAS 管理跨协程状态，严禁持有互斥锁。
type Toolkit struct {
	opts           Options
	svc            atomic.Pointer[deskweb.Service]
	browserEnabled atomic.Bool
	previewEnabled atomic.Bool
	st             atomic.Pointer[toolkitState]
}

// New 构造原生浏览器与交互网页预览工具集。
func New(opts Options) *Toolkit {
	t := &Toolkit{opts: opts}
	t.browserEnabled.Store(true)
	t.previewEnabled.Store(true)
	t.st.Store(newToolkitState())
	if opts.Service != nil {
		t.svc.Store(opts.Service)
	}
	return t
}

// BindService 更新工具集绑定的 *deskweb.Service 实例。
func (t *Toolkit) BindService(svc *deskweb.Service) {
	if t != nil {
		t.svc.Store(svc)
	}
}

// Service 返回当前绑定的 *deskweb.Service。
func (t *Toolkit) Service() *deskweb.Service {
	if t == nil {
		return nil
	}
	return t.svc.Load()
}

// BrowserEnabled 报告内置浏览器原生工具当前是否启用。
func (t *Toolkit) BrowserEnabled() bool {
	if t == nil {
		return false
	}
	if t.opts.BrowserEnabled != nil {
		return t.opts.BrowserEnabled()
	}
	return t.browserEnabled.Load()
}

// SetBrowserEnabled 热切换内置浏览器工具集开关（仅在未注入外部 BrowserEnabled 回调时生效）。
func (t *Toolkit) SetBrowserEnabled(enabled bool) {
	if t != nil {
		t.browserEnabled.Store(enabled)
	}
}

// PreviewEnabled 报告交互网页预览原生工具当前是否启用。
func (t *Toolkit) PreviewEnabled() bool {
	if t == nil {
		return false
	}
	if t.opts.PreviewEnabled != nil {
		return t.opts.PreviewEnabled()
	}
	return t.previewEnabled.Load()
}

// SetPreviewEnabled 热切换交互网页预览工具开关。
func (t *Toolkit) SetPreviewEnabled(enabled bool) {
	if t != nil {
		t.previewEnabled.Store(enabled)
	}
}

// IsToolEnabled 判断指定工具名当前是否处于热启用态，供工具过滤器动态控制工具可见性。
func (t *Toolkit) IsToolEnabled(name string) bool {
	switch strings.TrimSpace(name) {
	case ToolBrowserOpen, ToolBrowserRead, ToolBrowserAct, ToolBrowserTabs, ToolBrowserViewport, ToolBrowserScreenshot:
		return t.BrowserEnabled()
	case ToolPreview:
		return t.PreviewEnabled()
	default:
		return true
	}
}

// BrowserTools 返回内置浏览器的 6 个原生 agent.Tool。
func (t *Toolkit) BrowserTools() []agent.Tool {
	return []agent.Tool{
		&browserOpenTool{tk: t},
		&browserReadTool{tk: t},
		&browserActTool{tk: t},
		&browserTabsTool{tk: t},
		&browserViewportTool{tk: t},
		&browserScreenshotTool{tk: t},
	}
}

// PreviewTools 返回交互网页预览的原生 agent.Tool。
func (t *Toolkit) PreviewTools() []agent.Tool {
	return []agent.Tool{
		&previewTool{tk: t},
	}
}

// AllTools 返回内置浏览器与交互网页预览的全部 7 个原生 agent.Tool。
func (t *Toolkit) AllTools() []agent.Tool {
	out := make([]agent.Tool, 0, 7)
	out = append(out, t.BrowserTools()...)
	out = append(out, t.PreviewTools()...)
	return out
}

// OnTurnStarted 在会话新回合开始时清除上轮残留短路状态。
func (t *Toolkit) OnTurnStarted(sessionID string) {
	t.clearShortCircuit(sessionID)
}

// OnTurnFinished 在会话回合结束时清除本轮批处理短路状态。
func (t *Toolkit) OnTurnFinished(sessionID string) {
	t.clearShortCircuit(sessionID)
}

// OnSessionDeleted 清理被删会话的审批缓存、短路态与预览上下文消费记录。
func (t *Toolkit) OnSessionDeleted(sessionID string) {
	if t == nil {
		return
	}
	rawKey := normalizeSessionKey(sessionID)
	poolKey := normalizeSessionKey(t.resolvePoolSID(sessionID))
	t.mutate(func(next *toolkitState) bool {
		changed := false
		if _, ok := next.sessions[rawKey]; ok {
			delete(next.sessions, rawKey)
			changed = true
		}
		if poolKey != rawKey {
			if _, ok := next.sessions[poolKey]; ok {
				delete(next.sessions, poolKey)
				changed = true
			}
		}
		return changed
	})
}

// DrainPreviewContextForTurn 按 (sessionID, turnID) 每回合仅消费一次待注入模型的 plume.state 变更块。
func (t *Toolkit) DrainPreviewContextForTurn(sessionID, turnID string) string {
	svc := t.Service()
	if t == nil || svc == nil || svc.PreviewStore() == nil || !t.PreviewEnabled() {
		return ""
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return ""
	}
	tid := strings.TrimSpace(turnID)
	if tid != "" {
		shouldDrain := false
		key := normalizeSessionKey(sid)
		t.mutate(func(next *toolkitState) bool {
			st := next.ensureSession(key)
			if st.drainedPreviewTurn == tid {
				shouldDrain = false
				return false
			}
			st.drainedPreviewTurn = tid
			shouldDrain = true
			return true
		})
		if !shouldDrain {
			return ""
		}
	}
	changes := svc.PreviewStore().DrainDirtyStates(sid)
	if len(changes) == 0 {
		return ""
	}
	return FormatPreviewStateChanges(changes)
}

// FormatPreviewStateChanges 将预览脏状态变更格式化为受控体积上限内的 <preview-state-changes> 上下文块。
func FormatPreviewStateChanges(changes []deskweb.PreviewStateChangeSummary) string {
	if len(changes) == 0 {
		return ""
	}
	const (
		header = "<preview-state-changes>\n"
		footer = "</preview-state-changes>"
		suffix = "...[truncated]\n"
	)
	bodyLimit := maxPreviewContextBytes - len(header) - len(footer)
	var body strings.Builder
	for _, ch := range changes {
		rawState := strings.TrimSpace(string(ch.State))
		if rawState == "" || !json.Valid([]byte(rawState)) {
			rawState = "{}"
		}
		title := cmp.Or(strings.TrimSpace(ch.Title), ch.SnapshotID)
		line := fmt.Sprintf("- preview %s (%s) v%d state: %s\n", ch.SnapshotID, title, ch.Version, rawState)
		if body.Len()+len(line) <= bodyLimit {
			body.WriteString(line)
			continue
		}
		if remain := bodyLimit - body.Len() - len(suffix); remain > 0 {
			body.WriteString(clipUTF8Bytes(line, remain))
			body.WriteString(suffix)
		}
		break
	}
	return header + body.String() + footer
}

func (t *Toolkit) loadState() *toolkitState {
	if cur := t.st.Load(); cur != nil {
		return cur
	}
	return newToolkitState()
}

func (t *Toolkit) mutate(fn func(next *toolkitState) bool) {
	for {
		cur := t.st.Load()
		base := newToolkitState()
		if cur != nil {
			base = cur.clone()
		}
		if !fn(base) {
			return
		}
		if t.st.CompareAndSwap(cur, base) {
			return
		}
	}
}

func (t *Toolkit) browserLease() deskweb.Lease {
	if t != nil && t.opts.BrowserLease != nil {
		if l := t.opts.BrowserLease().Normalize(); l.Valid() {
			return l
		}
	}
	return deskweb.Lease{PluginID: deskweb.BrowserPluginID, InstanceGen: 1}
}

func (t *Toolkit) previewLease() deskweb.Lease {
	if t != nil && t.opts.PreviewLease != nil {
		if l := t.opts.PreviewLease().Normalize(); l.Valid() {
			return l
		}
	}
	return deskweb.Lease{PluginID: deskweb.PreviewPluginID, InstanceGen: 1}
}

func (t *Toolkit) resolveSessionID(ctx context.Context, tc *agent.ToolContext) string {
	if tc != nil && strings.TrimSpace(tc.SessionID) != "" {
		return strings.TrimSpace(tc.SessionID)
	}
	return agent.SessionIDFromContext(ctx)
}

func (t *Toolkit) resolvePoolSID(sessionID string) string {
	sid := strings.TrimSpace(sessionID)
	if svc := t.Service(); svc != nil && svc.BrowserManager() != nil && sid != "" {
		poolSID, _ := svc.BrowserManager().ResolveActor(sid, "", "")
		return poolSID
	}
	return sid
}

func (t *Toolkit) resolveActor(sessionID, explicitID, explicitLabel string) (string, deskweb.AgentActor) {
	if svc := t.Service(); svc != nil && svc.BrowserManager() != nil {
		return svc.BrowserManager().ResolveActor(sessionID, explicitID, explicitLabel)
	}
	sid := normalizeSessionKey(sessionID)
	return sid, deskweb.AgentActor{ID: cmp.Or(strings.TrimSpace(explicitID), sid), Label: strings.TrimSpace(explicitLabel)}
}

func (t *Toolkit) resolveCWD(tc *agent.ToolContext, sessionID string) string {
	if tc != nil && strings.TrimSpace(tc.Scope.CWD) != "" {
		return strings.TrimSpace(tc.Scope.CWD)
	}
	if t != nil && t.opts.ResolveSessionCWD != nil {
		return strings.TrimSpace(t.opts.ResolveSessionCWD(sessionID))
	}
	return ""
}

func (t *Toolkit) resolveDataDir(tc *agent.ToolContext) string {
	if tc != nil && strings.TrimSpace(tc.Scope.DataDir) != "" {
		return strings.TrimSpace(tc.Scope.DataDir)
	}
	return strings.TrimSpace(t.opts.DataDir)
}

func (t *Toolkit) resolveSurfaceID(poolSID string) string {
	if t != nil && t.opts.ResolveSurfaceID != nil {
		if s := strings.TrimSpace(t.opts.ResolveSurfaceID(poolSID)); s != "" {
			return s
		}
	}
	return deskweb.BrowserPanelKind
}

func (t *Toolkit) buildImageContent(tc *agent.ToolContext, name string, pngBytes []byte) (llm.Content, string) {
	if len(pngBytes) == 0 {
		return llm.Content{}, ""
	}
	cleanName := cmp.Or(sanitizeSingleLine(name, 80), "screenshot.png")
	if !strings.HasSuffix(strings.ToLower(cleanName), ".png") {
		cleanName += ".png"
	}
	block := llm.Content{Type: "image", MediaType: "image/png", Name: cleanName}
	if dataDir := t.resolveDataDir(tc); dataDir != "" {
		if relPath, optMT, _, err := llm.SaveMediaAsset(llm.MediaRoot(dataDir), cleanName, pngBytes, "image/png"); err == nil && relPath != "" {
			block.MediaType = optMT
			block.Path = relPath
			return block, relPath
		}
	}
	block.Data = base64.StdEncoding.EncodeToString(pngBytes)
	return block, ""
}

func normalizeSessionKey(sessionID string) string {
	return cmp.Or(strings.TrimSpace(sessionID), "_default")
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
	return string([]rune(out)[:maxRunes])
}

func clipUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
