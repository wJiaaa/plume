// native_and_peer.go 定义可挂载视图槽位呈现形态校验、同伴会话互通（sessions.peer）与流式原生终端（terminal.stream）契约。
package pluginapi

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/internal/manifestcheck"
	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

// UISlotPresentation 表示可挂载视图槽位显式声明的宿主呈现形态（隔离 HTML 或原生 TSX 视图）。
type UISlotPresentation string

// PresentationHTML 与 PresentationTSX 定义视图槽位允许显式声明的呈现形态。
const (
	PresentationHTML UISlotPresentation = "html"
	PresentationTSX  UISlotPresentation = "tsx"
)

// ValidUISlotPresentation 报告 p 是否为合法的视图槽位显式呈现形态枚举值。
func ValidUISlotPresentation(p UISlotPresentation) bool {
	return p == PresentationHTML || p == PresentationTSX
}

// IsMountableViewSlot 报告 k 是否属于第一层可挂载视图槽位（外置插件须提供隔离 HTML 入口或受支持的 TSX 入口，内置可信插件由宿主静态绑定承载）。
func IsMountableViewSlot(k UISlotKind) bool {
	switch k {
	case UISlotPage, UISlotPanel, UISlotSettings, UISlotToolCard, UISlotRequestCard,
		UISlotCodeBlock, UISlotDocumentViewer, UISlotConversationCard:
		return true
	default:
		return false
	}
}

// SupportsUISlotPresentation 报告槽位类型 kind 是否支持显式声明的呈现形态 pres。
// 这是清单校验与宿主挂载分发的唯一权威能力矩阵：document_viewer 依赖只读文件流预览，仅支持 html，不支持 tsx；
// modal、page_sidebar 与 page_header 仅支持 tsx（内置可信 page_sidebar 可省略 presentation 走宿主静态绑定，page_header 一律要求显式 tsx）。
func SupportsUISlotPresentation(kind UISlotKind, pres UISlotPresentation) bool {
	switch pres {
	case PresentationHTML:
		return IsMountableViewSlot(kind)
	case PresentationTSX:
		switch kind {
		case UISlotPage, UISlotPageSidebar, UISlotPageHeader, UISlotPanel, UISlotSettings, UISlotModal,
			UISlotToolCard, UISlotRequestCard, UISlotCodeBlock,
			UISlotConversationCard:
			return true
		default:
			return false
		}
	default:
		return false
	}
}

// TSXSupportedSlots 返回当前契约矩阵支持 presentation="tsx" 的全部槽位类型有序副本（共 10 类，含 page_sidebar 与 page_header，不含 document_viewer）。
func TSXSupportedSlots() []UISlotKind {
	return []UISlotKind{
		UISlotPage,
		UISlotPageSidebar,
		UISlotPageHeader,
		UISlotPanel,
		UISlotSettings,
		UISlotModal,
		UISlotToolCard,
		UISlotRequestCard,
		UISlotCodeBlock,
		UISlotConversationCard,
	}
}

// validateUISlotOwnedSessionLinks 校验 handlesOwnedSessionLinks 仅可用于单个 page 槽位，避免独立会话深链路由歧义。
func validateUISlotOwnedSessionLinks(slots []UISlotDecl) error {
	handled := false
	for _, s := range slots {
		if !s.HandlesOwnedSessionLinks {
			continue
		}
		if s.Kind != UISlotPage {
			return fmt.Errorf("uiSlot %q (%s) must not declare handlesOwnedSessionLinks", s.ID, s.Kind)
		}
		if handled {
			return fmt.Errorf("uiSlot %q duplicates handlesOwnedSessionLinks page declaration", s.ID)
		}
		handled = true
	}
	return nil
}

