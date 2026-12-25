// tool_session.go 承载外部引擎单回合内 mcpbridge 与 TurnAcc 共享的权威工具边界（ToolSession）：
// 维护单一 ToolNameCodec 双向映射、结构化服务前缀解包、权威执行账本与单身份 CallID 认领。
package mcpbridge

import (
	"bytes"
	"cmp"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
)

// HostToolExec 记录单次经 mcpbridge 在宿主进程内执行的权威工具调用及完整无损输出。
type HostToolExec struct {
	HostCallID    string
	EngineCallID  string
	CanonicalName string
	WireName      string
	NormInput     string
	Input         json.RawMessage
	StartedAtMs   int64
	FinishedAtMs  int64
	DurationMs    int64
	Output        agent.ToolOutput
	AnsweredBy    string
	Done          bool
	claimed       bool
}

type announcedEngineCall struct {
	engineCallID string
	canonical    string
	normInput    string
	adopted      bool
}

// ToolSession 绑定外部引擎单个活跃回合，作为 mcpbridge 执行层与 TurnAcc 时间线层的单一工具事实源。
// 所有方法并发安全，可在 mcpbridge HTTP 协程与外部引擎事件协程之间共享。
type ToolSession struct {
	mu              sync.Mutex
	serverName      string
	wireToCanonical map[string]string
	canonicalToWire map[string]string
	sortedWires     []string
	announced       []*announcedEngineCall
	execs           []*HostToolExec
	onOutputDelta   func(callID, chunk string)
	onCallAnnounced func(callID, canonicalTool string, input json.RawMessage)
}

// NewToolSession 使用本回合 MCP 服务名与初始可见工具定义构造回合工具会话。
func NewToolSession(serverName string, defs []llm.ToolDefinition) *ToolSession {
	ts := &ToolSession{
		serverName:      cmp.Or(strings.TrimSpace(serverName), DefaultServerName),
		wireToCanonical: make(map[string]string, len(defs)),
		canonicalToWire: make(map[string]string, len(defs)),
	}
	if len(defs) > 0 {
		ts.SyncTools(defs)
	}
	return ts
}

// ServerName 返回本回合暴露给外部引擎的 MCP 服务器名称。
func (s *ToolSession) ServerName() string {
	if s == nil {
		return DefaultServerName
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.serverName
}

// SyncTools 基于当前可见工具定义构建 ToolNameCodec，并将新增的 wire↔canonical 映射并入本回合解码表。
func (s *ToolSession) SyncTools(defs []llm.ToolDefinition) *llm.ToolNameCodec {
	codec := llm.NewToolNameCodec(defs, nil)
	if s == nil || len(defs) == 0 {
		return codec
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for _, def := range defs {
		canonical := strings.TrimSpace(def.Name)
		if canonical == "" {
			continue
		}
		wire := codec.Encode(canonical)
		if wire == "" {
			continue
		}
		if s.wireToCanonical[wire] != canonical {
			s.wireToCanonical[wire] = canonical
			changed = true
		}
		if s.canonicalToWire[canonical] != wire {
			s.canonicalToWire[canonical] = wire
		}
	}
	if changed {
		s.rebuildSortedWiresLocked()
	}
	return codec
}

func (s *ToolSession) rebuildSortedWiresLocked() {
	wires := make([]string, 0, len(s.wireToCanonical))
	for wire := range s.wireToCanonical {
		wires = append(wires, wire)
	}
	// 长 wire 名优先匹配，防止短后缀抢先截断包含下划线或连字符的完整编码名。
	slices.SortFunc(wires, func(a, b string) int {
		if len(a) != len(b) {
			return cmp.Compare(len(b), len(a))
		}
		return cmp.Compare(a, b)
	})
	s.sortedWires = wires
}

// SetOutputDeltaHandler 注入宿主工具执行期间的实时进度输出回调（供 TurnAcc 转发到界面）。
func (s *ToolSession) SetOutputDeltaHandler(fn func(callID, chunk string)) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.onOutputDelta = fn
	s.mu.Unlock()
}

// SetCallAnnouncedHandler 注入外部引擎宣告宿主 MCP 工具调用后的回调，用于签发一次性审批核销凭证。
func (s *ToolSession) SetCallAnnouncedHandler(fn func(callID, canonicalTool string, input json.RawMessage)) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.onCallAnnounced = fn
	s.mu.Unlock()
}

