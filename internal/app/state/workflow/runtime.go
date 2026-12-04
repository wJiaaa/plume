// Package workflow 承载 Phase 4（文件交付卡、审核面板、连文件撤回、待办清单、ask_user 问答与计划模式）的全部 UI 共享状态模型。
package workflow

import (
	"strings"

	"plume/internal/core/agent/workflow"
	"plume/internal/core/workspace/filechanges"
)

// TodoCacheEntry 缓存会话待办清单的提取结果，避免每帧重复 json.Unmarshal。
type TodoCacheEntry struct {
	Signature string
	Items     []workflow.TodoItem
}

// ApprovedPlansCacheEntry 缓存会话已批准计划列表的提取结果，避免每帧重复解析。
type ApprovedPlansCacheEntry struct {
	Signature string
	Items     []ApprovedPlanEntry
}

// Runtime 挂载在 AgentRuntimeState 上，供各垂直业务原子包经 state 读取并经 state.Bus 协同。
type Runtime struct {
	FileChanges        *filechanges.Manager
	Delivery           *DeliveryCache
	RevertModal        *RevertWithFilesState
	UndoConfirm        *DeliveryUndoConfirm
	TodoOpen           map[string]bool                    // sessionID -> 待办浮卡展开态（默认 true）
	TodoCache          map[string]TodoCacheEntry          // sessionID -> 消息签名与待办清单缓存
	ApprovedPlansCache map[string]ApprovedPlansCacheEntry // sessionID -> 消息签名与已批计划缓存
	PlanDraftMode      bool                               // 未建会话草稿的计划模式开关
	PlanModeBySess     map[string]bool                    // sessionID -> 计划模式开关内存缓存
	PlanReviews        map[string]*PlanReviewState        // requestID -> 等批计划评论与修订草稿
	ChoiceDismissed    map[string]string                  // sessionID -> 已关闭隐藏的选择卡集合（逗号分隔稳定键）
	ChoicePicking      map[string]int64                   // cardKey -> 发送中乐观锁时间戳（UnixMilli）
	ChoiceError        map[string]string                  // cardKey -> 发送失败恢复提示
}

// EnsureInit 幂等初始化内部全部 map 与缓存。
func (r *Runtime) EnsureInit() {
	if r.Delivery == nil {
		r.Delivery = NewDeliveryCache()
	}
	if r.TodoOpen == nil {
		r.TodoOpen = map[string]bool{}
	}
	if r.TodoCache == nil {
		r.TodoCache = map[string]TodoCacheEntry{}
	}
	if r.ApprovedPlansCache == nil {
		r.ApprovedPlansCache = map[string]ApprovedPlansCacheEntry{}
	}
	if r.PlanModeBySess == nil {
		r.PlanModeBySess = map[string]bool{}
	}
	if r.PlanReviews == nil {
		r.PlanReviews = map[string]*PlanReviewState{}
	}
	if r.ChoiceDismissed == nil {
		r.ChoiceDismissed = map[string]string{}
	}
	if r.ChoicePicking == nil {
		r.ChoicePicking = map[string]int64{}
	}
	if r.ChoiceError == nil {
		r.ChoiceError = map[string]string{}
	}
}

// CleanupSession 清理指定会话在 Workflow Runtime 中的全部缓存与临时状态，防止长期运行内存泄漏。
func (r *Runtime) CleanupSession(sessionID, uiKey string) {
	if r == nil {
		return
	}
	if r.Delivery != nil {
		r.Delivery.CleanupSession(sessionID, uiKey)
	}
	if uiKey != "" && uiKey != sessionID {
		delete(r.TodoOpen, uiKey)
		delete(r.TodoCache, uiKey)
		delete(r.ApprovedPlansCache, uiKey)
	}
	if sessionID != "" {
		delete(r.TodoOpen, sessionID)
		delete(r.TodoCache, sessionID)
		delete(r.ApprovedPlansCache, sessionID)
		delete(r.PlanModeBySess, sessionID)
		delete(r.ChoiceDismissed, sessionID)
		prefix := sessionID + ":"
		for k := range r.ChoicePicking {
			if strings.HasPrefix(k, prefix) {
				delete(r.ChoicePicking, k)
			}
		}
		for k := range r.ChoiceError {
			if strings.HasPrefix(k, prefix) {
				delete(r.ChoiceError, k)
			}
		}
		for reqID, rev := range r.PlanReviews {
			if rev != nil && rev.SessionID == sessionID {
				delete(r.PlanReviews, reqID)
			}
		}
		if r.RevertModal != nil && r.RevertModal.SessionID == sessionID {
			r.RevertModal = nil
		}
		if r.UndoConfirm != nil && r.UndoConfirm.SessionID == sessionID {
			r.UndoConfirm = nil
		}
	}
}

// ClosePopovers 关闭全部进行中的计划审批卡模型下拉菜单。
func (r *Runtime) ClosePopovers() {
	if r == nil {
		return
	}
	for _, rev := range r.PlanReviews {
		if rev != nil {
			rev.ModelMenuOpen = false
		}
	}
}

// HasOpenPopover 报告是否有任意计划审批卡模型下拉菜单正处于展开状态。
func (r *Runtime) HasOpenPopover() bool {
	if r == nil {
		return false
	}
	for _, rev := range r.PlanReviews {
		if rev != nil && rev.ModelMenuOpen {
			return true
		}
	}
	return false
}