// validateUISlotPresentation 校验单个 UISlotDecl 的 presentation 与 entry/kind 组合约束。
func validateUISlotPresentation(s UISlotDecl) error {
	if s.Presentation != "" && !ValidUISlotPresentation(s.Presentation) {
		return fmt.Errorf("uiSlot %q has invalid presentation %q", s.ID, s.Presentation)
	}
	if s.Presentation == PresentationHTML {
		if !SupportsUISlotPresentation(s.Kind, PresentationHTML) {
			return fmt.Errorf("uiSlot %q (%s) does not support html presentation", s.ID, s.Kind)
		}
		if s.Entry == "" || !strings.HasSuffix(s.Entry, ".html") {
			return fmt.Errorf("uiSlot %q (html) requires .html entry", s.ID)
		}
	}
	if s.Presentation == PresentationTSX {
		if !SupportsUISlotPresentation(s.Kind, PresentationTSX) {
			return fmt.Errorf("uiSlot %q (%s) does not support tsx presentation", s.ID, s.Kind)
		}
		if s.Entry == "" || (!strings.HasSuffix(s.Entry, ".tsx") && !strings.HasSuffix(s.Entry, ".ts")) {
			return fmt.Errorf("uiSlot %q (tsx) requires .tsx or .ts entry under ui/", s.ID)
		}
	}
	if s.Presentation == "" && s.Entry != "" && !strings.HasSuffix(s.Entry, ".html") {
		return fmt.Errorf("uiSlot %q non-html entry %q requires explicit presentation", s.ID, s.Entry)
	}
	switch s.Kind {
	case UISlotStartPaneItem, UISlotSidebarFooter:
		if s.Entry != "" {
			return fmt.Errorf("uiSlot %q (%s) must not declare html entry", s.ID, s.Kind)
		}
	case UISlotModal, UISlotPageSidebar:
		if s.Entry != "" && s.Presentation != PresentationTSX {
			return fmt.Errorf("uiSlot %q (%s) must not declare non-tsx entry", s.ID, s.Kind)
		}
	case UISlotPageHeader:
		if s.Presentation != PresentationTSX {
			return fmt.Errorf("uiSlot %q (%s) requires tsx presentation", s.ID, s.Kind)
		}
	}
	return nil
}

// validateExternalUISlots 校验外置插件的第一层可挂载视图槽位必须提供隔离 HTML 或受支持的 TSX 入口，
// 且外置 modal、page_sidebar 与 page_header 槽位必须显式声明 tsx 呈现形态。
func validateExternalUISlots(slots []UISlotDecl) error {
	for _, s := range slots {
		if IsMountableViewSlot(s.Kind) && s.Entry == "" {
			return fmt.Errorf("external uiSlot %q (%s) requires html or tsx entry", s.ID, s.Kind)
		}
		if (s.Kind == UISlotModal || s.Kind == UISlotPageSidebar || s.Kind == UISlotPageHeader) && s.Presentation != PresentationTSX {
			return fmt.Errorf("external uiSlot %q (%s) requires tsx presentation", s.ID, s.Kind)
		}
	}
	return nil
}

// CapSessionPeer 授权插件遵循统一谱系可见性规则列举、只读、发信、治理及查询同伴会话回执（sessions.peer）。
const CapSessionPeer Capability = "sessions.peer"

// PeerActionList 等常量定义 sessions.peer 能力路由支持的全部权威动作名。
const (
	PeerActionList     = "list"
	PeerActionRead     = "read"
	PeerActionSend     = "send"
	PeerActionReceipts = "receipts"
	PeerActionStats    = "stats"
	PeerActionDetach   = "detach"
	PeerActionSearch   = "search"
	PeerActionStop     = "stop"
)

// PeerFateQueued 等常量定义跨会话来信回执的权威状态字符串与默认保留上限。
const (
	PeerFateQueued   = "queued"
	PeerFateAwaiting = "awaiting"
	PeerFateHeld     = "held"
	PeerFateRead     = "read"
	PeerFateReplied  = "replied"
	PeerFateRefused  = "refused"
	PeerFateClosed   = "closed"
	PeerFatesKept    = 500
)

// PeerSelfContext 描述发起同伴会话操作的当前调用会话身份与派生来源上下文。
type PeerSelfContext struct {
	SessionID      string `json:"sessionId"`
	Address        string `json:"address,omitempty"`
	Name           string `json:"name,omitempty"`
	Title          string `json:"title,omitempty"`
	OriginID       string `json:"originId,omitempty"`
	OriginAddress  string `json:"originAddress,omitempty"`
	OriginTitle    string `json:"originTitle,omitempty"`
	ReportBack     bool   `json:"reportBack,omitempty"`
	CallIn         string `json:"callIn,omitempty"`
	WorktreeBranch string `json:"worktreeBranch,omitempty"`
}