// EmitHostOutputDelta 在锁外安全派发单次宿主工具的实时进度输出。
func (s *ToolSession) EmitHostOutputDelta(callID, chunk string) {
	if s == nil || callID == "" || chunk == "" {
		return
	}
	s.mu.Lock()
	fn := s.onOutputDelta
	s.mu.Unlock()
	if fn != nil {
		fn(callID, chunk)
	}
}

// ResolveExternalToolName 将外部引擎流式事件上报的 (mcpServer, rawToolName) 解析为 Plume 规范工具名。
// 返回 isPlumeMCP=true 表示该调用归属本回合宿主 MCP 工具桥。
func (s *ToolSession) ResolveExternalToolName(mcpServer, rawName string) (canonical string, isPlumeMCP bool) {
	raw := strings.TrimSpace(rawName)
	if raw == "" || s == nil {
		return raw, false
	}
	srv := strings.TrimSpace(mcpServer)

	s.mu.Lock()
	defer s.mu.Unlock()

	if srv != "" {
		if !strings.EqualFold(srv, s.serverName) {
			return raw, false
		}
		if c, ok := s.lookupWireOrCanonicalLocked(raw); ok {
			return c, true
		}
		return raw, true
	}

	if c, ok := s.lookupWireOrCanonicalLocked(raw); ok {
		return c, true
	}
	for _, wire := range s.sortedWires {
		if unwrapServerPrefixedWire(raw, s.serverName, wire) {
			return s.wireToCanonical[wire], true
		}
	}
	return raw, false
}

func (s *ToolSession) lookupWireOrCanonicalLocked(name string) (string, bool) {
	if c, ok := s.wireToCanonical[name]; ok {
		return c, true
	}
	if _, ok := s.canonicalToWire[name]; ok {
		return name, true
	}
	for wire, c := range s.wireToCanonical {
		if strings.EqualFold(wire, name) {
			return c, true
		}
	}
	return "", false
}

// unwrapServerPrefixedWire 结构化识别 `<[mcp<sep>]<serverName><sep><wire>>` 命名包装，
// 不硬编码各家 CLI 的分隔符表，同时拒绝第三方同名 MCP 服务（如 mcp__github__<wire>）。
func unwrapServerPrefixedWire(raw, serverName, wire string) bool {
	if len(raw) <= len(wire) || serverName == "" {
		return false
	}
	if !strings.EqualFold(raw[len(raw)-len(wire):], wire) {
		return false
	}
	beforeWire := raw[:len(raw)-len(wire)]
	trimmed := strings.TrimRightFunc(beforeWire, isToolNameDelimiter)
	if len(trimmed) == len(beforeWire) || len(trimmed) < len(serverName) {
		return false
	}
	if !strings.EqualFold(trimmed[len(trimmed)-len(serverName):], serverName) {
		return false
	}
	head := trimmed[:len(trimmed)-len(serverName)]
	if head == "" {
		return true
	}
	cleanHead := strings.TrimRightFunc(head, isToolNameDelimiter)
	if len(cleanHead) == len(head) {
		return false
	}
	return strings.EqualFold(cleanHead, "mcp")
}

func isToolNameDelimiter(r rune) bool {
	return r == '_' || r == '-' || r == ':' || r == '/' || r == '.'
}

