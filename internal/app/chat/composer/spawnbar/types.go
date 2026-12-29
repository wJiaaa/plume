// types.go 定义输入框上方另开会话回退条（composer_above）的规格 Spec（匿名嵌入 stateplugins.ComposerAboveReq）与窄 Host 契约。
package spawnbar

import (
	"plume/internal/app/state/extensions/collabdata"
	stateplugins "plume/internal/app/state/extensions/plugins"
)

// OfferMount 描述经宿主单一路径委托渲染（如 spawncards.BuildOffer）的挂起 Offer 挂载上下文。
// OnBusyChange 在提交抢占 BeginDecision 前置 true、在决策结束后置 false，确保异步提交在途绝不卸载卡片。
type OfferMount struct {
	WindowID     string
	PaneID       string
	SessionID    string
	Offer        collabdata.OfferView
	OnBusyChange func(busy bool)
}

// Spec 封装 composer_above 槽位渲染输入，直接匿名嵌入 stateplugins.ComposerAboveReq。
type Spec struct {
	stateplugins.ComposerAboveReq
	InitialOffer *collabdata.OfferView
}

// Host 定义 spawnbar 向宿主申请的最小回调契约（通过窄回调与 OfferCoordinator 协作，零跨子包耦合、零降级双轨副本）。
type Host struct {
	Enabled              func() bool
	PendingOffer         func(sessionID string) (collabdata.OfferView, bool)
	Subscribe            func(fn func()) func()
	BuildOfferCard       func(mount OfferMount)
	IsHostedByOfferView  func(windowID, paneID, sessionID, offerID string) bool
	IsOfferBusyOrSettled func(sessionID, offerID string) bool
	MarkSettled          func(sessionID, offerID string)
	SubscribeCoordinator func(fn func()) func()
}