// PeerSessionInfo 描述对当前会话可见的单条同伴会话状态与运行摘要。
type PeerSessionInfo struct {
	ID            string `json:"id"`
	Address       string `json:"address"`
	Name          string `json:"name,omitempty"`
	Title         string `json:"title,omitempty"`
	Linked        bool   `json:"linked,omitempty"`
	Status        string `json:"status"`
	StatusLabel   string `json:"statusLabel,omitempty"`
	WaitingReason string `json:"waitingReason,omitempty"`
	CurrentTodo   string `json:"currentTodo,omitempty"`
	ProjectID     string `json:"projectId,omitempty"`
	CWD           string `json:"cwd,omitempty"`
	UpdatedAtUnix int64  `json:"updatedAtUnix,omitempty"`
}

// PeerListRequest 描述分页检索可见同伴会话列表的请求载荷（sessions.peer/list）。
type PeerListRequest struct {
	Linked bool   `json:"linked,omitempty"`
	Offset int    `json:"offset,omitempty"`
	Limit  int    `json:"limit,omitempty"`
	Query  string `json:"query,omitempty"`
}

// PeerListResponse 描述可见同伴会话分页检索的响应载荷（sessions.peer/list）。
type PeerListResponse struct {
	Self    PeerSelfContext   `json:"self"`
	Items   []PeerSessionInfo `json:"items"`
	Total   int               `json:"total"`
	Offset  int               `json:"offset"`
	Limit   int               `json:"limit"`
	HasMore bool              `json:"hasMore"`
}

// PeerReadRequest 描述无打扰分页只读目标同伴会话消息历史的请求载荷（sessions.peer/read）。
type PeerReadRequest struct {
	To       string `json:"to"`
	Start    string `json:"start,omitempty"`
	Offset   int    `json:"offset,omitempty"`
	Limit    int    `json:"limit,omitempty"`
	MaxChars int    `json:"maxChars,omitempty"`
	Query    string `json:"query,omitempty"`
}

// PeerReadMessage 描述分页只读结果中的单条消息记录。
type PeerReadMessage struct {
	Seq           int    `json:"seq"`
	Role          string `json:"role"`
	Text          string `json:"text"`
	CreatedAtUnix int64  `json:"createdAtUnix,omitempty"`
	Truncated     bool   `json:"truncated,omitempty"`
}

// PeerReadResponse 描述目标同伴会话分页只读的元信息、消息条目与格式化文本（sessions.peer/read）。
type PeerReadResponse struct {
	SessionID     string            `json:"sessionId"`
	Address       string            `json:"address,omitempty"`
	Label         string            `json:"label,omitempty"`
	Title         string            `json:"title,omitempty"`
	Start         string            `json:"start"`
	Offset        int               `json:"offset"`
	Returned      int               `json:"returned"`
	TotalMatched  int               `json:"totalMatched"`
	TotalMessages int               `json:"totalMessages"`
	HasMore       bool              `json:"hasMore"`
	NextOffset    int               `json:"nextOffset,omitempty"`
	Messages      []PeerReadMessage `json:"messages"`
	Formatted     string            `json:"formatted,omitempty"`
}

// PeerSendRequest 描述向可见同伴会话投递单向来信的请求载荷（sessions.peer/send）。
type PeerSendRequest struct {
	To      string `json:"to"`
	Message string `json:"message"`
}

// PeerSendResponse 描述单向跨会话来信被宿主受理后的投递回执（sessions.peer/send）。
type PeerSendResponse struct {
	LetterID    string `json:"letterId"`
	FromSession string `json:"fromSession"`
	ToSession   string `json:"toSession"`
	ToAddress   string `json:"toAddress,omitempty"`
	ToLabel     string `json:"toLabel,omitempty"`
	ToName      string `json:"toName,omitempty"`
	Preview     string `json:"preview,omitempty"`
	Fate        string `json:"fate"`
	Reason      string `json:"reason,omitempty"`
	SentAtUnix  int64  `json:"sentAtUnix,omitempty"`
}

// PeerReceiptsRequest 描述按会话或来信 ID 批量查询跨会话投递回执的请求载荷（sessions.peer/receipts）。
type PeerReceiptsRequest struct {
	SessionID string   `json:"sessionId,omitempty"`
	LetterIDs []string `json:"letterIds,omitempty"`
	Limit     int      `json:"limit,omitempty"`
}