// AnnounceEngineCall 在外部引擎上报 tool_use_start/tool_start 时登记在途 Plume MCP 调用，
// 供随后的 mcpbridge 执行直接认领同一 CallID，或在 HTTP 抢跑时提前建立双向关联；
// 仅对本回合实际暴露在 canonicalToWire 中的宿主工具触发 onCallAnnounced，防止伪造非宿主工具签发免审凭证。
func (s *ToolSession) AnnounceEngineCall(engineCallID, canonicalName string, input json.RawMessage) {
	if s == nil {
		return
	}
	cid := strings.TrimSpace(engineCallID)
	canon := strings.TrimSpace(canonicalName)
	if cid == "" || canon == "" {
		return
	}
	normIn := canonicalizeToolInputJSON(input)

	var (
		notifyFn     func(callID, canonicalTool string, input json.RawMessage)
		shouldNotify bool
	)
	s.mu.Lock()
	_, knownTool := s.canonicalToWire[canon]
	notifyFn = s.onCallAnnounced

	foundExisting := false
	for _, existing := range s.announced {
		if existing.engineCallID == cid {
			foundExisting = true
			prevNorm := existing.normInput
			existing.canonical = canon
			if normIn != "" {
				existing.normInput = normIn
			}
			s.tryLinkUnboundExecLocked(cid, canon, existing.normInput)
			if knownTool && normIn != "" && normIn != prevNorm {
				shouldNotify = true
			}
			break
		}
	}
	if !foundExisting {
		if knownTool {
			shouldNotify = true
		}
		if s.tryLinkUnboundExecLocked(cid, canon, normIn) {
			s.announced = append(s.announced, &announcedEngineCall{
				engineCallID: cid,
				canonical:    canon,
				normInput:    normIn,
				adopted:      true,
			})
		} else {
			s.announced = append(s.announced, &announcedEngineCall{
				engineCallID: cid,
				canonical:    canon,
				normInput:    normIn,
			})
		}
	}
	s.mu.Unlock()

	if shouldNotify && notifyFn != nil {
		notifyFn(cid, canon, bytes.Clone(input))
	}
}

func (s *ToolSession) tryLinkUnboundExecLocked(engineCallID, canonicalName, normIn string) bool {
	for _, ex := range s.execs {
		if ex.EngineCallID == engineCallID {
			return true
		}
	}
	if normIn != "" {
		for _, ex := range s.execs {
			if ex.EngineCallID == "" && !ex.claimed && ex.CanonicalName == canonicalName && ex.NormInput == normIn {
				ex.EngineCallID = engineCallID
				return true
			}
		}
	}
	for _, ex := range s.execs {
		if ex.EngineCallID == "" && !ex.claimed && ex.CanonicalName == canonicalName {
			ex.EngineCallID = engineCallID
			return true
		}
	}
	return false
}

