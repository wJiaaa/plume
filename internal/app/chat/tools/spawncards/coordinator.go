// coordinator.go 在主 UI 线程维护另开会话 OfferCard 与输入框 spawnbar 之间的活动认领与排他决策表，
// 零互斥锁、零 UI 指针外挂 map，并通过有界 64 条 FIFO 结案集合杜绝重复渲染与重复提交。
package spawncards

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

const maxSettledOfferRecords = 64

type offerDecisionKey struct {
	sessionID string
	offerID   string
}

type offerHostClaim struct {
	windowID  string
	paneID    string
	sessionID string
	offerID   string
}

// OfferCoordinator 协调同一另开会话 Offer 在审批请求卡与输入框回退条之间的排他认领与防重决策（仅主线程使用）。
type OfferCoordinator struct {
	nextID       uint64
	activeClaims map[uint64]offerHostClaim
	inFlight     map[offerDecisionKey]bool
	settledSet   map[offerDecisionKey]struct{}
	settledOrder []offerDecisionKey
	listeners    map[uint64]func()
}

// NewOfferCoordinator 构造独立的另开会话 Offer 排他协调器实例。
func NewOfferCoordinator() *OfferCoordinator {
	return &OfferCoordinator{
		activeClaims: make(map[uint64]offerHostClaim),
		inFlight:     make(map[offerDecisionKey]bool),
		settledSet:   make(map[offerDecisionKey]struct{}),
		listeners:    make(map[uint64]func()),
	}
}

func makeOfferKey(sessionID, offerID string) offerDecisionKey {
	return offerDecisionKey{
		sessionID: strings.TrimSpace(sessionID),
		offerID:   strings.TrimSpace(offerID),
	}
}

// RegisterClaim 登记当前窗口/窗格的请求卡已托管指定 Offer，返回用于释放的认领 ID。
func (c *OfferCoordinator) RegisterClaim(windowID, paneID, sessionID, offerID string) uint64 {
	if c == nil {
		return 0
	}
	oid := strings.TrimSpace(offerID)
	if oid == "" {
		return 0
	}
	c.nextID++
	id := c.nextID
	c.activeClaims[id] = offerHostClaim{
		windowID:  strings.TrimSpace(windowID),
		paneID:    strings.TrimSpace(paneID),
		sessionID: strings.TrimSpace(sessionID),
		offerID:   oid,
	}
	return id
}

// ReleaseClaim 释放先前的请求卡认领并延后通知订阅方刷新。
func (c *OfferCoordinator) ReleaseClaim(id uint64, ctx *ui.Context) {
	if c == nil || id == 0 {
		return
	}
	if _, ok := c.activeClaims[id]; !ok {
		return
	}
	delete(c.activeClaims, id)
	c.scheduleNotify(ctx)
}

// IsHostedByOfferView 报告指定窗口/窗格/会话的 Offer 是否已由审批请求卡承接显示。
func (c *OfferCoordinator) IsHostedByOfferView(windowID, paneID, sessionID, offerID string) bool {
	if c == nil {
		return false
	}
	oid := strings.TrimSpace(offerID)
	if oid == "" {
		return false
	}
	wid := strings.TrimSpace(windowID)
	pid := strings.TrimSpace(paneID)
	sid := strings.TrimSpace(sessionID)
	for _, claim := range c.activeClaims {
		if claim.offerID != oid {
			continue
		}
		if sid != "" && claim.sessionID != "" && claim.sessionID != sid {
			continue
		}
		if wid != "" && claim.windowID != "" && claim.windowID != wid {
			continue
		}
		if pid != "" && claim.paneID != "" && claim.paneID != pid {
			continue
		}
		return true
	}
	return false
}

// IsSettled 报告指定 Offer 是否已经结案（决策完成或超时）。
func (c *OfferCoordinator) IsSettled(sessionID, offerID string) bool {
	if c == nil {
		return false
	}
	k := makeOfferKey(sessionID, offerID)
	if k.offerID == "" {
		return false
	}
	if _, ok := c.settledSet[k]; ok {
		return true
	}
	if k.sessionID == "" {
		for sk := range c.settledSet {
			if sk.offerID == k.offerID {
				return true
			}
		}
		return false
	}
	_, ok := c.settledSet[offerDecisionKey{offerID: k.offerID}]
	return ok
}