// PeerReceipt 描述单条跨会话来信的最新投递命运与状态快照。
type PeerReceipt struct {
	LetterID      string `json:"letterId"`
	FromSession   string `json:"fromSession"`
	ToSession     string `json:"toSession"`
	ToLabel       string `json:"toLabel,omitempty"`
	ToName        string `json:"toName,omitempty"`
	Preview       string `json:"preview,omitempty"`
	Fate          string `json:"fate"`
	Reason        string `json:"reason,omitempty"`
	UpdatedAtUnix int64  `json:"updatedAtUnix,omitempty"`
}

// PeerReceiptsResponse 描述跨会话来信投递回执列表响应（sessions.peer/receipts）。
type PeerReceiptsResponse struct {
	Receipts []PeerReceipt `json:"receipts"`
}

// CapTerminalStream 授权插件向宿主原生终端控件推送双向 PTY 字节流与窗口尺寸控制（terminal.stream）。
const CapTerminalStream Capability = "terminal.stream"

const (
	// MaxTerminalChunkBytes 限制单次 terminal.stream/write_output 与 input 事件的原始字节上限（180 KiB，与 process.stdio 同规格）。
	MaxTerminalChunkBytes = 180 * 1024
	// MaxTerminalWindowBytes 限制单条逻辑终端在宿主侧待消费输出的缓冲高水位（256 KiB）。
	MaxTerminalWindowBytes = 256 * 1024
	// MaxTerminalsPerPlugin 限制单个插件实例同时打开的活跃逻辑终端数量上限。
	MaxTerminalsPerPlugin = 16
	// MaxTerminalsGlobal 限制全宿主同时打开的活跃逻辑终端数量上限。
	MaxTerminalsGlobal = 32
	// MaxTerminalTailLines 限制 PlumeHost.captureTerminalTail 单次截取的最大行数。
	MaxTerminalTailLines = 500
)

// TerminalStreamOpenRequest 描述插件申请打开一条逻辑终端流的请求载荷（terminal.stream/open）。
type TerminalStreamOpenRequest struct {
	StreamID string `json:"streamId"`
	Title    string `json:"title,omitempty"`
	Cols     int    `json:"cols,omitempty"`
	Rows     int    `json:"rows,omitempty"`
}

// TerminalStreamWriteRequest 描述插件向宿主推送原始终端输出字节块的请求载荷（terminal.stream/write_output）。
type TerminalStreamWriteRequest struct {
	StreamID   string `json:"streamId"`
	DataBase64 string `json:"dataBase64"`
}