// BeginHostExec 在 mcpbridge 即将执行宿主工具前登记权威执行条目，并优先认领外部引擎已宣告的 CallID。
func (s *ToolSession) BeginHostExec(canonicalName, wireName string, input json.RawMessage, fallbackCallID string) (*HostToolExec, string) {
	canon := strings.TrimSpace(canonicalName)
	normIn := canonicalizeToolInputJSON(input)
	nowMs := time.Now().UnixMilli()
	if s == nil {
		ex := &HostToolExec{
			HostCallID:    fallbackCallID,
			CanonicalName: canon,
			WireName:      strings.TrimSpace(wireName),
			NormInput:     normIn,
			Input:         bytes.Clone(input),
			StartedAtMs:   nowMs,
		}
		return ex, fallbackCallID
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	adoptedID := s.adoptAnnouncedCallLocked(canon, normIn)
	callID := cmp.Or(adoptedID, fallbackCallID)
	ex := &HostToolExec{
		HostCallID:    callID,
		EngineCallID:  adoptedID,
		CanonicalName: canon,
		WireName:      strings.TrimSpace(wireName),
		NormInput:     normIn,
		Input:         bytes.Clone(input),
		StartedAtMs:   nowMs,
	}
	s.execs = append(s.execs, ex)
	return ex, callID
}

func (s *ToolSession) adoptAnnouncedCallLocked(canonicalName, normIn string) string {
	if normIn != "" {
		for _, a := range s.announced {
			if !a.adopted && a.canonical == canonicalName && a.normInput == normIn {
				a.adopted = true
				return a.engineCallID
			}
		}
	}
	for _, a := range s.announced {
		if !a.adopted && a.canonical == canonicalName && a.normInput == "" {
			a.adopted = true
			return a.engineCallID
		}
	}
	for _, a := range s.announced {
		if !a.adopted && a.canonical == canonicalName {
			a.adopted = true
			return a.engineCallID
		}
	}
	return ""
}

// FinishHostExec 在 mcpbridge 写入 HTTP 响应前提交完整无损的 agent.ToolOutput 与审批应答方，形成严格的 happens-before 屏障。
func (s *ToolSession) FinishHostExec(exec *HostToolExec, out agent.ToolOutput, answeredBy string) {
	if exec == nil {
		return
	}
	nowMs := time.Now().UnixMilli()
	cloned := cloneToolOutput(out)
	ans := strings.TrimSpace(answeredBy)
	if s == nil {
		exec.Output = cloned
		exec.AnsweredBy = ans
		exec.FinishedAtMs = nowMs
		exec.DurationMs = max(int64(0), nowMs-exec.StartedAtMs)
		exec.Done = true
		return
	}
	s.mu.Lock()
	exec.Output = cloned
	exec.AnsweredBy = ans
	exec.FinishedAtMs = nowMs
	exec.DurationMs = max(int64(0), nowMs-exec.StartedAtMs)
	exec.Done = true
	s.mu.Unlock()
}

// ClaimHostExec 在外部引擎上报 tool_done 时按精确 EngineCallID、规范化入参或同工具保序认领宿主权威结果。
func (s *ToolSession) ClaimHostExec(engineCallID, canonicalName string, input json.RawMessage) (HostToolExec, bool) {
	if s == nil {
		return HostToolExec{}, false
	}
	cid := strings.TrimSpace(engineCallID)
	canon := strings.TrimSpace(canonicalName)
	normIn := canonicalizeToolInputJSON(input)

	s.mu.Lock()
	defer s.mu.Unlock()

	if cid != "" {
		for _, ex := range s.execs {
			if !ex.claimed && ex.Done && ex.EngineCallID == cid {
				ex.claimed = true
				return *ex, true
			}
		}
	}
	if canon != "" && normIn != "" {
		for _, ex := range s.execs {
			if !ex.claimed && ex.Done && ex.CanonicalName == canon && ex.NormInput == normIn {
				ex.claimed = true
				return *ex, true
			}
		}
	}
	if canon != "" {
		for _, ex := range s.execs {
			if !ex.claimed && ex.Done && ex.CanonicalName == canon {
				ex.claimed = true
				return *ex, true
			}
		}
	}
	return HostToolExec{}, false
}

// canonicalizeToolInputJSON 将合法 JSON 参数规范化为键有序紧凑串，消除外部 CLI 重排字段或空白带来的误失配。
func canonicalizeToolInputJSON(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	var parsed any
	if err := json.Unmarshal(trimmed, &parsed); err != nil {
		return string(trimmed)
	}
	canon, err := json.Marshal(parsed)
	if err != nil {
		return string(trimmed)
	}
	return string(canon)
}

func cloneToolOutput(out agent.ToolOutput) agent.ToolOutput {
	cp := out
	if len(out.Details) > 0 {
		cp.Details = bytes.Clone(out.Details)
	}
	if len(out.Images) > 0 {
		cp.Images = slices.Clone(out.Images)
	}
	cp.Changes = agent.CloneFileChangeRef(out.Changes)
	return cp
}
