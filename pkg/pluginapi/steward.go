// steward.go 定义向后兼容的 V1.1 受控「插件代管会话（Steward）」协议类型、未核实转话标识与校验规则。
package pluginapi

import (
	"strings"
	"unicode/utf8"
)

// StewardObserveScope 描述插件对会话的观察范围（对齐 Electron observe: "all"）。
type StewardObserveScope string

const (
	StewardObserveNone StewardObserveScope = ""
	StewardObserveAll  StewardObserveScope = "all"
)

// StewardManageScope 描述插件对会话的独占管理范围（对齐 Electron manage: "sessions"）。
type StewardManageScope string

const (
	StewardManageNone     StewardManageScope = ""
	StewardManageSessions StewardManageScope = "sessions"
)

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
	if n.DisplayName != "" && !isValidStewardText(n.DisplayName, 80) {
		return NewError(CodeInvalidArgument, "invalid steward displayName")
	}
	if n.RelayOrigin != "" && !isValidStewardText(n.RelayOrigin, 128) {
		return NewError(CodeInvalidArgument, "invalid steward relayOrigin")
	}
	if !n.Unverified {
		return NewError(CodeInvalidArgument, "steward relayed turn must remain marked unverified")
	}
	return nil
}

func isValidStewardText(s string, maxRunes int) bool {
	if len(s) == 0 || !utf8.ValidString(s) {
		return false
	}
	n := 0
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
		n++
		if n > maxRunes {
			return false
		}
	}
	return true
}
