// Plume v2 受控「插件代管会话（Steward）」作用域、状态快照、未核实转话校验与会话观察事件。
package pluginapi

import (
	"encoding/json"
	"strings"

	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

// StewardObserveScope 描述插件对会话的观察范围（"" 或 "all"）。
type StewardObserveScope string

const (
	StewardObserveNone StewardObserveScope = ""
	StewardObserveAll  StewardObserveScope = "all"
)

// ValidStewardObserveScope 报告 s 是否为合法的 v2 会话观察范围。
func ValidStewardObserveScope(s StewardObserveScope) bool {
	return s == StewardObserveNone || s == StewardObserveAll
}

// StewardManageScope 描述插件对会话的独占管理范围（"" 或 "sessions"）。
type StewardManageScope string

const (
	StewardManageNone     StewardManageScope = ""
	StewardManageSessions StewardManageScope = "sessions"
)

// ValidStewardManageScope 报告 s 是否为合法的 v2 会话代管范围。
func ValidStewardManageScope(s StewardManageScope) bool {
	return s == StewardManageNone || s == StewardManageSessions
}

// StewardControlState 描述宿主当前独占的插件代管会话状态快照（不可变纯值）。
type StewardControlState struct {
	Active         bool                `json:"active"`
	PluginID       string              `json:"pluginId,omitempty"`
	DisplayName    string              `json:"displayName,omitempty"`
	ObserveScope   StewardObserveScope `json:"observeScope,omitempty"`
	ManageScope    StewardManageScope  `json:"manageScope,omitempty"`
	StartedAtUnix  int64               `json:"startedAtUnix,omitempty"`
	ForbidAlwaysOK bool                `json:"forbidAlwaysOk"`
}

// RelayNotice 返回代管插件转话时的明确未核实来源声明。
func (s StewardControlState) RelayNotice() string {
	if !s.Active {
		return ""
	}
	name := strings.TrimSpace(s.DisplayName)
	if name == "" {
		name = strings.TrimSpace(s.PluginID)
	}
	if name == "" {
		name = "外部插件"
	}
	return "由「" + name + "」代管转话（来源未经本机用户核实；已禁止「以后不再问」）"
}

// StewardTurnNotice 描述由代管插件发起或转话的单回合归属元数据。
type StewardTurnNotice struct {
	SessionRef  string `json:"sessionRef"`
	PluginID    string `json:"pluginId"`
	DisplayName string `json:"displayName"`
	RelayOrigin string `json:"relayOrigin,omitempty"`
	Unverified  bool   `json:"unverified"`
}

// Validate 校验代管回合通知的字段合法性；代管转话必须显式保留 Unverified=true 语义并过滤控制字符。
func (n StewardTurnNotice) Validate() error {
	if !isValidOpaqueRef(n.SessionRef) {
		return NewError(CodeInvalidArgument, "invalid steward sessionRef")
	}
	if !isValidPluginID(n.PluginID) {
		return NewError(CodeInvalidArgument, "invalid steward pluginId")
	}
	if n.DisplayName != "" && !isValidDisplayText(n.DisplayName, 1, 80) {
		return NewError(CodeInvalidArgument, "invalid steward displayName")
	}
	if n.RelayOrigin != "" && !isValidDisplayText(n.RelayOrigin, 1, 128) {
		return NewError(CodeInvalidArgument, "invalid steward relayOrigin")
	}
	if !n.Unverified {
		return NewError(CodeInvalidArgument, "steward relayed turn must remain marked unverified")
	}
	return nil
}

// SessionEventBody 是宿主发往观察者的 session.event 通知载荷。
type SessionEventBody struct {
	Event     string          `json:"event"`
	SessionID string          `json:"sessionId"`
	Draft     string          `json:"draft,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

// DecodeSessionEventBody 严格解码 session.event 通知载荷。
func DecodeSessionEventBody(raw json.RawMessage) (SessionEventBody, error) {
	root, err := parseWireObject(raw, CodeInvalidArgument, "session.event", []string{"event", "sessionId"}, []string{"draft", "payload"})
	if err != nil {
		return SessionEventBody{}, err
	}
	r := strictjson.FieldReader{Node: root}
	ev := SessionEventBody{
		Event:     r.ReqStr("event"),
		SessionID: r.ReqStr("sessionId"),
		Draft:     r.OptStr("draft"),
		Payload:   r.RawMax("payload", false, false, MaxPayloadBytes),
	}
	if r.Err != nil {
		return SessionEventBody{}, NewError(CodeInvalidArgument, "session.event: "+r.Err.Error())
	}
	if !isValidOpaqueRef(ev.Event) || !isValidOpaqueRef(ev.SessionID) {
		return SessionEventBody{}, NewError(CodeInvalidArgument, "invalid session.event event or sessionId")
	}
	return ev, nil
}