// IsBusyOrSettled 报告指定 Offer 是否正在提交决策或已结案。
func (c *OfferCoordinator) IsBusyOrSettled(sessionID, offerID string) bool {
	if c == nil {
		return false
	}
	if c.IsSettled(sessionID, offerID) {
		return true
	}
	k := makeOfferKey(sessionID, offerID)
	if k.offerID == "" {
		return false
	}
	if c.inFlight[k] {
		return true
	}
	if k.sessionID == "" {
		for fk := range c.inFlight {
			if fk.offerID == k.offerID {
				return true
			}
		}
		return false
	}
	return c.inFlight[offerDecisionKey{offerID: k.offerID}]
}

// BeginDecision 原子抢占指定 Offer 的决策提交权，防止请求卡与回退条同时重复提交。
func (c *OfferCoordinator) BeginDecision(sessionID, offerID string) bool {
	if c == nil {
		return true
	}
	k := makeOfferKey(sessionID, offerID)
	if k.offerID == "" || c.IsBusyOrSettled(k.sessionID, k.offerID) {
		return false
	}
	c.inFlight[k] = true
	c.notifyListeners()
	return true
}

// FinishDecision 结束一次决策提交；settled 为真时记入有界结案集，为假时释放以便用户重试。
func (c *OfferCoordinator) FinishDecision(sessionID, offerID string, settled bool) {
	if c == nil {
		return
	}
	k := makeOfferKey(sessionID, offerID)
	if k.offerID == "" {
		return
	}
	delete(c.inFlight, k)
	if settled {
		c.markSettledKey(k)
	}
	c.notifyListeners()
}

// MarkSettled 直接将指定 Offer 标记为已结案并通知监听方。
func (c *OfferCoordinator) MarkSettled(sessionID, offerID string) {
	if c == nil {
		return
	}
	k := makeOfferKey(sessionID, offerID)
	if k.offerID == "" {
		return
	}
	delete(c.inFlight, k)
	if _, exists := c.settledSet[k]; exists {
		return
	}
	c.markSettledKey(k)
	c.notifyListeners()
}

func (c *OfferCoordinator) markSettledKey(k offerDecisionKey) {
	if _, exists := c.settledSet[k]; exists {
		return
	}
	c.settledSet[k] = struct{}{}
	c.settledOrder = append(c.settledOrder, k)
	if len(c.settledOrder) > maxSettledOfferRecords {
		drop := len(c.settledOrder) - maxSettledOfferRecords
		for _, old := range c.settledOrder[:drop] {
			delete(c.settledSet, old)
		}
		c.settledOrder = append([]offerDecisionKey(nil), c.settledOrder[drop:]...)
	}
}

// Subscribe 订阅认领与结案表变更，返回幂等取消函数。
func (c *OfferCoordinator) Subscribe(fn func()) func() {
	if c == nil || fn == nil {
		return func() {}
	}
	c.nextID++
	id := c.nextID
	c.listeners[id] = fn
	return func() {
		delete(c.listeners, id)
	}
}

func (c *OfferCoordinator) notifyListeners() {
	if c == nil || len(c.listeners) == 0 {
		return
	}
	fns := make([]func(), 0, len(c.listeners))
	for _, fn := range c.listeners {
		fns = append(fns, fn)
	}
	for _, fn := range fns {
		fn()
	}
}

// scheduleNotify 将通知推迟到构建帧外执行，防止在视图构建体内同步写其他视图的 Signal 触发 OwnedWrites。
func (c *OfferCoordinator) scheduleNotify(ctx *ui.Context) {
	if c == nil || len(c.listeners) == 0 || ctx == nil {
		return
	}
	ctx.Post(c.notifyListeners)
}
