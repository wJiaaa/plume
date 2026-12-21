// extensions_market_sources_state.go 定义「插件市场」页的来源管理弹窗状态机与第三方源插件权限确认弹窗状态机。
package extensions

import (
	"strings"

	"plume/internal/core/commands/market"
)

// MarketSourcesModalState 维护「管理插件源」模态弹窗的输入草稿、异步忙碌态、错误信息与官方镜像编辑态。
type MarketSourcesModalState struct {
	Open             bool
	InputURL         string
	InputName        string
	Adding           bool
	RefreshingID     string
	Error            string
	EditingOfficial  bool
	OfficialURLDraft string
}

// CommunityInstallConfirmState 维护第三方市场源可执行插件安装前的来源与权限审阅确认弹窗状态。
type CommunityInstallConfirmState struct {
	Open  bool
	Entry market.Entry
}

// OpenSourcesModal 打开「管理插件源」弹窗并预填当前官方源自定义镜像地址草稿。
func (m *HubMarketState) OpenSourcesModal(officialOverride string) {
	if m == nil {
		return
	}
	m.EnsureInit()
	m.OpenMenu = ""
	m.SourcesModal.Open = true
	m.SourcesModal.Error = ""
	m.SourcesModal.EditingOfficial = false
	m.SourcesModal.OfficialURLDraft = strings.TrimSpace(officialOverride)
}

// CloseSourcesModal 关闭「管理插件源」弹窗并清理临时错误与编辑态。
func (m *HubMarketState) CloseSourcesModal() {
	if m == nil {
		return
	}
	m.SourcesModal.Open = false
	m.SourcesModal.Error = ""
	m.SourcesModal.EditingOfficial = false
	m.SourcesModal.Adding = false
	m.SourcesModal.RefreshingID = ""
}

// OpenCommunityConfirm 打开第三方源可执行插件的来源与权限审阅确认弹窗。
func (m *HubMarketState) OpenCommunityConfirm(entry market.Entry) {
	if m == nil {
		return
	}
	m.EnsureInit()
	m.OpenMenu = ""
	m.CommunityConfirm = CommunityInstallConfirmState{
		Open:  true,
		Entry: entry,
	}
}

// CloseCommunityConfirm 关闭第三方源插件安装确认弹窗。
func (m *HubMarketState) CloseCommunityConfirm() {
	if m == nil {
		return
	}
	m.CommunityConfirm = CommunityInstallConfirmState{}
}

// SetSelectedSource 切换当前市场页按来源筛选的激活源 ID（空串表示全部已启用源）。
func (m *HubMarketState) SetSelectedSource(sourceID string) {
	if m == nil {
		return
	}
	m.EnsureInit()
	m.SelectedSourceID = strings.TrimSpace(sourceID)
	m.FocusedEntryID = ""
	m.FocusedSourceID = ""
	m.OpenMenu = ""
}