// TerminalStreamCloseRequest 描述插件主动结束逻辑终端流的请求载荷（terminal.stream/close）。
type TerminalStreamCloseRequest struct {
	StreamID string `json:"streamId"`
	ExitCode int    `json:"exitCode,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// TerminalStreamEvent 是宿主发往插件的 terminal.stream_event 下行流事件载荷（用户输入、尺寸变更与断开通知）。
type TerminalStreamEvent struct {
	StreamID   string `json:"streamId"`
	Kind       string `json:"kind"`
	DataBase64 string `json:"dataBase64,omitempty"`
	Cols       int    `json:"cols,omitempty"`
	Rows       int    `json:"rows,omitempty"`
}

// ValidTerminalStreamEventKind 报告 kind 是否为支持的 terminal.stream_event 下行事件类型。
func ValidTerminalStreamEventKind(kind string) bool {
	switch kind {
	case "input", "resize", "detach":
		return true
	default:
		return false
	}
}

// DecodeTerminalStreamEvent 严格解码宿主发往插件的 terminal.stream_event 通知载荷。
func DecodeTerminalStreamEvent(raw json.RawMessage) (TerminalStreamEvent, error) {
	req := []string{"streamId", "kind"}
	opt := []string{"dataBase64", "cols", "rows"}
	root, err := parseWireObject(raw, CodeInvalidArgument, "terminal.stream_event", req, opt)
	if err != nil {
		return TerminalStreamEvent{}, err
	}
	r := strictjson.FieldReader{Node: root}
	ev := TerminalStreamEvent{
		StreamID:   r.ReqStr("streamId"),
		Kind:       r.ReqStr("kind"),
		DataBase64: r.OptStr("dataBase64"),
	}
	if r.Err != nil {
		return TerminalStreamEvent{}, NewError(CodeInvalidArgument, "terminal.stream_event: "+r.Err.Error())
	}
	if !manifestcheck.IsValidOpaqueRef(ev.StreamID) || !ValidTerminalStreamEventKind(ev.Kind) {
		return TerminalStreamEvent{}, NewError(CodeInvalidArgument, "invalid terminal.stream_event streamId or kind")
	}
	if len(ev.DataBase64) > MaxPayloadBytes {
		return TerminalStreamEvent{}, NewError(CodeInvalidArgument, "terminal.stream_event payload exceeds 256 KiB limit")
	}
	if v, ok, err := root.OptInt64("cols"); err != nil {
		return TerminalStreamEvent{}, NewError(CodeInvalidArgument, "terminal.stream_event cols: "+err.Error())
	} else if ok {
		if v < 0 || v > 1000 {
			return TerminalStreamEvent{}, NewError(CodeInvalidArgument, "terminal.stream_event cols out of range")
		}
		ev.Cols = int(v)
	}
	if v, ok, err := root.OptInt64("rows"); err != nil {
		return TerminalStreamEvent{}, NewError(CodeInvalidArgument, "terminal.stream_event rows: "+err.Error())
	} else if ok {
		if v < 0 || v > 1000 {
			return TerminalStreamEvent{}, NewError(CodeInvalidArgument, "terminal.stream_event rows out of range")
		}
		ev.Rows = int(v)
	}
	return ev, nil
}

// IsValidTerminalStreamID 校验逻辑终端流 ID 是否符合非空不透明标识规范。
func IsValidTerminalStreamID(id string) bool {
	trimmed := strings.TrimSpace(id)
	return trimmed != "" && manifestcheck.IsValidOpaqueRef(trimmed)
}

// ContextSectionView 向插件暴露其自身名下已生效上下文段的最小摘要视图（严禁暴露宿主或其他插件段落）。
type ContextSectionView struct {
	Key      string `json:"key"`
	Lifetime string `json:"lifetime,omitempty"`
	Bytes    int    `json:"bytes"`
}

// ModelContextMessageView 表示仅在插件获授 sessions.read 且非隔离上下文时按需投影的只读历史消息摘要。
type ModelContextMessageView struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

// ModelContextView 是 v2.13 model.context 同步拦截请求的最小必要只读视图载荷。
// 宿主默认仅下发会话与作用域摘要、当前可见工具名与该插件自有已生效段落摘要；
// 仅当插件显式获授 sessions.read 且会话未开启 IsolatedContext 时才按需填充 Messages。
type ModelContextView struct {
	SessionID      string                    `json:"sessionId,omitempty"`
	TurnID         string                    `json:"turnId,omitempty"`
	Scope          string                    `json:"scope,omitempty"`
	ReadOnly       bool                      `json:"readOnly,omitempty"`
	ToolNames      []string                  `json:"toolNames,omitempty"`
	OwnSections    []ContextSectionView      `json:"ownSections,omitempty"`
	Messages       []ModelContextMessageView `json:"messages,omitempty"`
	InputTruncated bool                      `json:"inputTruncated,omitempty"`
}

// ContextContribution 表示插件在自有命名空间（plugin/<pluginID>/<key>）下声明的单条上下文贡献。
// 单条正文硬上限 8 KiB，生命周期须显式声明为 epoch（进 S3 基线）或 turn/step（进 H2 事件流）。
type ContextContribution struct {
	Key      string `json:"key"`
	Lifetime string `json:"lifetime"`
	Text     string `json:"text"`
}

// ModelContextPatch 是 v2.13 model.context 同步拦截响应的命名空间隔离补丁载荷。
// 仅允许操作插件自有命名空间键（Upsert/Remove）与单向收紧 AllowTools，禁止全量覆写宿主上下文或跨插件删除。
type ModelContextPatch struct {
	Upsert     []ContextContribution `json:"upsert,omitempty"`
	Remove     []string              `json:"remove,omitempty"`
	AllowTools *[]string             `json:"allowTools,omitempty"`
}

// Validate 校验单条插件上下文贡献的键名、生命周期枚举与 <= 8 KiB 正文约束。
func (c ContextContribution) Validate() error {
	if !manifestcheck.IsValidServiceName(c.Key) {
		return NewError(CodeInvalidArgument, fmt.Sprintf("invalid context contribution key %q", c.Key))
	}
	if !ValidContextLifetime(c.Lifetime) {
		return NewError(CodeInvalidArgument, fmt.Sprintf("context contribution %q has invalid lifetime %q", c.Key, c.Lifetime))
	}
	if !manifestcheck.IsValidMultilineText(c.Text, MaxContextContributionBytes) {
		return NewError(CodeInvalidArgument, fmt.Sprintf("context contribution %q text must be non-empty UTF-8 within 8 KiB", c.Key))
	}
	return nil
}

// Validate 校验 v2.13 ModelContextPatch 的条目数、键去重、8 KiB 单条上限、生命周期与 AllowTools 格式。
func (p ModelContextPatch) Validate() error {
	if len(p.Upsert) > MaxContextContributionsPerPatch {
		return NewError(CodeInvalidResult, fmt.Sprintf("model.context upsert exceeds %d items", MaxContextContributionsPerPatch))
	}
	seenUpsert := make(map[string]struct{}, len(p.Upsert))
	for _, c := range p.Upsert {
		if err := c.Validate(); err != nil {
			return NewError(CodeInvalidResult, err.Error())
		}
		if _, dup := seenUpsert[c.Key]; dup {
			return NewError(CodeInvalidResult, fmt.Sprintf("duplicate model.context upsert key %q", c.Key))
		}
		seenUpsert[c.Key] = struct{}{}
	}
	if len(p.Remove) > MaxContextRemoveKeysPerPatch {
		return NewError(CodeInvalidResult, fmt.Sprintf("model.context remove exceeds %d items", MaxContextRemoveKeysPerPatch))
	}
	seenRemove := make(map[string]struct{}, len(p.Remove))
	for _, key := range p.Remove {
		if !manifestcheck.IsValidServiceName(key) {
			return NewError(CodeInvalidResult, fmt.Sprintf("invalid model.context remove key %q", key))
		}
		if _, dup := seenRemove[key]; dup {
			return NewError(CodeInvalidResult, fmt.Sprintf("duplicate model.context remove key %q", key))
		}
		seenRemove[key] = struct{}{}
	}
	if p.AllowTools != nil {
		seenTools := make(map[string]struct{}, len(*p.AllowTools))
		if len(*p.AllowTools) > MaxModelContextAllowTools {
			return NewError(CodeInvalidResult, fmt.Sprintf("model.context allowTools exceeds %d items", MaxModelContextAllowTools))
		}
		for _, name := range *p.AllowTools {
			if !manifestcheck.IsValidToolRef(name) {
				return NewError(CodeInvalidResult, fmt.Sprintf("model.context allowTools contains invalid tool %q", name))
			}
			if _, dup := seenTools[name]; dup {
				return NewError(CodeInvalidResult, fmt.Sprintf("model.context allowTools contains duplicate tool %q", name))
			}
			seenTools[name] = struct{}{}
		}
	}
	return nil
}

// Validate 校验 v2.13 ModelContextView 的标识、工具名列表、自有段摘要与可选消息视图约束。
func (v ModelContextView) Validate() error {
	if v.SessionID != "" && !manifestcheck.IsValidOpaqueRef(v.SessionID) {
		return NewError(CodeInvalidArgument, "invalid model.context sessionId")
	}
	if v.TurnID != "" && !manifestcheck.IsValidOpaqueRef(v.TurnID) {
		return NewError(CodeInvalidArgument, "invalid model.context turnId")
	}
	if v.Scope != "" && !manifestcheck.IsValidDisplayText(v.Scope, 1, MaxModelContextScopeRunes) {
		return NewError(CodeInvalidArgument, "invalid model.context scope")
	}
	for _, s := range v.OwnSections {
		if !manifestcheck.IsValidServiceName(s.Key) || (s.Lifetime != "" && !ValidContextLifetime(s.Lifetime)) || s.Bytes < 0 {
			return NewError(CodeInvalidArgument, "invalid model.context ownSections entry")
		}
	}
	for _, m := range v.Messages {
		if !manifestcheck.IsValidDisplayText(m.Role, 1, 32) || !utf8.ValidString(m.Text) {
			return NewError(CodeInvalidArgument, "invalid model.context messages entry")
		}
	}
	return nil
}

// DecodeModelContextView 严格解码 v2.13 model.context 拦截请求载荷，拒绝一切废弃全量上下文（如 sections/system）字段。
func DecodeModelContextView(raw json.RawMessage) (ModelContextView, error) {
	opt := []string{"sessionId", "turnId", "scope", "readOnly", "toolNames", "ownSections", "messages", "inputTruncated"}
	root, err := parseWireObject(raw, CodeInvalidArgument, "model.context view", nil, opt)
	if err != nil {
		return ModelContextView{}, err
	}
	r := strictjson.FieldReader{Node: root}
	out := ModelContextView{
		SessionID:      r.OptStr("sessionId"),
		TurnID:         r.OptStr("turnId"),
		Scope:          r.OptStr("scope"),
		ReadOnly:       r.OptBool("readOnly"),
		ToolNames:      r.OptStrs("toolNames"),
		InputTruncated: r.OptBool("inputTruncated"),
	}
	if r.Err != nil {
		return ModelContextView{}, NewError(CodeInvalidArgument, "model.context view: "+r.Err.Error())
	}
	if out.OwnSections, err = strictjson.DecodeArrayField(root, "ownSections", decodeContextSectionViewNode); err != nil {
		return ModelContextView{}, NewError(CodeInvalidArgument, "model.context view: "+err.Error())
	}
	if out.Messages, err = strictjson.DecodeArrayField(root, "messages", decodeModelContextMessageNode); err != nil {
		return ModelContextView{}, NewError(CodeInvalidArgument, "model.context view: "+err.Error())
	}
	if err := out.Validate(); err != nil {
		return ModelContextView{}, err
	}
	return out, nil
}

func decodeContextSectionViewNode(n *strictjson.Node) (ContextSectionView, error) {
	if err := n.CheckObjectFields([]string{"key", "bytes"}, []string{"lifetime"}); err != nil {
		return ContextSectionView{}, err
	}
	r := strictjson.FieldReader{Node: n}
	sec := ContextSectionView{Key: r.ReqStr("key"), Lifetime: r.OptStr("lifetime")}
	if r.Err != nil {
		return ContextSectionView{}, r.Err
	}
	sz, err := n.Get("bytes").AsInt64()
	if err != nil || sz < 0 {
		return ContextSectionView{}, fmt.Errorf("bytes must be non-negative integer")
	}
	sec.Bytes = int(sz)
	return sec, nil
}

func decodeModelContextMessageNode(n *strictjson.Node) (ModelContextMessageView, error) {
	if err := n.CheckObjectFields([]string{"role", "text"}, nil); err != nil {
		return ModelContextMessageView{}, err
	}
	r := strictjson.FieldReader{Node: n}
	msg := ModelContextMessageView{Role: r.ReqStr("role"), Text: r.ReqStr("text")}
	return msg, r.Err
}

// DecodeModelContextPatch 严格解码 v2.13 model.context 拦截补丁，物理拒绝 sections/messages/removeCategories 等旧字段，
// 并无损保留 allowTools=[] 空集三态语义与单条 8 KiB 硬上限。
func DecodeModelContextPatch(raw json.RawMessage) (ModelContextPatch, error) {
	opt := []string{"upsert", "remove", "allowTools"}
	root, err := parseWireObject(raw, CodeInvalidResult, "model.context patch", nil, opt)
	if err != nil {
		return ModelContextPatch{}, err
	}
	r := strictjson.FieldReader{Node: root}
	out := ModelContextPatch{Remove: r.OptStrs("remove")}
	if r.Err != nil {
		return ModelContextPatch{}, NewError(CodeInvalidResult, "model.context patch: "+r.Err.Error())
	}
	if out.Upsert, err = strictjson.DecodeArrayField(root, "upsert", decodeContextContributionNode); err != nil {
		return ModelContextPatch{}, NewError(CodeInvalidResult, "model.context patch: "+err.Error())
	}
	if an := root.Get("allowTools"); an != nil {
		allow, err := an.AsStringSlice()
		if err != nil {
			return ModelContextPatch{}, NewError(CodeInvalidResult, "model.context patch allowTools: "+err.Error())
		}
		out.AllowTools = &allow
	}
	if err := out.Validate(); err != nil {
		return ModelContextPatch{}, err
	}
	return out, nil
}

func decodeContextContributionNode(n *strictjson.Node) (ContextContribution, error) {
	if err := n.CheckObjectFields([]string{"key", "lifetime", "text"}, nil); err != nil {
		return ContextContribution{}, err
	}
	r := strictjson.FieldReader{Node: n}
	c := ContextContribution{Key: r.ReqStr("key"), Lifetime: r.ReqStr("lifetime"), Text: r.ReqStr("text")}
	return c, r.Err
}
