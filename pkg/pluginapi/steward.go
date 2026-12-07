// Plume v2 受控「插件代管会话（Steward）」作用域、状态快照、未核实转话校验与会话观察事件。
package pluginapi

import (
	"encoding/json"
	"fmt"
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

// NavSlot 表示侧栏两大自定义导航入口槽位：顶部横向胶囊栏与新对话下方快捷列表。
type NavSlot string

const (
	NavSlotTopBar       NavSlot = "top_bar"       // 入口一：顶部横向胶囊导航栏
	NavSlotShortcutList NavSlot = "shortcut_list" // 入口二：新对话下方快捷列表
)

// NavPlacement 表示 page 槽位允许挂载的侧栏导航入口位置策略（空值等同 any）。
type NavPlacement string

const (
	NavPlacementAny          NavPlacement = "any"           // 自由分配到入口一或入口二（全局互斥）
	NavPlacementTopBar       NavPlacement = "top_bar"       // 锁定入口一（顶部横向胶囊导航栏）
	NavPlacementShortcutList NavPlacement = "shortcut_list" // 锁定入口二（新对话下方快捷列表）
)

// ValidNavSlot 报告 slot 是否为合法的侧栏导航槽位枚举。
func ValidNavSlot(slot NavSlot) bool {
	return slot == NavSlotTopBar || slot == NavSlotShortcutList
}

// ValidNavPlacement 报告 p 是否为合法的导航入口位置声明枚举。
func ValidNavPlacement(p NavPlacement) bool {
	return p == NavPlacementAny || p == NavPlacementTopBar || p == NavPlacementShortcutList
}

func validateUISlotNav(s UISlotDecl) error {
	if s.NavPlacement == "" && s.DefaultNavSlot == "" {
		return nil
	}
	if s.Kind != UISlotPage {
		return fmt.Errorf("uiSlot %q (%s) must not declare navPlacement or defaultNavSlot", s.ID, s.Kind)
	}
	if s.NavPlacement != "" && !ValidNavPlacement(s.NavPlacement) {
		return fmt.Errorf("uiSlot %q has invalid navPlacement %q", s.ID, s.NavPlacement)
	}
	if s.DefaultNavSlot != "" && !ValidNavSlot(s.DefaultNavSlot) {
		return fmt.Errorf("uiSlot %q has invalid defaultNavSlot %q", s.ID, s.DefaultNavSlot)
	}
	if (s.NavPlacement == NavPlacementTopBar && s.DefaultNavSlot == NavSlotShortcutList) ||
		(s.NavPlacement == NavPlacementShortcutList && s.DefaultNavSlot == NavSlotTopBar) {
		return fmt.Errorf("uiSlot %q navPlacement %q conflicts with defaultNavSlot %q", s.ID, s.NavPlacement, s.DefaultNavSlot)
	}
	return nil
}
